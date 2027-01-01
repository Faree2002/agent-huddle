package server

import (
	"os"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// After a restart of the PC, the process number of an old session may belong to another program:
// the session is over all the same.
func TestSessionWhoseProcessNumberWasReused(t *testing.T) {
	e := start(t, func(s *Server) { s.LostGrace = 0 })
	old := time.Now().Add(-24 * time.Hour)
	for id, at := range map[string]time.Time{"old": old, "recent": time.Now().Add(-10 * time.Second)} {
		env := core.Envelope{V: 1, HookTS: at.UnixNano(), PPID: os.Getpid(),
			Payload: []byte(`{"session_id":"` + id + `","hook_event_name":"UserPromptSubmit","cwd":"/w","prompt":"hola"}`)}
		if err := e.srv.ingest(env, core.OriginLive); err != nil {
			t.Fatal(err)
		}
	}
	e.srv.checkLiveness()
	for id, lost := range map[string]bool{"old": true, "recent": false} {
		ss, _, _, err := e.srv.Store.SessionView(id)
		if err != nil || ss == nil {
			t.Fatalf("%s: %v", id, err)
		}
		if (ss.State == store.StateLost) != lost {
			t.Errorf("%s: quedó %q", id, ss.State)
		}
	}
}
