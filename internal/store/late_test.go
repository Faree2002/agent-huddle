package store

import (
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
)

func applyLate(t *testing.T, s *Store, event string, sec int64, pid int) {
	t.Helper()
	e := legacyEvent(t, []byte(`{"session_id":"s","hook_event_name":"`+event+`","cwd":"/w"}`), sec*int64(time.Second), pid)
	e.Origin = core.OriginDeferred
	mustApply(t, s, e)
}

func sessionState(t *testing.T, s *Store) (state string, pid int) {
	t.Helper()
	var session string
	var ended bool
	if err := s.db.QueryRow(`SELECT a.state,s.state,s.ended_at IS NOT NULL,s.claude_pid FROM sessions s JOIN agents a ON a.session_id=s.session_id AND a.agent_id='main'`).Scan(&state, &session, &ended, &pid); err != nil {
		t.Fatal(err)
	}
	if over := state == StateLost || state == StateEnded; session != state || ended != over {
		t.Errorf("main agent %q, session %q, ended_at set: %t", state, session, ended)
	}
	return state, pid
}

// Events left in the spool long ago can arrive after newer ones: they complete the history but say
// nothing about whether the session is alive now, nor about its current process.
func TestOldEventsDoNotReviveASession(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(t *testing.T, s *Store)
		want  string
	}{
		{"lost", func(t *testing.T, s *Store) {
			if err := s.MarkLost("s", time.Unix(500, 0)); err != nil {
				t.Fatal(err)
			}
		}, StateLost},
		{"ended", func(t *testing.T, s *Store) { applyLate(t, s, "SessionEnd", 500, 20) }, StateEnded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			applyLate(t, s, "SessionStart", 300, 20)
			tc.close(t, s)
			for i, ev := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
				applyLate(t, s, ev, int64(100+i), 10)
			}
			if state, pid := sessionState(t, s); state != tc.want || pid != 20 {
				t.Errorf("after old events: state %q pid %d, want %q 20", state, pid, tc.want)
			}
			applyLate(t, s, "SessionStart", 600, 30)
			if state, pid := sessionState(t, s); state != StateIdle || pid != 30 {
				t.Errorf("after a newer start: state %q pid %d, want %q 30", state, pid, StateIdle)
			}
		})
	}
}

// MarkLost stamps the time Agent Huddle noticed, not when the process died. A session resumed in
// between, whose events were still in the spool, is alive.
func TestLateResumeRevivesALostSession(t *testing.T) {
	s := testStore(t)
	applyLate(t, s, "SessionStart", 300, 20)
	if err := s.MarkLost("s", time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
	applyLate(t, s, "SessionStart", 400, 30)
	if state, pid := sessionState(t, s); state != StateIdle || pid != 30 {
		t.Errorf("state %q pid %d, want %q 30", state, pid, StateIdle)
	}
}
