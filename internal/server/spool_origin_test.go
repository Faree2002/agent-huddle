package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
)

// Gemini always delivers through the spool; its events are late only when Huddle was closed.
func TestSpoolFirstEventsAreNotLate(t *testing.T) {
	s, _ := lanServer(t, false)
	if err := os.MkdirAll(s.Cfg.SpoolDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	s.ingestFn = func(env core.Envelope, origin string) error {
		got[fmt.Sprintf("%s/%t", env.Provider, time.Since(time.Unix(0, env.HookTS)) > time.Minute)] = origin
		return nil
	}
	for i, c := range []struct {
		provider string
		age      time.Duration
	}{{"gemini-cli", 0}, {"gemini-cli", time.Hour}, {"claude-code", 0}} {
		b, _ := json.Marshal(core.Envelope{V: 2, Provider: c.provider, HookTS: time.Now().Add(-c.age).UnixNano(), Payload: json.RawMessage(`{}`)})
		if err := os.WriteFile(filepath.Join(s.Cfg.SpoolDir(), fmt.Sprintf("%020d.json", i)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.drainSpool()
	for k, want := range map[string]string{"gemini-cli/false": core.OriginLive, "gemini-cli/true": core.OriginDeferred, "claude-code/false": core.OriginDeferred} {
		if got[k] != want {
			t.Errorf("%s = %q, se esperaba %q", k, got[k], want)
		}
	}
}
