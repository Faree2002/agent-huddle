// Package store persists Huddle's data in SQLite and applies the rule-based state machine.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/projects"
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
	schema   int
	// Recovered is the path a corrupt database was moved to when Open replaced it with a new
	// one (WithRecovery). Empty when nothing was recovered.
	Recovered string
}

// Option configures Open.
type Option func(*options)

type options struct {
	legacyTypes map[string]core.EventType
	backupDir   string
	recover     bool
	logf        func(string, ...any)
}

// WithLegacyEventTypes gives the v1→v2 migration the canonical type of each schema-v1 event name.
func WithLegacyEventTypes(m map[string]core.EventType) Option {
	return func(o *options) { o.legacyTypes = m }
}

// WithRecovery is what the app uses: migrations back the database up to backupDir first, and a
// database that fails PRAGMA quick_check is moved aside (never deleted) and replaced by a new
// one. logf (optional) receives what happened.
func WithRecovery(backupDir string, logf func(string, ...any)) Option {
	return func(o *options) { o.backupDir, o.recover, o.logf = backupDir, true, logf }
}

const dsnPragmas = "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"

// Open opens (or creates) the database at path and migrates it to the current schema. A
// migration always backs the database up first (to WithRecovery's dir, or "backups" next to the
// database) and does not run if the backup fails.
func Open(path string, resolver *projects.Resolver, opts ...Option) (*Store, error) {
	o := options{logf: func(string, ...any) {}}
	for _, f := range opts {
		f(&o)
	}
	if o.logf == nil {
		o.logf = func(string, ...any) {}
	}
	if o.backupDir == "" && path != ":memory:" {
		o.backupDir = filepath.Join(filepath.Dir(path), "backups")
	}
	var recovered string
	if o.recover && path != ":memory:" {
		var err error
		if recovered, err = checkOrQuarantine(path, o.logf); err != nil {
			return nil, err
		}
	}
	dsn := fileURI(path) + dsnPragmas
	if path == ":memory:" {
		dsn = ":memory:"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	backup := func(v int) error {
		if path == ":memory:" {
			return nil
		}
		return backupBeforeMigrate(db, o.backupDir, v, o.logf)
	}
	if err := migrate(db, o.legacyTypes, backup); err != nil {
		db.Close()
		return nil, err
	}
	if resolver == nil {
		resolver = projects.NewResolver()
	}
	return &Store{db: db, resolver: resolver, schema: SchemaVersion, Recovered: recovered}, nil
}

// fileURI is the address of a database file. SQLite reads it as a URI, where these mean something
// else, and a folder can have them in its name.
func fileURI(path string) string {
	return "file:" + strings.NewReplacer("%", "%25", "#", "%23", "?", "%3f").Replace(path)
}

// OpenReadOnly opens the database for diagnostics: no migration, no backup, no writes. The
// schema may be older than SchemaVersion (see SchemaVersion method); queries may then fail.
func OpenReadOnly(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, resolver: projects.NewResolver(), schema: v}, nil
}

// SchemaVersion is the schema of the open database (OpenReadOnly may open an older one).
func (s *Store) SchemaVersion() int { return s.schema }

// SchemaVersion is the database schema this build writes. A database written by a newer
// Agent Huddle is refused instead of being misread or downgraded.
const SchemaVersion = 2

func migrate(db *sql.DB, legacyTypes map[string]core.EventType, backup func(v int) error) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > SchemaVersion {
		return fmt.Errorf("la base de datos es de una versión más nueva de Agent Huddle (esquema %d > %d)", v, SchemaVersion)
	}
	if v == SchemaVersion {
		return nil
	}
	if v > 0 && backup != nil {
		// Existing data: never migrate without a copy to go back to.
		if err := backup(v); err != nil {
			return fmt.Errorf("no se pudo respaldar la base antes de actualizarla (no se modificó): %w", err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if v < 1 {
		if _, err := tx.Exec(schemaV1); err != nil {
			return fmt.Errorf("creando esquema: %w", err)
		}
	}
	if _, err := tx.Exec(migrateV2); err != nil {
		return fmt.Errorf("migrando a esquema 2: %w", err)
	}
	for name, typ := range legacyTypes {
		if _, err := tx.Exec(`UPDATE events SET event_type=? WHERE schema_version=1 AND event=?`, string(typ), name); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`PRAGMA user_version = 2`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.Close() }

// DedupWindow: the same occurrence reported twice within this window (e.g. a hook registered in
// two configuration files) is stored once.
const DedupWindow = 2 * time.Second

// Apply stores a validated canonical event and updates sessions, agents and requests. It returns
// the id of the stored event, or dup=true when the event was already recorded (nothing changes).
// The project is resolved before taking the write lock (it may run git).
func (s *Store) Apply(e *core.Event) (id int64, dup bool, err error) {
	if e.SessionFromProcess {
		err := s.db.QueryRow(`SELECT session_id,provider_session_id FROM sessions WHERE provider=? AND claude_pid=? AND claude_pid>1 ORDER BY last_event_at DESC LIMIT 1`,
			e.Provider, e.PPID).Scan(&e.SessionID, &e.ProviderSessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, true, nil // nobody to attach it to: showing it as a session would be false
		}
		if err != nil {
			return 0, false, err
		}
	}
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
		return 0, false, err
	}
	defer tx.Rollback()

	// Exact replays (same hook invocation delivered twice, e.g. POST + spool) always deduplicate.
	// Same-content events within the window only deduplicate when they carry a natural unique id
	// (tool_use_id / prompt_id): then identical content is certainly the same occurrence reported
	// by two hook registrations. Events without such an id are never collapsed (they could be
	// genuinely repeated, e.g. the same failure three times).
	hasNaturalID := 0
	if e.ToolUseID != "" || e.PromptID != "" {
		hasNaturalID = 1
	}
	var seen int
	_ = tx.QueryRow(`SELECT 1 FROM events WHERE event_id=? OR (?=1 AND content_hash=? AND hook_ts BETWEEN ? AND ?) LIMIT 1`,
		e.EventID, hasNaturalID, e.ContentHash, e.HookTS-DedupWindow.Nanoseconds(), e.HookTS+DedupWindow.Nanoseconds()).Scan(&seen)
	if seen == 1 {
		return 0, true, nil
	}
	a := &applier{tx: tx, e: e}
	id, err = a.run(pinfo)
	if err != nil {
		return 0, false, err
	}
	return id, false, tx.Commit()
}

type applier struct {
	tx *sql.Tx
	e  *core.Event
}

func (a *applier) exec(q string, args ...any) error {
	_, err := a.tx.Exec(q, args...)
	return err
}

func (a *applier) run(pinfo *projects.Info) (int64, error) {
	e := a.e
	if err := a.nameAskingTool(); err != nil {
		return 0, err
	}
	detail := ""
	if len(e.Detail) > 0 {
		b, _ := json.Marshal(e.Detail)
		detail = string(b)
	}
	res, err := a.tx.Exec(`INSERT INTO events(session_id,agent_id,agent_type,event,tool_name,tool_use_id,prompt_id,hook_ts,received_at,origin,detail,
		provider,event_type,type_exact,schema_version,event_id,content_hash,identity,status,tool_category)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, e.SessionID, e.AgentID, e.AgentType, e.ProviderEvent, e.ToolName, e.ToolUseID, e.PromptID,
		e.HookTS, e.ReceivedAt, e.Origin, detail, e.Provider, string(e.Type), b2i(e.TypeExact), e.SchemaVersion, e.EventID, e.ContentHash,
		string(e.Identity), e.Status, string(e.ToolCategory))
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
		return a.exec(`INSERT INTO sessions(session_id,project_id,cwd,worktree_root,is_worktree,branch,transcript_path,claude_pid,permission_mode,state,started_at,last_event_at,origin,event_count,
			provider,provider_session_id,identity)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?)`,
			e.SessionID, pinfo.ProjectID, e.Cwd, pinfo.WorktreeRoot, b2i(pinfo.IsWorktree), pinfo.Branch, e.TranscriptPath, e.PPID,
			e.PermissionMode, StateIdle, e.HookTS, e.HookTS, e.Origin, e.Provider, e.ProviderSessionID, string(e.Identity))
	}
	if e.Identity == core.IdentityVerified {
		if err := a.exec(`UPDATE sessions SET identity='verified' WHERE session_id=?`, e.SessionID); err != nil {
			return err
		}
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
	if e.PPID > 1 && (e.Type == core.SessionStarted || e.Origin == core.OriginLive) {
		// An old start loaded late must not replace the current process.
		sets = append(sets, "claude_pid=CASE WHEN claude_pid<=1 OR ?>=last_event_at THEN ? ELSE claude_pid END")
		args = append(args, e.HookTS, e.PPID)
	}
	var state string
	var lastAt, endedAt int64
	_ = a.tx.QueryRow(`SELECT state,last_event_at,COALESCE(ended_at,0) FROM sessions WHERE session_id=?`, e.SessionID).Scan(&state, &lastAt, &endedAt)
	args = append(args, e.SessionID)
	if err := a.exec(`UPDATE sessions SET `+strings.Join(sets, ",")+` WHERE session_id=?`, args...); err != nil {
		return err
	}
	// New activity on a lost or ended session means it is alive again; an old event loaded late does
	// not. For a lost one, new means after its last event: ended_at is when the loss was noticed, and
	// it may have been resumed before that.
	if e.Type != core.SessionEnded {
		if (state == StateLost && e.HookTS > lastAt) || (state == StateEnded && e.HookTS > endedAt && e.Type == core.SessionStarted) {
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
	switch e.Type {
	case core.ToolStarted:
		if err := a.exec(`UPDATE agents SET tool_count=tool_count+1 WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID); err != nil {
			return err
		}
		if e.ToolCategory == core.ToolAgentSpawn && e.ToolUseID != "" {
			if err := a.exec(`INSERT OR IGNORE INTO spawns(session_id,tool_use_id,parent_agent_id,subagent_type,description,hook_ts) VALUES(?,?,?,?,?,?)`,
				e.SessionID, e.ToolUseID, e.AgentID, strOf(d, "subagent_type"), strOf(d, "description"), e.HookTS); err != nil {
				return err
			}
			// The answer, which names the child, may have been applied before this call.
			if err := a.exec(`UPDATE spawns SET child_agent_id=(SELECT agent_id FROM agents WHERE session_id=? AND spawn_tool_use_id=?)
				WHERE session_id=? AND tool_use_id=? AND child_agent_id=''
				AND EXISTS (SELECT 1 FROM agents WHERE session_id=? AND spawn_tool_use_id=?)`,
				e.SessionID, e.ToolUseID, e.SessionID, e.ToolUseID, e.SessionID, e.ToolUseID); err != nil {
				return err
			}
			if err := a.exec(`UPDATE agents SET description=? WHERE session_id=? AND spawn_tool_use_id=? AND description=''`,
				strOf(d, "description"), e.SessionID, e.ToolUseID); err != nil {
				return err
			}
		}
		if e.ToolCategory == core.ToolUserQuestion {
			if err := a.openRequest("question", detailJSON); err != nil {
				return err
			}
		}
	case core.PermissionRequest:
		if err := a.openRequest("permission", detailJSON); err != nil {
			return err
		}
	case core.ToolCompleted, core.ToolFailed:
		ok := e.Type == core.ToolCompleted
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
		if e.ToolUseID == "" && !ok && e.ToolCategory == core.ToolAgentSpawn {
			if err := a.stopRejectedSubagent(); err != nil {
				return err
			}
		}
		if e.ToolUseID == "" {
			// Without call ids, two calls of one tool are told apart by what they act on, and a
			// request nobody could name only closes, without saying how.
			if err := a.exec(`UPDATE requests SET resolved_at=?,resolution='closed_without_tool',resolution_confirmed=0
				WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind='permission' AND tool_name='' AND created_at<=?`,
				e.HookTS, e.SessionID, e.AgentID, e.HookTS); err != nil {
				return err
			}
			if on := targetOf(d); on != "" {
				if err := a.exec(`UPDATE requests SET resolved_at=?,resolution=?,resolution_confirmed=1 WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind='permission'
					AND tool_name=? AND created_at<=? AND coalesce(json_extract(detail,'$.command'),json_extract(detail,'$.file_path'),json_extract(detail,'$.url'),?)=?`,
					e.HookTS, res, e.SessionID, e.AgentID, e.ToolName, e.HookTS, on, on); err != nil {
					return err
				}
				break
			}
		}
		if err := a.resolveRequests("permission", e.ToolName, "", res, true, e.HookTS); err != nil {
			return err
		}
		if e.ToolCategory == core.ToolUserQuestion {
			r := "answered"
			if !ok {
				r = "failed"
			}
			if err := a.resolveRequests("question", e.ToolName, e.ToolUseID, r, true, e.HookTS); err != nil {
				return err
			}
		}
		if e.SpawnedAgentID != "" && ok {
			if err := a.confirmParent(e.SpawnedAgentID); err != nil {
				return err
			}
			if strOf(d, "resp_status") == "completed" && d["resp_isAsync"] != true {
				if err := a.finishSubagent(e.SpawnedAgentID); err != nil {
					return err
				}
			}
		}
	case core.PermissionDenied:
		if err := a.resolveRequests("permission", e.ToolName, "", "denied_auto", true, e.HookTS); err != nil {
			return err
		}
	case core.AgentStarted:
		if e.ParentAgentID != "" {
			if err := a.setParent(e.ParentAgentID, e.ParentProvenance); err != nil {
				return err
			}
		} else if err := a.linkSpawn(); err != nil {
			return err
		}
	case core.TurnFailed:
		if err := a.exec(`UPDATE agents SET error_count=error_count+1 WHERE session_id=? AND agent_id=?`, e.SessionID, e.AgentID); err != nil {
			return err
		}
	case core.TaskCreated, core.TaskCompleted, core.AgentIdle:
		if tn := strOf(d, "teammate_name"); tn != "" && e.AgentID != core.MainAgent {
			if err := a.exec(`UPDATE agents SET teammate_name=? WHERE session_id=? AND agent_id=?`, tn, e.SessionID, e.AgentID); err != nil {
				return err
			}
		}
	}

	if e.Type == core.SessionEnded {
		if err := a.exec(`UPDATE sessions SET ended_at=?,end_reason=? WHERE session_id=?`, e.HookTS, strOf(d, "reason"), e.SessionID); err != nil {
			return err
		}
		if err := a.exec(`UPDATE agents SET state=?,state_since=?,ended_at=?,current_tool='',current_tool_use_id='',current_detail=''
			WHERE session_id=? AND state NOT IN (?,?)`, StateEnded, e.HookTS, e.HookTS, e.SessionID, StateFinished, StateEnded); err != nil {
			return err
		}
		return a.closeAllRequests("session_ended")
	}

	// The first request names the session, whatever order its hooks came in. Versions before 1.1 could
	// keep an envelope of tags instead of the request: the next one replaces it.
	if e.Type == core.TurnStarted && e.AgentID == core.MainAgent && d["system_turn"] != true {
		if p := strOf(d, "prompt"); p != "" {
			if err := a.exec(`UPDATE sessions SET title=? WHERE session_id=? AND (title='' OR title LIKE '<relay from=%' OR title LIKE '<wake reason=%')`, truncate(p, 140), e.SessionID); err != nil {
				return err
			}
		}
	}

	if !fresh {
		if over, err := a.endedSince(e.HookTS); err != nil || (over && e.Type != core.AgentStopped) {
			return err
		}
		var err error
		if fresh, err = a.lateButDecisive(detailJSON); err != nil || !fresh {
			return err // out-of-order event: keep the newer state
		}
	} else if stale, err := a.alreadySettled(detailJSON); err != nil || stale {
		return err
	}

	clearTool := `current_tool='',current_tool_use_id='',current_detail=''`
	noLoop := `,consecutive_failures=0,last_failed_tool=''` // failures only make a loop within one turn
	switch e.Type {
	case core.SessionStarted:
		if strOf(d, "source") == "compact" {
			return nil // the context was compacted, often in the middle of a turn that goes on
		}
		return a.setState(e.AgentID, StateIdle, clearTool+noLoop+`,error_type=''`)
	case core.TurnStarted:
		return a.setState(e.AgentID, StateWorking, clearTool+noLoop+`,error_type=''`)
	case core.ToolStarted:
		st := StateTool
		if e.ToolCategory == core.ToolUserQuestion {
			st = StateWaitingInput
		}
		// Moving on to another tool means an earlier pending permission was not executed.
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		return a.setState(e.AgentID, st, `current_tool=?,current_tool_use_id=?,current_detail=?`, e.ToolName, e.ToolUseID, detailJSON)
	case core.PermissionRequest:
		return a.setState(e.AgentID, StateWaitingPermission, `current_tool=?,current_detail=?`, e.ToolName, detailJSON)
	case core.ToolCompleted, core.ToolFailed, core.PermissionDenied:
		if e.ToolUseID == "" {
			// Another tool of the same turn may still be asking.
			var tool, det string
			err := a.tx.QueryRow(`SELECT tool_name,detail FROM requests WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind='permission' AND tool_name<>''
				ORDER BY created_at DESC LIMIT 1`, e.SessionID, e.AgentID).Scan(&tool, &det)
			if err == nil {
				return a.setState(e.AgentID, StateWaitingPermission, `current_tool=?,current_detail=?`, tool, det)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		return a.setState(e.AgentID, StateWorking, clearTool)
	case core.AgentStarted:
		return a.setState(e.AgentID, StateWorking, clearTool+`,ended_at=NULL`)
	case core.AgentStopped:
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		return a.setState(e.AgentID, StateFinished, clearTool+`,ended_at=?,last_message=?,transcript_path=?`,
			e.HookTS, strOf(d, "last_message"), strOf(d, "agent_transcript_path"))
	case core.TurnCompleted:
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		bg := "[]"
		if t, ok := d["background_tasks"]; ok {
			b, _ := json.Marshal(t)
			bg = string(b)
		}
		if e.AgentID == core.MainAgent {
			if err := a.exec(`UPDATE sessions SET bg_tasks=? WHERE session_id=?`, bg, e.SessionID); err != nil {
				return err
			}
		}
		return a.setState(e.AgentID, StateIdle, clearTool+noLoop+`,last_message=?`, strOf(d, "last_message"))
	case core.TurnInterrupted:
		if err := a.resolveRequestsBefore("permission", "closed_without_tool", false, e.HookTS); err != nil {
			return err
		}
		return a.setState(e.AgentID, StateIdle, clearTool+noLoop)
	case core.TurnFailed:
		return a.setState(e.AgentID, StateError, clearTool+`,error_type=?,last_message=?`, strOf(d, "error"), strOf(d, "last_message"))
	case core.AgentIdle:
		return a.setState(e.AgentID, StateIdle, clearTool)
	}
	return nil
}

// Hooks run as separate processes, so two events a few milliseconds apart can be timestamped in the
// wrong order (Codex also starts a shell for each one). The next two functions use what the events
// say about each other (same tool call, same turn) to keep such a swap from freezing an agent in a
// state it already left.

// alreadySettled reports whether a newer-looking event was in fact already overtaken: a tool that
// starts after its own result or after asking for its own permission, a result of a tool started
// before the turn closed, a turn stamped just after its own first tool, or a session start stamped
// just after the first turn began.
func (a *applier) alreadySettled(detail string) (bool, error) {
	e := a.e
	if e.Type == core.ToolStarted {
		asked, err := a.exists(`SELECT 1 FROM requests WHERE session_id=? AND agent_id=? AND kind='permission' AND resolved_at IS NULL
			AND tool_name=? AND detail=? AND created_at BETWEEN ? AND ? LIMIT 1`,
			e.SessionID, e.AgentID, e.ToolName, orEmptyObject(detail), e.HookTS-swapWindow.Nanoseconds(), e.HookTS)
		if asked || err != nil {
			return asked, err
		}
	}
	switch {
	case e.Type == core.ToolStarted && e.ToolUseID != "":
		return a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND tool_use_id=? AND event_type IN ('tool.completed','tool.failed') AND hook_ts BETWEEN ? AND ? LIMIT 1`,
			e.SessionID, e.AgentID, e.ToolUseID, e.HookTS-swapWindow.Nanoseconds(), e.HookTS)
	case (e.Type == core.ToolCompleted || e.Type == core.ToolFailed) && e.ToolUseID != "":
		// Two short index scans from the newest event back, so the cost does not grow with the session.
		var started int64
		err := a.tx.QueryRow(`SELECT hook_ts FROM events WHERE session_id=? AND agent_id=? AND tool_use_id=? AND event_type='tool.started' AND hook_ts<=?
			ORDER BY hook_ts DESC LIMIT 1`, e.SessionID, e.AgentID, e.ToolUseID, e.HookTS).Scan(&started)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if over, err := a.endedSince(started); over || err != nil {
			return over, err
		}
		var last string
		err = a.tx.QueryRow(`SELECT event_type FROM events WHERE session_id=? AND agent_id=? AND hook_ts>? AND hook_ts<=?
			AND event_type IN ('turn.completed','turn.interrupted','agent.stopped','turn.started','agent.started','tool.started')
			ORDER BY hook_ts DESC LIMIT 1`, e.SessionID, e.AgentID, started, e.HookTS).Scan(&last)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		switch core.EventType(last) {
		case core.TurnCompleted, core.TurnInterrupted, core.AgentStopped:
			return true, err
		}
		return false, err
	case (e.Type == core.TurnStarted || e.Type == core.AgentStarted) && e.PromptID != "":
		return a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND prompt_id=? AND event_type IN ('tool.started','permission.requested') AND hook_ts BETWEEN ? AND ? LIMIT 1`,
			e.SessionID, e.AgentID, e.PromptID, e.HookTS-swapWindow.Nanoseconds(), e.HookTS)
	case e.Type == core.SessionStarted:
		return a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND event_type='turn.started' AND hook_ts BETWEEN ? AND ? LIMIT 1`,
			e.SessionID, e.AgentID, e.HookTS-swapWindow.Nanoseconds(), e.HookTS)
	}
	return false, nil
}

// swapWindow is how far apart two events can be and still count as swapped, when nothing but
// their closeness says so.
const swapWindow = 3 * time.Second

func orEmptyObject(detail string) string {
	if detail == "" {
		return "{}"
	}
	return detail
}

// lateButDecisive reports whether an older-looking event must still change the state: the result
// of the tool shown as running, the permission that tool is waiting for, the end of a turn
// after which nothing was started, or the first turn of a session.
func (a *applier) lateButDecisive(detail string) (bool, error) {
	e := a.e
	switch e.Type {
	case core.PermissionRequest:
		return a.exists(`SELECT 1 FROM agents WHERE session_id=? AND agent_id=? AND state=? AND current_tool=? AND current_detail=? AND state_since<=?`,
			e.SessionID, e.AgentID, StateTool, e.ToolName, detail, e.HookTS+swapWindow.Nanoseconds())
	case core.ToolCompleted, core.ToolFailed:
		return a.exists(`SELECT 1 FROM agents WHERE session_id=? AND agent_id=? AND current_tool_use_id<>'' AND current_tool_use_id=?`,
			e.SessionID, e.AgentID, e.ToolUseID)
	case core.ToolStarted: // only the start of its own turn was stamped after it
		if e.PromptID == "" {
			return false, nil
		}
		newer, err := a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND hook_ts>? AND NOT (event_type IN ('turn.started','agent.started','session.started') AND prompt_id IN (?,'') AND hook_ts<=?) LIMIT 1`,
			e.SessionID, e.AgentID, e.HookTS, e.PromptID, e.HookTS+swapWindow.Nanoseconds())
		return !newer, err
	case core.TurnStarted: // only the session start was stamped after it
		newer, err := a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND hook_ts>? AND (event_type<>'session.started' OR hook_ts>?) LIMIT 1`,
			e.SessionID, e.AgentID, e.HookTS, e.HookTS+swapWindow.Nanoseconds())
		return !newer, err
	case core.TurnCompleted, core.TurnInterrupted, core.AgentStopped:
		newer, err := a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND hook_ts>? AND event_type NOT IN ('tool.completed','tool.failed') LIMIT 1`,
			e.SessionID, e.AgentID, e.HookTS)
		return !newer, err
	}
	return false, nil
}

func (a *applier) exists(q string, args ...any) (bool, error) {
	var one int
	err := a.tx.QueryRow(q, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// nameAskingTool completes a permission request that does not say which tool asks, or not even which
// agent: it looks for the tool that was started on the same target and has not finished. Without
// a match the request stays unnamed, and is never reported as approved.
func (a *applier) nameAskingTool() error {
	e := a.e
	target := strOf(e.Detail, "target")
	if e.Type != core.PermissionRequest || e.ToolName != "" || target == "" {
		return nil
	}
	rows, err := a.tx.Query(`SELECT agent_id,agent_type,tool_name,tool_category,detail,event_type FROM events
		WHERE session_id=? AND event_type IN ('tool.started','tool.completed','tool.failed') AND hook_ts BETWEEN ? AND ? ORDER BY hook_ts DESC,id DESC LIMIT 50`,
		e.SessionID, e.HookTS-askingWindow.Nanoseconds(), e.HookTS)
	if err != nil {
		return err
	}
	defer rows.Close()
	finished := map[string]int{}
	for rows.Next() {
		var agent, agentType, tool, cat, detail, typ string
		if err := rows.Scan(&agent, &agentType, &tool, &cat, &detail, &typ); err != nil {
			return err
		}
		var d map[string]any
		if json.Unmarshal([]byte(orEmptyObject(detail)), &d) != nil {
			continue
		}
		on := targetOf(d)
		if on == "" || !sameTarget(on, target) {
			continue
		}
		key := agent + "\x00" + tool + "\x00" + on
		if typ != string(core.ToolStarted) {
			finished[key]++
			continue
		}
		if finished[key] > 0 {
			finished[key]--
			continue
		}
		e.AgentID, e.AgentType, e.ToolName, e.ToolCategory, e.Detail = agent, agentType, tool, core.ToolCategory(cat), d
		return nil
	}
	return rows.Err()
}

// stopRejectedSubagent finishes the subagent that was waiting for a permission when the call that
// started it failed: the user said no, and Copilot does not report that the subagent ended. With
// several waiting there is no telling which one, so nothing changes.
func (a *applier) stopRejectedSubagent() error {
	e := a.e
	var n int
	var id string
	if err := a.tx.QueryRow(`SELECT count(*),coalesce(max(agent_id),'') FROM agents WHERE session_id=? AND parent_agent_id=? AND state=?`,
		e.SessionID, e.AgentID, StateWaitingPermission).Scan(&n, &id); err != nil || n != 1 {
		return err
	}
	if err := a.exec(`UPDATE requests SET resolved_at=?,resolution='closed_without_tool',resolution_confirmed=0
		WHERE resolved_at IS NULL AND session_id=? AND agent_id=? AND kind='permission'`, e.HookTS, e.SessionID, id); err != nil {
		return err
	}
	return a.setState(id, StateFinished, `current_tool='',current_tool_use_id='',current_detail='',ended_at=?`, e.HookTS)
}

// askingWindow is how long before asking for permission a tool may have started.
const askingWindow = time.Minute

// targetOf is what a tool acts on: its command, file or address.
func targetOf(d map[string]any) string {
	for _, k := range []string{"command", "file_path", "url"} {
		if v := strOf(d, k); v != "" {
			return v
		}
	}
	return ""
}

// sameTarget also matches a relative path with the absolute one the provider reports later.
func sameTarget(tool, asked string) bool {
	if tool == asked {
		return true
	}
	t, k := strings.ToLower(strings.ReplaceAll(tool, `\`, "/")), strings.ToLower(strings.ReplaceAll(asked, `\`, "/"))
	t = strings.TrimPrefix(t, "./")
	return t == k || strings.HasSuffix(k, "/"+t)
}

func (a *applier) openRequest(kind, detail string) error {
	e := a.e
	detail = orEmptyObject(detail)
	res, err := a.tx.Exec(`INSERT INTO requests(session_id,agent_id,kind,tool_name,tool_use_id,detail,created_at) VALUES(?,?,?,?,?,?,?)`,
		e.SessionID, e.AgentID, kind, e.ToolName, e.ToolUseID, detail, e.HookTS)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	// Late arrival: the outcome may already be known.
	var postTS int64
	err = a.tx.QueryRow(`SELECT hook_ts FROM events WHERE session_id=? AND agent_id=? AND tool_name=? AND event_type IN ('tool.completed','tool.failed') AND hook_ts>? ORDER BY hook_ts LIMIT 1`,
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
	return a.exec(`UPDATE agents SET parent_agent_id=?,parent_confirmed=0,parent_provenance='inferred',spawn_tool_use_id=?,description=CASE WHEN description='' THEN ? ELSE description END
		WHERE session_id=? AND agent_id=?`, parentID, toolUseID, desc, e.SessionID, e.AgentID)
}

// setParent records a parent the provider reported explicitly (e.g. Copilot's parentAgentId).
// A confirmed relationship is never downgraded.
func (a *applier) setParent(parent string, prov core.Provenance) error {
	e := a.e
	return a.exec(`UPDATE agents SET parent_agent_id=?,parent_provenance=?,parent_confirmed=CASE WHEN ?='confirmed' THEN 1 ELSE 0 END
		WHERE session_id=? AND agent_id=? AND parent_provenance<>'confirmed'`, parent, string(prov), string(prov), e.SessionID, e.AgentID)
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
	if err := a.exec(`UPDATE agents SET parent_agent_id='',parent_provenance='',spawn_tool_use_id='' WHERE session_id=? AND spawn_tool_use_id=? AND agent_id<>? AND parent_confirmed=0`,
		e.SessionID, e.ToolUseID, child); err != nil {
		return err
	}
	if err := a.exec(`UPDATE spawns SET child_agent_id=? WHERE session_id=? AND tool_use_id=?`, child, e.SessionID, e.ToolUseID); err != nil {
		return err
	}
	return a.exec(`UPDATE agents SET parent_agent_id=?,parent_confirmed=1,parent_provenance='confirmed',spawn_tool_use_id=?,description=CASE WHEN description='' THEN ? ELSE description END
		WHERE session_id=? AND agent_id=?`, e.AgentID, e.ToolUseID, desc, e.SessionID, child)
}

// finishSubagent ends a subagent whose Agent call returned its report. Claude Code sends no
// SubagentStop for some built-in ones (web-fetch), which would otherwise look active until the
// session closes and then be taken for lost. One that did something new since then was resumed.
func (a *applier) finishSubagent(child string) error {
	e := a.e
	resumed, err := a.exists(`SELECT 1 FROM events WHERE session_id=? AND agent_id=? AND hook_ts>? AND event_type NOT IN ('tool.completed','tool.failed') LIMIT 1`,
		e.SessionID, child, e.HookTS)
	if resumed || err != nil {
		return err
	}
	settled, err := a.exists(`SELECT 1 FROM agents WHERE session_id=? AND agent_id=? AND state IN (?,?)`, e.SessionID, child, StateFinished, StateEnded)
	if settled || err != nil {
		return err
	}
	if err := a.exec(`UPDATE requests SET resolved_at=?,resolution='closed_without_tool',resolution_confirmed=0
		WHERE resolved_at IS NULL AND session_id=? AND agent_id=?`, e.HookTS, e.SessionID, child); err != nil {
		return err
	}
	return a.setState(child, StateFinished, `current_tool='',current_tool_use_id='',current_detail='',ended_at=?`, e.HookTS)
}

// endedSince reports whether the agent finished at or after ts.
func (a *applier) endedSince(ts int64) (bool, error) {
	return a.exists(`SELECT 1 FROM agents WHERE session_id=? AND agent_id=? AND state=? AND ended_at>=?`, a.e.SessionID, a.e.AgentID, StateFinished, ts)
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

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
