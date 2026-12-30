package server

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/limits"
)

func TestLimits(t *testing.T) {
	s, h := lanServer(t, false)
	get := func() string {
		return strings.TrimSpace(do(h, "GET", "/api/limits", "127.0.0.1:5000", "127.0.0.1:7357", "", nil).Body.String())
	}
	if got := get(); got != "{}" {
		t.Fatalf("sin datos = %s", got)
	}
	apply := func(event string, typ core.EventType, ts int64, detail map[string]any) {
		t.Helper()
		e := &core.Event{SchemaVersion: core.SchemaVersion, Provider: "claude-code", ProviderSessionID: "s", SessionID: "s", AgentID: core.MainAgent,
			ProviderEvent: event, Type: typ, HookTS: ts, Detail: detail, Origin: "live", ContentHash: fmt.Sprint(event, ts), EventID: fmt.Sprint(event, ts)}
		if _, _, err := s.Store.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UnixNano()
	apply("StopFailure", core.TurnFailed, now, map[string]any{"error": "overloaded"})
	if got := get(); got != "{}" {
		t.Errorf("otro error contó como límite: %s", got)
	}
	apply("StopFailure", core.TurnFailed, now+10, map[string]any{"error": "rate_limit"})
	if got := get(); !strings.Contains(got, `"hit_at"`) || strings.Contains(got, "hit_over") {
		t.Errorf("límite = %s", got)
	}
	apply("Stop", core.TurnCompleted, now+20, nil)
	if got := get(); !strings.Contains(got, `"hit_over":true`) {
		t.Errorf("después siguió trabajando = %s", got)
	}
	if err := limits.Save(s.Cfg.DataDir, "codex", limits.Reading{Windows: []limits.Window{{Minutes: 300, UsedPercent: 12}}}); err != nil {
		t.Fatal(err)
	}
	if got := get(); !strings.Contains(got, `"used_percent":12`) {
		t.Errorf("lectura = %s", got)
	}
}

// A phone, or a page of another site, must never make this PC query OpenAI.
func TestCodexLimitsOnlyFromThisPC(t *testing.T) {
	_, h := lanServer(t, true)
	old := limits.CodexCommand
	limits.CodexCommand = func(context.Context) (*exec.Cmd, error) {
		t.Error("ejecutó codex")
		return nil, errors.New("no")
	}
	t.Cleanup(func() { limits.CodexCommand = old })
	for _, remote := range []string{phone, "127.0.0.1:5000"} { // the second one is not JSON
		if w := do(h, "POST", "/api/limits/codex", remote, "127.0.0.1:7357", "x=1", nil); w.Code == 200 || w.Code == 502 {
			t.Errorf("%s: %d", remote, w.Code)
		}
	}
}
