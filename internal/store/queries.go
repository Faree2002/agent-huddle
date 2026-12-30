package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// Project / Session / Agent / Request / EventRow are the read models sent to the UI.
type Project struct {
	ProjectID string `json:"project_id"`
	Root      string `json:"root"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Alias     string `json:"alias"`
	LastSeen  int64  `json:"last_seen"`
}

type Session struct {
	SessionID         string          `json:"session_id"`
	Provider          string          `json:"provider"`
	ProviderSessionID string          `json:"provider_session_id"`
	Identity          string          `json:"identity"`
	ProjectID         string          `json:"project_id"`
	Cwd               string          `json:"cwd"`
	WorktreeRoot      string          `json:"worktree_root"`
	IsWorktree        bool            `json:"is_worktree"`
	Branch            string          `json:"branch"`
	TranscriptPath    string          `json:"transcript_path"`
	ClaudePID         int             `json:"claude_pid"`
	PermissionMode    string          `json:"permission_mode"`
	Title             string          `json:"title"`
	Alias             string          `json:"alias"`
	State             string          `json:"state"`
	StartedAt         int64           `json:"started_at"`
	LastEventAt       int64           `json:"last_event_at"`
	EndedAt           *int64          `json:"ended_at"`
	EndReason         string          `json:"end_reason"`
	BgTasks           json.RawMessage `json:"bg_tasks"`
	Origin            string          `json:"origin"`
	EventCount        int             `json:"event_count"`
}

type Agent struct {
	SessionID           string          `json:"session_id"`
	AgentID             string          `json:"agent_id"`
	AgentType           string          `json:"agent_type"`
	TeammateName        string          `json:"teammate_name"`
	Description         string          `json:"description"`
	ParentAgentID       string          `json:"parent_agent_id"`
	ParentConfirmed     bool            `json:"parent_confirmed"`
	ParentProvenance    string          `json:"parent_provenance"`
	Alias               string          `json:"alias"`
	Role                string          `json:"role"`
	State               string          `json:"state"`
	StateSince          int64           `json:"state_since"`
	CurrentTool         string          `json:"current_tool"`
	CurrentDetail       json.RawMessage `json:"current_detail"`
	ErrorType           string          `json:"error_type"`
	ToolCount           int             `json:"tool_count"`
	ErrorCount          int             `json:"error_count"`
	ConsecutiveFailures int             `json:"consecutive_failures"`
	LastFailedTool      string          `json:"last_failed_tool"`
	LastMessage         string          `json:"last_message"`
	TranscriptPath      string          `json:"transcript_path"`
	StartedAt           int64           `json:"started_at"`
	LastEventAt         int64           `json:"last_event_at"`
	EndedAt             *int64          `json:"ended_at"`
}

type Request struct {
	ID                  int64           `json:"id"`
	SessionID           string          `json:"session_id"`
	AgentID             string          `json:"agent_id"`
	Kind                string          `json:"kind"`
	ToolName            string          `json:"tool_name"`
	Detail              json.RawMessage `json:"detail"`
	CreatedAt           int64           `json:"created_at"`
	ResolvedAt          *int64          `json:"resolved_at"`
	Resolution          string          `json:"resolution"`
	ResolutionConfirmed bool            `json:"resolution_confirmed"`
}

type EventRow struct {
	ID         int64           `json:"id"`
	SessionID  string          `json:"session_id"`
	AgentID    string          `json:"agent_id"`
	AgentType  string          `json:"agent_type"`
	Event      string          `json:"event"` // provider's original event name
	Provider   string          `json:"provider"`
	EventType  string          `json:"event_type"`
	TypeExact  bool            `json:"type_exact"`
	Status     string          `json:"status"`
	Category   string          `json:"tool_category"`
	Identity   string          `json:"identity"`
	Schema     int             `json:"schema_version"`
	ToolName   string          `json:"tool_name"`
	ToolUseID  string          `json:"tool_use_id"`
	HookTS     int64           `json:"hook_ts"`
	ReceivedAt int64           `json:"received_at"`
	Origin     string          `json:"origin"`
	Detail     json.RawMessage `json:"detail"`
}

// Snapshot is everything the overview needs in one request.
type Snapshot struct {
	Now      int64      `json:"now"`
	Projects []Project  `json:"projects"`
	Sessions []Session  `json:"sessions"`
	Agents   []Agent    `json:"agents"`
	Requests []Request  `json:"requests"` // open requests
	Recent   []EventRow `json:"recent"`   // latest events (timeline)
	Errors   []EventRow `json:"errors"`   // latest error events
}

const sessionCols = `session_id,provider,provider_session_id,identity,project_id,cwd,worktree_root,is_worktree,branch,transcript_path,claude_pid,permission_mode,title,alias,state,started_at,last_event_at,ended_at,end_reason,bg_tasks,origin,event_count`
const agentCols = `session_id,agent_id,agent_type,teammate_name,description,parent_agent_id,parent_confirmed,parent_provenance,alias,role,state,state_since,current_tool,current_detail,error_type,tool_count,error_count,consecutive_failures,last_failed_tool,last_message,transcript_path,started_at,last_event_at,ended_at`
const eventCols = `id,session_id,agent_id,agent_type,event,tool_name,tool_use_id,hook_ts,received_at,origin,detail,provider,event_type,type_exact,status,tool_category,identity,schema_version`
const requestCols = `id,session_id,agent_id,kind,tool_name,detail,created_at,resolved_at,resolution,resolution_confirmed`

// Snapshot returns live sessions plus those that ended within keepEnded.
func (s *Store) Snapshot(keepEnded time.Duration) (*Snapshot, error) {
	now := time.Now().UnixNano()
	cut := now - keepEnded.Nanoseconds()
	snap := &Snapshot{Now: now}
	var err error
	if snap.Sessions, err = s.sessions(`WHERE ended_at IS NULL OR ended_at>=? ORDER BY last_event_at DESC LIMIT 500`, cut); err != nil {
		return nil, err
	}
	if snap.Projects, err = s.projects(`WHERE project_id IN (SELECT project_id FROM sessions WHERE ended_at IS NULL OR ended_at>=?) ORDER BY last_seen DESC`, cut); err != nil {
		return nil, err
	}
	if snap.Agents, err = s.agents(`WHERE session_id IN (SELECT session_id FROM sessions WHERE ended_at IS NULL OR ended_at>=?) ORDER BY started_at`, cut); err != nil {
		return nil, err
	}
	if snap.Requests, err = s.requests(`WHERE resolved_at IS NULL ORDER BY created_at`); err != nil {
		return nil, err
	}
	if snap.Recent, err = s.Events(EventFilter{Limit: 150}); err != nil {
		return nil, err
	}
	if snap.Errors, err = s.Events(EventFilter{Limit: 50, ErrorsOnly: true}); err != nil {
		return nil, err
	}
	return snap, nil
}

// SessionView returns one session with its agents and open requests (used for live updates).
func (s *Store) SessionView(sessionID string) (*Session, []Agent, []Request, error) {
	ss, err := s.sessions(`WHERE session_id=?`, sessionID)
	if err != nil || len(ss) == 0 {
		return nil, nil, nil, err
	}
	ag, err := s.agents(`WHERE session_id=? ORDER BY started_at`, sessionID)
	if err != nil {
		return nil, nil, nil, err
	}
	rq, err := s.requests(`WHERE session_id=? AND resolved_at IS NULL ORDER BY created_at`, sessionID)
	if err != nil {
		return nil, nil, nil, err
	}
	return &ss[0], ag, rq, nil
}

// ProjectOf returns the project row for a session (live updates).
func (s *Store) ProjectOf(sessionID string) (*Project, error) {
	ps, err := s.projects(`WHERE project_id=(SELECT project_id FROM sessions WHERE session_id=?)`, sessionID)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// LiveSession is a session that may need a liveness check.
type LiveSession struct {
	PID         int
	LastEventAt int64
}

// LiveSessionsWithPID lists not-ended sessions with a known Claude Code process id.
func (s *Store) LiveSessionsWithPID() (map[string]LiveSession, error) {
	rows, err := s.db.Query(`SELECT session_id,claude_pid,last_event_at FROM sessions WHERE ended_at IS NULL AND claude_pid>1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LiveSession{}
	for rows.Next() {
		var id string
		var ls LiveSession
		if err := rows.Scan(&id, &ls.PID, &ls.LastEventAt); err != nil {
			return nil, err
		}
		out[id] = ls
	}
	return out, rows.Err()
}

// EventFilter selects timeline rows.
type EventFilter struct {
	SessionID  string
	AgentID    string
	BeforeID   int64
	Limit      int
	ErrorsOnly bool
}

func (s *Store) Events(f EventFilter) ([]EventRow, error) {
	q := `SELECT ` + eventCols + ` FROM events WHERE 1=1`
	var args []any
	if f.SessionID != "" {
		q += ` AND session_id=?`
		args = append(args, f.SessionID)
	}
	if f.AgentID != "" {
		q += ` AND agent_id=?`
		args = append(args, f.AgentID)
	}
	if f.BeforeID > 0 {
		q += ` AND id<?`
		args = append(args, f.BeforeID)
	}
	if f.ErrorsOnly {
		q += ` AND event_type IN ('tool.failed','turn.failed','permission.denied')`
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	q += ` ORDER BY hook_ts DESC, id DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EventRow{}
	for rows.Next() {
		var r EventRow
		var detail string
		var exact int
		if err := rows.Scan(&r.ID, &r.SessionID, &r.AgentID, &r.AgentType, &r.Event, &r.ToolName, &r.ToolUseID, &r.HookTS, &r.ReceivedAt, &r.Origin, &detail,
			&r.Provider, &r.EventType, &exact, &r.Status, &r.Category, &r.Identity, &r.Schema); err != nil {
			return nil, err
		}
		r.TypeExact = exact == 1
		r.Detail = rawOrNull(detail)
		out = append(out, r)
	}
	return out, rows.Err()
}

// EventByID returns one stored event (for broadcasting what was just applied).
func (s *Store) EventByID(id int64) (*EventRow, error) {
	var r EventRow
	var detail string
	var exact int
	err := s.db.QueryRow(`SELECT `+eventCols+` FROM events WHERE id=?`, id).Scan(&r.ID, &r.SessionID, &r.AgentID, &r.AgentType, &r.Event, &r.ToolName, &r.ToolUseID, &r.HookTS, &r.ReceivedAt, &r.Origin, &detail,
		&r.Provider, &r.EventType, &exact, &r.Status, &r.Category, &r.Identity, &r.Schema)
	if err != nil {
		return nil, err
	}
	r.TypeExact = exact == 1
	r.Detail = rawOrNull(detail)
	return &r, nil
}

// SetAgentLabel stores a Huddle-only alias/role. It never touches Claude.
func (s *Store) SetAgentLabel(sessionID, agentID, alias, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE agents SET alias=?,role=? WHERE session_id=? AND agent_id=?`, alias, role, sessionID, agentID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Stats returns basic database counters for `huddle status`.
func (s *Store) Stats() (map[string]int64, error) {
	out := map[string]int64{}
	for _, t := range []string{"projects", "sessions", "agents", "events", "requests", "rejects"} {
		// An older schema opened read-only (status) may lack newer tables: they count 0.
		var exists int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, t).Scan(&exists); err != nil {
			return nil, err
		}
		if exists == 0 {
			out[t] = 0
			continue
		}
		var n int64
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + t).Scan(&n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, nil
}

func (s *Store) sessions(where string, args ...any) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionCols+` FROM sessions `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var r Session
		var isWT int
		var ended sql.NullInt64
		var bg string
		if err := rows.Scan(&r.SessionID, &r.Provider, &r.ProviderSessionID, &r.Identity, &r.ProjectID, &r.Cwd, &r.WorktreeRoot, &isWT, &r.Branch, &r.TranscriptPath, &r.ClaudePID, &r.PermissionMode,
			&r.Title, &r.Alias, &r.State, &r.StartedAt, &r.LastEventAt, &ended, &r.EndReason, &bg, &r.Origin, &r.EventCount); err != nil {
			return nil, err
		}
		r.IsWorktree = isWT == 1
		if ended.Valid {
			v := ended.Int64
			r.EndedAt = &v
		}
		r.BgTasks = rawOrNull(bg)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) projects(where string, args ...any) ([]Project, error) {
	rows, err := s.db.Query(`SELECT project_id,root,name,kind,alias,last_seen FROM projects `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var r Project
		if err := rows.Scan(&r.ProjectID, &r.Root, &r.Name, &r.Kind, &r.Alias, &r.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) agents(where string, args ...any) ([]Agent, error) {
	rows, err := s.db.Query(`SELECT `+agentCols+` FROM agents `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Agent{}
	for rows.Next() {
		var r Agent
		var pc int
		var cd string
		var ended sql.NullInt64
		if err := rows.Scan(&r.SessionID, &r.AgentID, &r.AgentType, &r.TeammateName, &r.Description, &r.ParentAgentID, &pc, &r.ParentProvenance, &r.Alias, &r.Role,
			&r.State, &r.StateSince, &r.CurrentTool, &cd, &r.ErrorType, &r.ToolCount, &r.ErrorCount, &r.ConsecutiveFailures, &r.LastFailedTool,
			&r.LastMessage, &r.TranscriptPath, &r.StartedAt, &r.LastEventAt, &ended); err != nil {
			return nil, err
		}
		r.ParentConfirmed = pc == 1
		r.CurrentDetail = rawOrNull(cd)
		if ended.Valid {
			v := ended.Int64
			r.EndedAt = &v
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) requests(where string, args ...any) ([]Request, error) {
	rows, err := s.db.Query(`SELECT `+requestCols+` FROM requests `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Request{}
	for rows.Next() {
		var r Request
		var detail string
		var resolved sql.NullInt64
		var conf int
		if err := rows.Scan(&r.ID, &r.SessionID, &r.AgentID, &r.Kind, &r.ToolName, &detail, &r.CreatedAt, &resolved, &r.Resolution, &conf); err != nil {
			return nil, err
		}
		r.Detail = rawOrNull(detail)
		if resolved.Valid {
			v := resolved.Int64
			r.ResolvedAt = &v
		}
		r.ResolutionConfirmed = conf == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// OpenRequests returns the session's requests still waiting for the user, oldest first.
func (s *Store) OpenRequests(sessionID string) ([]Request, error) {
	return s.requests(`WHERE resolved_at IS NULL AND session_id=? ORDER BY id`, sessionID)
}

// AllRequests is used by tests and the history view.
func (s *Store) AllRequests() ([]Request, error) { return s.requests(`ORDER BY id`) }

func rawOrNull(s string) json.RawMessage {
	if s == "" {
		return json.RawMessage("null")
	}
	return json.RawMessage(s)
}

// Prune deletes data older than the retention cutoff: events, requests and ended sessions (with
// their agents and spawn links). Live sessions are never pruned. Returns rows removed per table.
func (s *Store) Prune(before time.Time) (map[string]int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := before.UnixNano()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	out := map[string]int64{}
	stmts := []struct{ name, q string }{
		{"events", `DELETE FROM events WHERE hook_ts < ? AND session_id NOT IN (SELECT session_id FROM sessions WHERE ended_at IS NULL)`},
		{"requests", `DELETE FROM requests WHERE resolved_at IS NOT NULL AND resolved_at < ?`},
		{"agents", `DELETE FROM agents WHERE session_id IN (SELECT session_id FROM sessions WHERE ended_at IS NOT NULL AND ended_at < ?)`},
		{"spawns", `DELETE FROM spawns WHERE session_id IN (SELECT session_id FROM sessions WHERE ended_at IS NOT NULL AND ended_at < ?)`},
		{"sessions", `DELETE FROM sessions WHERE ended_at IS NOT NULL AND ended_at < ?`},
		{"rejects", `DELETE FROM rejects WHERE received_at < ?`},
		{"projects", `DELETE FROM projects WHERE last_seen < ? AND project_id NOT IN (SELECT DISTINCT project_id FROM sessions)`},
	}
	for _, st := range stmts {
		res, err := tx.Exec(st.q, cut)
		if err != nil {
			return nil, fmt.Errorf("prune %s: %w", st.name, err)
		}
		out[st.name], _ = res.RowsAffected()
	}
	return out, tx.Commit()
}

// RecordReject stores metadata about an envelope that produced no events (never its payload).
func (s *Store) RecordReject(provider, reason, detail, providerEvent string, size int, origin string, at int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`INSERT INTO rejects(received_at,provider,reason,detail,provider_event,size,origin) VALUES(?,?,?,?,?,?,?)`,
		at, truncate(provider, 64), truncate(reason, 64), truncate(detail, 300), truncate(providerEvent, 128), size, origin)
	return err
}

// RejectStat counts rejected envelopes per provider and reason.
type RejectStat struct {
	Provider string `json:"provider"`
	Reason   string `json:"reason"`
	Count    int64  `json:"count"`
	Last     int64  `json:"last"`
	Detail   string `json:"detail"` // most recent detail (for diagnosis)
}

// RejectStats summarises rejects since a time. A spike of provider_mismatch / adapter_error /
// invalid_event for one provider is the signal of an incompatible hook format change.
func (s *Store) RejectStats(since int64) ([]RejectStat, error) {
	rows, err := s.db.Query(`SELECT provider, reason, count(*), max(received_at),
		(SELECT detail FROM rejects r2 WHERE r2.provider=r.provider AND r2.reason=r.reason ORDER BY received_at DESC LIMIT 1)
		FROM rejects r WHERE received_at >= ? GROUP BY provider, reason ORDER BY count(*) DESC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RejectStat{}
	for rows.Next() {
		var r RejectStat
		if err := rows.Scan(&r.Provider, &r.Reason, &r.Count, &r.Last, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
