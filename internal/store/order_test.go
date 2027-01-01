package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
)

type step struct {
	typ  core.EventType
	ms   int64
	tool string // tool_use_id; "ask" steps carry none, like Codex
}

// play applies the steps in order and returns the state of the main agent and the number of
// permissions still open.
func play(t *testing.T, steps []step) (string, int) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "h.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().UnixNano()
	for _, st := range steps {
		e := canonical("codex", "s", core.MainAgent, string(st.typ), st.typ, st.tool, base+st.ms*int64(time.Millisecond), string(st.typ)+st.tool)
		e.PromptID = "turn-1"
		switch st.typ {
		case core.ToolStarted, core.ToolCompleted, core.PermissionRequest:
			e.ToolName, e.ToolCategory = "Bash", core.ToolShell
			e.Detail = map[string]any{"command": "go test"}
		}
		if _, _, err := s.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var open int
	if err := s.db.QueryRow(`SELECT state FROM agents WHERE agent_id='main'`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	_ = s.db.QueryRow(`SELECT count(*) FROM requests WHERE resolved_at IS NULL`).Scan(&open)
	return state, open
}

// Two hooks a few milliseconds apart can be stamped or delivered in the wrong order. Whatever the
// swap, the agent must end in the same state.
func TestSwappedEventsEndInTheSameState(t *testing.T) {
	turn, start, done, stop := core.TurnStarted, core.ToolStarted, core.ToolCompleted, core.TurnCompleted
	cases := []struct {
		name  string
		steps []step // the last two are the ones that swap
		state string
		open  int
	}{
		{"start and result of a tool", []step{{turn, 0, ""}, {start, 1000, "a"}, {done, 1010, "a"}}, StateWorking, 0},
		{"result of a tool and end of turn", []step{{turn, 0, ""}, {start, 500, "a"}, {done, 1000, "a"}, {stop, 1010, ""}}, StateIdle, 0},
		{"result of a tool and interruption", []step{{turn, 0, ""}, {start, 500, "a"}, {done, 1000, "a"}, {core.TurnInterrupted, 1010, ""}}, StateIdle, 0},
		{"start of a tool and its permission", []step{{turn, 0, ""}, {start, 1000, "a"}, {core.PermissionRequest, 1010, ""}}, StateWaitingPermission, 1},
		{"turn and its first tool", []step{{turn, 1000, ""}, {start, 1010, "a"}}, StateTool, 0},
		{"turn and the permission of its first tool", []step{{start, 990, "a"}, {turn, 1000, ""}, {core.PermissionRequest, 1010, ""}}, StateWaitingPermission, 1},
		{"session start and first turn", []step{{core.SessionStarted, 1000, ""}, {turn, 1010, ""}}, StateWorking, 0},
	}
	for _, c := range cases {
		n := len(c.steps)
		reorder := func(stamps, delivery bool) []step {
			s := append([]step(nil), c.steps...)
			if stamps {
				s[n-2].ms, s[n-1].ms = s[n-1].ms, s[n-2].ms
			}
			if delivery {
				s[n-2], s[n-1] = s[n-1], s[n-2]
			}
			return s
		}
		for _, v := range []struct{ stamps, delivery bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
			state, open := play(t, reorder(v.stamps, v.delivery))
			if state != c.state || open != c.open {
				t.Errorf("%s (stamps swapped %v, delivery swapped %v): state %q with %d open, want %q with %d",
					c.name, v.stamps, v.delivery, state, open, c.state, c.open)
			}
		}
	}
}

// An interrupted turn leaves nothing running and nothing waiting; the next turn works as usual.
func TestInterruptedTurn(t *testing.T) {
	steps := []step{{core.TurnStarted, 0, ""}, {core.ToolStarted, 1000, "a"}, {core.PermissionRequest, 1100, ""}, {core.TurnInterrupted, 5000, ""}}
	if state, open := play(t, steps); state != StateIdle || open != 0 {
		t.Errorf("tras interrumpir: %q con %d permisos abiertos", state, open)
	}
	if state, _ := play(t, append(steps, step{core.TurnStarted, 9000, ""}, step{core.ToolStarted, 9500, "b"})); state != StateTool {
		t.Errorf("turno siguiente: %q", state)
	}
}

// A refused permission is not reported by Codex: the next event closes it, and a tool that starts
// later is not mistaken for the refused one.
func TestRefusedPermissionIsClosedByTheNextTool(t *testing.T) {
	state, open := play(t, []step{{core.TurnStarted, 0, ""}, {core.ToolStarted, 1000, "a"}, {core.PermissionRequest, 1100, ""}, {core.ToolStarted, 9000, "b"}})
	if state != StateTool || open != 0 {
		t.Errorf("%q con %d permisos abiertos", state, open)
	}
}

// The answer of the tool that starts a subagent can be applied before the call itself: the child
// still gets its description, and the call is not left free for the next subagent.
func TestSpawnAnswerAppliedBeforeTheCall(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "h.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().UnixNano()
	apply := func(typ core.EventType, agent string, ms int64, edit func(*core.Event)) {
		t.Helper()
		e := canonical("codex", "s", agent, string(typ), typ, "", base+ms*int64(time.Millisecond), string(typ)+agent)
		if edit != nil {
			edit(e)
		}
		if _, _, err := s.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	spawn := func(e *core.Event) {
		e.ToolName, e.ToolCategory, e.ToolUseID = "spawn_agent", core.ToolAgentSpawn, "call"
		e.Detail = map[string]any{"description": "first task"}
	}
	apply(core.TurnStarted, core.MainAgent, 0, nil)
	apply(core.ToolCompleted, core.MainAgent, 100, func(e *core.Event) { spawn(e); e.SpawnedAgentID = "child-1" })
	apply(core.ToolStarted, core.MainAgent, 50, spawn)
	apply(core.AgentStarted, "child-1", 120, nil)
	apply(core.AgentStarted, "child-2", 200, nil)
	for id, want := range map[string]string{"child-1": "first task", "child-2": ""} {
		var got string
		if err := s.db.QueryRow(`SELECT description FROM agents WHERE agent_id=?`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: descripción %q, want %q", id, got, want)
		}
	}
}

// The session is named after the user's first request, never after a subagent's task, and also
// when the session start is stamped or delivered after it.
func TestSessionTitleSurvivesSwaps(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "h.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base := time.Now().UnixNano()
	apply := func(typ core.EventType, agent string, ms int64, prompt string) {
		t.Helper()
		e := canonical("codex", "s", agent, string(typ), typ, "", base+ms*int64(time.Millisecond), prompt+agent)
		if prompt != "" {
			e.Detail = map[string]any{"prompt": prompt}
		}
		if _, _, err := s.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	apply(core.SessionStarted, core.MainAgent, 20, "")
	apply(core.TurnStarted, "child", 10, "subtask")
	apply(core.TurnStarted, core.MainAgent, 10, "request")
	var title string
	if err := s.db.QueryRow(`SELECT title FROM sessions`).Scan(&title); err != nil || title != "request" {
		t.Errorf("título %q, %v", title, err)
	}
	// Old versions could keep the tags of a relayed message as the title: the next request replaces it.
	if _, err := s.db.Exec(`UPDATE sessions SET title='<relay from="coordinator" session="x'`); err != nil {
		t.Fatal(err)
	}
	apply(core.TurnStarted, core.MainAgent, 30, "next")
	apply(core.TurnStarted, core.MainAgent, 40, "another")
	if err := s.db.QueryRow(`SELECT title FROM sessions`).Scan(&title); err != nil || title != "next" {
		t.Errorf("título %q, %v", title, err)
	}
}

// Order checks run for every event, so they must stay cheap in a very long session.
func BenchmarkToolResultInLongSession(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "h.db"), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	base := time.Now().Add(-time.Hour).UnixNano()
	mk := func(typ core.EventType, i int64) *core.Event {
		e := canonical("codex", "s", core.MainAgent, string(typ), typ, fmt.Sprint("t", i), base+i*1e6+int64(len(typ)), fmt.Sprint(typ, i))
		e.ToolName, e.ToolCategory = "Bash", core.ToolShell
		return e
	}
	if _, _, err := s.Apply(mk(core.ToolStarted, 0)); err != nil {
		b.Fatal(err)
	}
	if _, err := s.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<30000)
		INSERT INTO events(session_id,agent_id,event,event_type,tool_use_id,hook_ts,received_at,event_id,origin)
		SELECT (SELECT session_id FROM sessions),'main','x',CASE WHEN i%50=0 THEN 'turn.completed' WHEN i%2=0 THEN 'tool.started' ELSE 'tool.completed' END,'old'||(i/2),?+i,?+i,'e'||i,'live' FROM n`, base, base); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := int64(1); i <= int64(b.N); i++ {
		for _, typ := range []core.EventType{core.ToolStarted, core.ToolCompleted} {
			if _, _, err := s.Apply(mk(typ, i)); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// Claude Code compacts a long conversation in the middle of a turn and reports it as a session
// start: the agent goes on working.
func TestCompactionDoesNotEndTheTurn(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	mustApply(t, s, ev(t, b, `{"session_id":"s","hook_event_name":"UserPromptSubmit","cwd":"/w","prompt":"hola"}`))
	mustApply(t, s, ev(t, b+int64(time.Minute), `{"session_id":"s","hook_event_name":"SessionStart","source":"compact"}`))
	if a := agentState(t, s, "s", "main"); a.State != StateWorking {
		t.Errorf("estado %q tras compactar", a.State)
	}
}

// Failures of a turn that ended, or of the one before, are not a loop.
func TestLoopEndsWithTheTurn(t *testing.T) {
	for _, next := range []string{`"Stop"`, `"UserPromptSubmit","prompt":"otra"`} {
		s := testStore(t)
		b := time.Now().UnixNano()
		mustApply(t, s, ev(t, b, `{"session_id":"s","hook_event_name":"UserPromptSubmit","cwd":"/w","prompt":"hola"}`))
		for i := int64(1); i <= 3; i++ {
			mustApply(t, s, ev(t, b+i, `{"session_id":"s","hook_event_name":"PostToolUseFailure","tool_name":"Bash","error":"x"}`))
		}
		mustApply(t, s, ev(t, b+int64(time.Minute), `{"session_id":"s","hook_event_name":`+next+`}`))
		if a := agentState(t, s, "s", "main"); a.ConsecutiveFailures != 0 || a.ErrorCount != 3 {
			t.Errorf("tras %s: %d seguidas, %d errores", next, a.ConsecutiveFailures, a.ErrorCount)
		}
	}
}
