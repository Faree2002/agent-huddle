package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers"
)

// buildV1 creates a database exactly as Agent Huddle ≤ 0.3 left it (schema v1, Claude only).
func buildV1(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ts := time.Now().UnixNano()
	stmts := []string{schemaV1, `PRAGMA user_version = 1`,
		`INSERT INTO projects VALUES('p1','/w','w','dir','',1,1)`,
		`INSERT INTO sessions(session_id,project_id,state,started_at,last_event_at) VALUES('sess-1','p1','idle',1,1)`,
		`INSERT INTO agents(session_id,agent_id,agent_type,parent_agent_id,parent_confirmed,state,state_since,started_at,last_event_at)
		 VALUES('sess-1','main','','',0,'idle',1,1,1),('sess-1','A1','Explore','main',1,'finished',1,1,1),('sess-1','A2','Plan','main',0,'working',1,1,1)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	for i, name := range []string{"SessionStart", "PreToolUse", "SubagentStop", "SomethingNew"} {
		if _, err := db.Exec(`INSERT INTO events(session_id,agent_id,event,hook_ts,received_at,origin) VALUES('sess-1','main',?,?,?,'live')`, name, ts+int64(i), ts); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestMigrationV1ToV2KeepsData(t *testing.T) {
	p := buildV1(t)
	s, err := Open(p, nil, WithLegacyEventTypes(providers.LegacyEventTypes()))
	if err != nil {
		t.Fatal(err)
	}
	ss, agents, _, err := s.SessionView("sess-1")
	if err != nil || ss == nil {
		t.Fatalf("session lost: %v", err)
	}
	if ss.Provider != core.LegacyProvider || ss.ProviderSessionID != "sess-1" || ss.Identity != "legacy" {
		t.Errorf("session: %+v", ss)
	}
	prov := map[string]string{}
	for _, a := range agents {
		prov[a.AgentID] = a.ParentProvenance
	}
	if prov["A1"] != "confirmed" || prov["A2"] != "inferred" || prov["main"] != "" {
		t.Errorf("parent provenance backfill: %v", prov)
	}
	evs, _ := s.Events(EventFilter{SessionID: "sess-1"})
	types := map[string]string{}
	for _, e := range evs {
		types[e.Event] = e.EventType
		if e.Provider != core.LegacyProvider || e.Schema != 1 {
			t.Errorf("event %s: provider=%s schema=%d", e.Event, e.Provider, e.Schema)
		}
	}
	want := map[string]string{"SessionStart": "session.started", "PreToolUse": "tool.started", "SubagentStop": "agent.stopped", "SomethingNew": "unknown"}
	for k, v := range want {
		if types[k] != v {
			t.Errorf("%s → %q, want %q", k, types[k], v)
		}
	}
	s.Close()
	// Re-opening is a no-op.
	s, err = Open(p, nil, WithLegacyEventTypes(providers.LegacyEventTypes()))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestRefusesNewerDatabase(t *testing.T) {
	p := filepath.Join(t.TempDir(), "future.db")
	db, _ := sql.Open("sqlite", p)
	_, _ = db.Exec(`PRAGMA user_version = 99`)
	db.Close()
	if _, err := Open(p, nil); err == nil {
		t.Fatal("a database from a newer Agent Huddle must not be opened")
	}
}

func canonical(provider, session, agent, pe string, typ core.EventType, toolUseID string, ts int64, payload string) *core.Event {
	e := &core.Event{Provider: provider, ProviderEvent: pe, ProviderSessionID: session, AgentID: agent,
		Type: typ, ToolName: "shell", ToolUseID: toolUseID, Identity: core.IdentityDeclared, HookTS: ts, Origin: core.OriginLive, ReceivedAt: ts}
	e.Finalize([]byte(payload))
	return e
}

func TestDeduplication(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	e := canonical("claude-code", "d1", "main", "PreToolUse", core.ToolStarted, "tu1", b, `{"a":1}`)
	if _, dup, err := s.Apply(e); err != nil || dup {
		t.Fatalf("first: dup=%v err=%v", dup, err)
	}
	// Exact replay (POST that succeeded + the same envelope re-read from the spool).
	if _, dup, _ := s.Apply(e); !dup {
		t.Error("exact replay stored twice")
	}
	// Same occurrence from a second hook registration (other process → other hook_ts).
	twin := canonical("claude-code", "d1", "main", "PreToolUse", core.ToolStarted, "tu1", b+3_000_000, `{"a":1}`)
	if _, dup, _ := s.Apply(twin); !dup {
		t.Error("double-registered hook stored twice")
	}
	if a := agentState(t, s, "d1", "main"); a.ToolCount != 1 {
		t.Errorf("tool_count=%d", a.ToolCount)
	}
	// A later, genuinely new call with another tool_use_id is kept.
	if _, dup, _ := s.Apply(canonical("claude-code", "d1", "main", "PreToolUse", core.ToolStarted, "tu2", b+10, `{"a":1}`)); dup {
		t.Error("distinct event deduplicated")
	}
}

func TestProvidersDoNotCollide(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	mustApply(t, s, canonical("claude-code", "same-id", "main", "SessionStart", core.SessionStarted, "", b, `{"x":1}`))
	mustApply(t, s, canonical("other-tool", "same-id", "main", "start", core.SessionStarted, "", b+1, `{"x":2}`))
	snap, _ := s.Snapshot(time.Hour)
	if len(snap.Sessions) != 2 {
		t.Fatalf("sessions=%d, want 2 (one per provider)", len(snap.Sessions))
	}
	got := map[string]string{}
	for _, ss := range snap.Sessions {
		got[ss.Provider] = ss.SessionID
	}
	if got["claude-code"] != "same-id" || got["other-tool"] != "other-tool:same-id" {
		t.Errorf("keys: %v", got)
	}
}

func TestReportedParentIsNeverDowngraded(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	start := canonical("other-tool", "r1", "A1", "subagentStart", core.AgentStarted, "", b, `{"p":1}`)
	start.ParentAgentID, start.ParentProvenance = "main", core.ProvReported
	start.Finalize([]byte(`{"p":1}`))
	mustApply(t, s, start)
	a := agentState(t, s, "other-tool:r1", "A1")
	if a.ParentAgentID != "main" || a.ParentProvenance != "reported" || a.ParentConfirmed {
		t.Errorf("reported parent: %+v", a)
	}
}

func TestRejectsAreRecordedWithoutPayload(t *testing.T) {
	s := testStore(t)
	now := time.Now().UnixNano()
	if err := s.RecordReject("claude-code", "provider_mismatch", "campo turn_id", "PreToolUse", 321, "live", now); err != nil {
		t.Fatal(err)
	}
	st, err := s.RejectStats(now - 1)
	if err != nil || len(st) != 1 || st[0].Count != 1 || st[0].Reason != "provider_mismatch" {
		t.Fatalf("stats: %+v %v", st, err)
	}
}
