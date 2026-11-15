// Package store persists Huddle's data in SQLite and applies the rule-based state machine.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"agenthuddle/internal/ingest"
	"agenthuddle/internal/projects"
)

// Agent states.
const (
	StateIdle              = "idle"               // waiting for the next prompt
	StateWorking           = "working"            // model is thinking / between tools
	StateTool              = "tool"               // a tool is running
	StateWaitingPermission = "waiting_permission" // a permission decision is pending
	StateWaitingInput      = "waiting_input"      // AskUserQuestion pending
	StateFinished          = "finished"           // subagent finished
	StateError             = "error"              // turn ended on an API error
	StateEnded             = "ended"              // session ended
	StateLost              = "lost"               // Claude process gone without SessionEnd (confirmed by OS)
)

// Store wraps the database. All writes are serialized.
type Store struct {
	db       *sql.DB
	mu       sync.Mutex
	resolver *projects.Resolver
}

// Open opens (or creates) the database at path. Use ":memory:" in tests.
func Open(path string, resolver *projects.Resolver) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if path == ":memory:" {
		dsn = ":memory:"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaV1); err != nil {
		db.Close()
		return nil, fmt.Errorf("creando esquema: %w", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 1`); err != nil {
		db.Close()
		return nil, err
	}
	if resolver == nil {
		resolver = projects.NewResolver()
	}
	return &Store{db: db, resolver: resolver}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Apply stores the event and updates sessions, agents and requests. It returns the id of the
// stored event. The project is resolved before taking the write lock (it may run git).
func (s *Store) Apply(e *ingest.Event) (int64, error) {
	var pinfo *projects.Info
	if e.Cwd != "" {
		var exists bool
		_ = s.db.QueryRow(`SELECT 1 FROM sessions WHERE session_id=?`, e.SessionID).Scan(&exists)
		if !exists {
			pi := s.resolver.Resolve(e.Cwd)
			pinfo = &pi
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	a := &applier{tx: tx, e: e}
	id, err := a.run(pinfo)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

type applier struct {
	tx *sql.Tx
	e  *ingest.Event
}

func (a *applier) exec(q string, args ...any) error {
	_, err := a.tx.Exec(q, args...)
	return err
}

func (a *applier) run(pinfo *projects.Info) (int64, error) {
	e := a.e
	detail := ""
	if len(e.Detail) > 0 {
		b, _ := json.Marshal(e.Detail)
		detail = string(b)
	}
	res, err := a.tx.Exec(`INSERT INTO events(session_id,agent_id,agent_type,event,tool_name,tool_use_id,prompt_id,hook_ts,received_at,origin,detail)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, e.SessionID, e.AgentID, e.AgentType, e.Name, e.ToolName, e.ToolUseID, e.PromptID, e.HookTS, e.ReceivedAt, e.Origin, detail)
	if err != nil {
		return 0, err
	}
	evID, _ := res.LastInsertId()

	if err := a.upsertSession(pinfo); err != nil {
		return 0, err
	}
	fresh, err := a.upsertAgent()
	if err != nil {
		return 0, err
	}
	if err := a.rules(fresh); err != nil {
		return 0, err
	}
	if err := a.recomputeSession(); err != nil {
		return 0, err
	}
	return evID, nil
}

func (a *applier) upsertSession(pinfo *projects.Info) error {
	e := a.e
	var exists bool
	_ = a.tx.QueryRow(`SELECT 1 FROM sessions WHERE session_id=?`, e.SessionID).Scan(&exists)
	if !exists {
		if pinfo == nil {
			pi := projects.Info{ProjectID: "unknown", Root: "", Name: "(sin directorio)", Kind: "dir"}
			pinfo = &pi
		}
		if err := a.exec(`INSERT INTO projects(project_id,root,name,kind,first_seen,last_seen) VALUES(?,?,?,?,?,?)
			ON CONFLICT(project_id) DO UPDATE SET last_seen=max(last_seen,excluded.last_seen)`,
			pinfo.ProjectID, pinfo.Root, pinfo.Name, pinfo.Kind, e.HookTS, e.HookTS); err != nil {
			return err
		}
		return a.exec(`INSERT INTO sessions(session_id,project_id,cwd,worktree_root,is_worktree,branch,transcript_path,claude_pid,permission_mode,state,started_at,last_event_at,origin,event_count)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,1)`,
			e.SessionID, pinfo.ProjectID, e.Cwd, pinfo.WorktreeRoot, b2i(pinfo.IsWorktree), pinfo.Branch, e.TranscriptPath, e.PPID,
			e.PermissionMode, StateIdle, e.HookTS, e.HookTS, e.Origin)
	}
	sets := []string{"last_event_at=max(last_event_at,?)", "event_count=event_count+1"}
	args := []any{e.HookTS}
	if e.TranscriptPath != "" {
		sets = append(sets, "transcript_path=?")
		args = append(args, e.TranscriptPath)
	}
	if e.PermissionMode != "" {
		sets = append(sets, "permission_mode=?")
		args = append(args, e.PermissionMode)
	}
	if e.PPID > 1 && (e.Name == "SessionStart" || e.Origin == ingest.OriginLive) {
		sets = append(sets, "claude_pid=?")
		args = append(args, e.PPID)
	}
	args = append(args, e.SessionID)
	if err := a.exec(`UPDATE sessions SET `+strings.Join(sets, ",")+` WHERE session_id=?`, args...); err != nil {
		return err
	}
	// Any new activity on a lost/ended session means it is alive again (resume, or late events).
	if e.Name != "SessionEnd" {
		var state string
		_ = a.tx.QueryRow(`SELECT state FROM sessions WHERE session_id=?`, e.SessionID).Scan(&state)
		if state == StateLost || (state == StateEnded && e.Name == "SessionStart") {
			if err := a.exec(`UPDATE sessions SET ended_at=NULL,end_reason='',state=? WHERE session_id=?`, StateIdle, e.SessionID); err != nil {
				return err
			}
			if err := a.exec(`UPDATE agents SET state=?,state_since=?,ended_at=NULL WHERE session_id=? AND state IN (?,?)`,
				StateIdle, e.HookTS, e.SessionID, StateLost, StateEnded); err != nil {
				return err
			}
		}
	}
	return nil
}

// upsertAgent returns fresh=true when the event is not older than the last one applied to the
// agent. Older events (async hooks can arrive out of order) are stored but do not change state.
func (a *applier) upsertAgent() (bool, error) {
	e := a.e
	var lastTS int64
	err := a.tx.QueryRow(`SELECT last_ts FROM agents WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID).Scan(&lastTS)
	if errors.Is(err, sql.ErrNoRows) {
		return true, a.exec(`INSERT INTO agents(session_id,agent_id,agent_type,state,state_since,started_at,last_event_at,last_ts)
			VALUES(?,?,?,?,?,?,?,?)`, e.SessionID, e.AgentID, e.AgentType, StateIdle, e.HookTS, e.HookTS, e.HookTS, e.HookTS)
	}
	if err != nil {
		return false, err
	}
	if e.AgentType != "" {
		if err := a.exec(`UPDATE agents SET agent_type=? WHERE session_id=? AND agent_id=? AND agent_type=''`, e.AgentType, e.SessionID, e.AgentID); err != nil {
			return false, err
		}
	}
	if err := a.exec(`UPDATE agents SET last_event_at=max(last_event_at,?) WHERE session_id=? AND agent_id=?`, e.HookTS, e.SessionID, e.AgentID); err != nil {
		return false, err
	}
	return e.HookTS >= lastTS, nil
}

func (a *applier) setState(agentID, state string, extra string, args ...any) error {
	e := a.e
	q := `UPDATE agents SET state_since=CASE WHEN state=? THEN state_since ELSE ? END, state=?, last_ts=max(last_ts,?)`
	all := []any{state, e.HookTS, state, e.HookTS}
	if extra != "" {
		q += "," + extra
		all = append(all, args...)
	}
	q += ` WHERE session_id=? AND agent_id=?`
	all = append(all, e.SessionID, agentID)
	return a.exec(q, all...)
}

func (a *applier) rules(fresh bool) error {
	e := a.e
	d := e.Detail
	detailJSON := ""
	if len(d) > 0 {
		b, _ := json.Marshal(d)
		detailJSON = string(b)
	}

	// Counters and relationships are applied regardless of ordering.
	switch e.Name {
	case "PreToolUse":
		if err := a.exec(`UPDATE agents SET tool_count=tool_count+1 WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID); err != nil {
			return err
		}
		if (e.ToolName == "Agent" || e.ToolName == "Task") && e.ToolUseID != "" {
			if err := a.exec(`INSERT OR IGNORE INTO spawns(session_id,tool_use_id,parent_agent_id,subagent_type,description,hook_ts) VALUES(?,?,?,?,?,?)`,
				e.SessionID, e.ToolUseID, e.AgentID, strOf(d, "subagent_type"), strOf(d, "description"), e.HookTS); err != nil {
				return err
			}
		}
		if e.ToolName == "AskUserQuestion" {
			if err := a.openRequest("question", detailJSON); err != nil {
				return err
			}
		}
	case "PermissionRequest":
		if err := a.openRequest("permission", detailJSON); err != nil {
			return err
		}
	case "PostToolUse", "PostToolUseFailure":
		ok := e.Name == "PostToolUse"
		if !ok {
			if err := a.exec(`UPDATE agents SET error_count=error_count+1,
				consecutive_failures=CASE WHEN last_failed_tool=? THEN consecutive_failures+1 ELSE 1 END,
				last_failed_tool=? WHERE session_id=? AND agent_id=?`, e.ToolName, e.ToolName, e.SessionID, e.AgentID); err != nil {
				return err
			}
		} else if fresh {
			if err := a.exec(`UPDATE agents SET consecutive_failures=0,last_failed_tool='' WHERE session_id=? AND agent_id=? AND last_failed_tool=?`,
				e.SessionID, e.AgentID, e.ToolName); err != nil {
				return err
			}
		}
		// The tool ran → a pending permission for it was granted (by someone: terminal, Remote Control, rule).
		res := "approved"
		if err := a.resolveRequests("permission", e.ToolName, "", res, true, e.HookTS); err != nil {
			return err
		}
		if e.ToolName == "AskUserQuestion" {
			r := "answered"
			if !ok {
				r = "failed"
			}
			if err := a.resolveRequests("question", e.ToolName, e.ToolUseID, r, true, e.HookTS); err != nil {
				return err
			}
		}
		if (e.ToolName == "Agent" || e.ToolName == "Task") && ok {
			if child := strOf(d, "resp_agentId"); child != "" {
				if err := a.confirmParent(child); err != nil {
					return err
				}
			}
		}
	case "PermissionDenied":
		if err := a.resolveRequests("permission", e.ToolName, "", "denied_auto", true, e.HookTS); err != nil {
			return err
		}
	case "SubagentStart":
		if err := a.linkSpawn(); err != nil {
			return err
		}
	case "StopFailure":
		if err := a.exec(`UPDATE agents SET error_count=error_count+1 WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID); err != nil {
			return err
		}
	case "TaskCreated", "TaskCompleted", "TeammateIdle":
		if tn := strOf(d, "teammate_name"); tn != "" && e.AgentID != ingest.MainAgent {
			if err := a.exec(`UPDATE agents SET teammate_name=? WHERE session_id=? AND agent_id=?`, tn, e.SessionID, e.AgentID); err != nil {
				return err
			}
		}
	}

	if e.Name == "SessionEnd" {
		if err := a.exec(`UPDATE sessions SET ended_at=?,end_reason=? WHERE session_id=?`, e.HookTS, strOf(d, "reason"), e.SessionID); err != nil {
			return err
		}
		if err := a.exec(`UPDATE agents SET state=?,state_since=?,ended_at=?,current_tool='',current_tool_use_id='',current_detail=''
			WHERE session_id=? AND state NOT IN (?,?)`, StateEnded, e.HookTS, e.HookTS, e.SessionID, StateFinished, StateEnded); err != nil {
			return err
		}
		return a.closeAllRequests("session_ended")
	}

	if !fresh {
		return nil // out-of-order event: keep the newer state
	}

	clearTool := `current_tool='',current_tool_use_id='',current_detail=''`
	switch e.Name {
	case "SessionStart":
		return a.setState(e.AgentID, StateIdle, clearTool+`,error_type=''`)
	case "UserPromptSubmit":
		if d["system_turn"] != true {
			if p := strOf(d, "prompt"); p != "" {
				if err := a.exec(`UPDATE sessions SET title=? WHERE session_id=? AND title=''`, ingest.Trunc(p, 140), e.SessionID); err != nil {
					return err
				}
			}
		}
		return a.setState(e.AgentID, StateWorking, clearTool+`,error_type=''`)
	case "PreToolUse":
		st := StateTool
		if e.ToolName == "AskUserQuestion" {
			st = StateWaitingInput
		}
		// Moving on to another tool means an earlier pending permission was not executed.
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		return a.setState(e.AgentID, st, `current_tool=?,current_tool_use_id=?,current_detail=?`, e.ToolName, e.ToolUseID, detailJSON)
	case "PermissionRequest":
		return a.setState(e.AgentID, StateWaitingPermission, `current_tool=?,current_detail=?`, e.ToolName, detailJSON)
	case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
		return a.setState(e.AgentID, StateWorking, clearTool)
	case "SubagentStart":
		return a.setState(e.AgentID, StateWorking, clearTool+`,ended_at=NULL`)
	case "SubagentStop":
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		return a.setState(e.AgentID, StateFinished, clearTool+`,ended_at=?,last_message=?,transcript_path=?`,
			e.HookTS, strOf(d, "last_message"), strOf(d, "agent_transcript_path"))
	case "Stop":
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		bg := "[]"
		if t, ok := d["background_tasks"]; ok {
			b, _ := json.Marshal(t)
			bg = string(b)
		}
		if e.AgentID == ingest.MainAgent {
			if err := a.exec(`UPDATE sessions SET bg_tasks=? WHERE session_id=?`, bg, e.SessionID); err != nil {
				return err
			}
		}
		return a.setState(e.AgentID, StateIdle, clearTool+`,last_message=?`, strOf(d, "last_message"))
	case "StopFailure":
		return a.setState(e.AgentID, StateError, clearTool+`,error_type=?,last_message=?`, strOf(d, "error"), strOf(d, "last_message"))
	case "TeammateIdle":
		return a.setState(e.AgentID, StateIdle, clearTool)
	}
	return nil
}

func (a *applier) openRequest(kind, detail string) error {
	e := a.e
	if detail == "" {
		detail = "{}"
	}
	res, err := a.tx.Exec(`INSERT INTO requests(session_id,agent_id,kind,tool_name,tool_use_id,detail,created_at) VALUES(?,?,?,?,?,?,?)`,
		e.SessionID, e.AgentID, kind, e.ToolName, e.ToolUseID, detail, e.HookTS)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	// Late arrival: the outcome may already be known.
	var postTS int64
	err = a.tx.QueryRow(`SELECT hook_ts FROM events WHERE session_id=? AND agent_id=? AND tool_name=? AND event IN ('PostToolUse','PostToolUseFailure') AND hook_ts>? ORDER BY hook_ts LIMIT 1`,
		e.SessionID, e.AgentID, e.ToolName, e.HookTS).Scan(&postTS)
	if err == nil {
		r := "approved"
		if kind == "question" {
			r = "answered"
		}
		return a.exec(`UPDATE requests SET resolved_at=?,resolution=?,resolution_confirmed=1 WHERE id=?`, postTS, r, id)
	}
	return nil
}

func (a *applier) resolveRequests(kind, tool, toolUseID, resolution string, confirmed bool, ts int64) error {
	e := a.e
	q := `UPDATE requests SET resolved_at=?,resolution=?,resolution_confirmed=? WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind=? AND created_at<=?`
	args := []any{ts, resolution, b2i(confirmed), e.SessionID, e.AgentID, kind, ts}
	if tool != "" {
		q += ` AND tool_name=?`
		args = append(args, tool)
	}
	if toolUseID != "" {
		q += ` AND (tool_use_id=? OR tool_use_id='')`
		args = append(args, toolUseID)
	}
	return a.exec(q, args...)
}

func (a *applier) resolveRequestsBefore(kind, resolution string, confirmed bool, ts int64) error {
	e := a.e
	return a.exec(`UPDATE requests SET resolved_at=?,resolution=?,resolution_confirmed=? WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind=? AND created_at<?`,
		ts, resolution, b2i(confirmed), e.SessionID, e.AgentID, kind, ts)
}

func (a *applier) closeAllRequests(resolution string) error {
	e := a.e
	return a.exec(`UPDATE requests SET resolved_at=?,resolution=?,resolution_confirmed=1 WHERE resolved_at IS NULL AND session_id=?`,
		e.HookTS, resolution, e.SessionID)
}

// linkSpawn gives a new subagent a provisional (inferred) parent: the most recent unmatched
// Agent-tool call of the same type in the session. It is confirmed later by PostToolUse(Agent).
func (a *applier) linkSpawn() error {
	e := a.e
	var confirmed int
	var parent string
	_ = a.tx.QueryRow(`SELECT parent_confirmed,parent_agent_id FROM agents WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID).Scan(&confirmed, &parent)
	if confirmed == 1 || parent != "" {
		return nil // already linked (in-process teammates fire SubagentStart on every message)
	}
	var toolUseID, parentID, desc string
	err := a.tx.QueryRow(`SELECT tool_use_id,parent_agent_id,description FROM spawns
		WHERE session_id=? AND child_agent_id='' AND (subagent_type=? OR subagent_type='' OR ?='') AND hook_ts<=?
		ORDER BY hook_ts DESC LIMIT 1`, e.SessionID, e.AgentType, e.AgentType, e.HookTS).Scan(&toolUseID, &parentID, &desc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := a.exec(`UPDATE spawns SET child_agent_id=? WHERE session_id=? AND tool_use_id=?`, e.AgentID, e.SessionID, toolUseID); err != nil {
		return err
	}
	return a.exec(`UPDATE agents SET parent_agent_id=?,parent_confirmed=0,spawn_tool_use_id=?,description=CASE WHEN description='' THEN ? ELSE description END
		WHERE session_id=? AND agent_id=?`, parentID, toolUseID, desc, e.SessionID, e.AgentID)
}

// confirmParent: PostToolUse of the Agent tool names the agent it started (tool_response.agentId).
func (a *applier) confirmParent(child string) error {
	e := a.e
	var desc, stype string
	_ = a.tx.QueryRow(`SELECT description,subagent_type FROM spawns WHERE session_id=? AND tool_use_id=?`, e.SessionID, e.ToolUseID).Scan(&desc, &stype)
	if err := a.exec(`INSERT OR IGNORE INTO agents(session_id,agent_id,agent_type,state,state_since,started_at,last_event_at,last_ts) VALUES(?,?,?,?,?,?,?,0)`,
		e.SessionID, child, stype, StateWorking, e.HookTS, e.HookTS, e.HookTS); err != nil {
		return err
	}
	// If the provisional link pointed this spawn at another agent, undo it.
	if err := a.exec(`UPDATE agents SET parent_agent_id='',spawn_tool_use_id='' WHERE session_id=? AND spawn_tool_use_id=? AND agent_id<>? AND parent_confirmed=0`,
		e.SessionID, e.ToolUseID, child); err != nil {
		return err
	}
	if err := a.exec(`UPDATE spawns SET child_agent_id=? WHERE session_id=? AND tool_use_id=?`, child, e.SessionID, e.ToolUseID); err != nil {
		return err
	}
	return a.exec(`UPDATE agents SET parent_agent_id=?,parent_confirmed=1,spawn_tool_use_id=?,description=CASE WHEN description='' THEN ? ELSE description END
		WHERE session_id=? AND agent_id=?`, e.AgentID, e.ToolUseID, desc, e.SessionID, child)
}

// recomputeSession derives the session state from its agents.
func (a *applier) recomputeSession() error {
	return recompute(a.tx, a.e.SessionID)
}

type execQuerier interface {
	Exec(string, ...any) (sql.Result, error)
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func recompute(q execQuerier, sessionID string) error {
	var ended sql.NullInt64
	var cur string
	if err := q.QueryRow(`SELECT ended_at,state FROM sessions WHERE session_id=?`, sessionID).Scan(&ended, &cur); err != nil {
		return err
	}
	state := StateIdle
	switch {
	case cur == StateLost:
		state = StateLost
	case ended.Valid:
		state = StateEnded
	default:
		rows, err := q.Query(`SELECT state FROM agents WHERE session_id=?`, sessionID)
		if err != nil {
			return err
		}
		has := map[string]bool{}
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			has[s] = true
		}
		rows.Close()
		switch {
		case has[StateWaitingPermission] || has[StateWaitingInput]:
			state = "attention"
		case has[StateTool] || has[StateWorking]:
			state = StateWorking
		case has[StateError]:
			state = StateError
		}
	}
	_, err := q.Exec(`UPDATE sessions SET state=? WHERE session_id=?`, state, sessionID)
	return err
}

// MarkLost flags a session whose Claude process no longer exists (checked by the caller).
func (s *Store) MarkLost(sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := at.UnixNano()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE sessions SET state=?,ended_at=?,end_reason='process_gone' WHERE session_id=? AND ended_at IS NULL`, StateLost, ts, sessionID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE agents SET state=?,state_since=?,current_tool='',current_tool_use_id='',current_detail='' WHERE session_id=? AND state NOT IN (?,?)`,
		StateLost, ts, sessionID, StateFinished, StateEnded); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE requests SET resolved_at=?,resolution='session_lost',resolution_confirmed=1 WHERE resolved_at IS NULL AND session_id=?`, ts, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func strOf(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
