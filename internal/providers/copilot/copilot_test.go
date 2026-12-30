package copilot

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers/conformance"
)

// fixtures are hook payloads captured from copilot 1.0.69 (ids and paths replaced).
func fixtures(t *testing.T) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fixtures", "copilot_session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(b), []byte("\n"))
}

func TestConformance(t *testing.T) {
	foreign := map[string][]byte{
		"claude-code": []byte(`{"session_id":"s","hook_event_name":"SessionStart","source":"startup"}`),
	}
	for k, v := range conformance.ForeignSamples {
		if k != ID {
			foreign[k] = v
		}
	}
	conformance.Run(t, conformance.Suite{
		Adapter:   New(),
		Valid:     fixtures(t),
		Unknown:   []byte(`{"session_id":"s","hook_event_name":"SomeFutureEvent","timestamp":"2026-12-30T01:44:17.980Z","cwd":"/w"}`),
		NoSession: []byte(`{"hook_event_name":"Stop","timestamp":"2026-12-30T01:44:17.980Z"}`),
		Foreign:   foreign,
		ContentProbe: func(secret string) []byte {
			b, _ := json.Marshal(map[string]any{
				"session_id": "s", "timestamp": "2026-12-30T01:44:17.980Z", "hook_event_name": "PostToolUse", "tool_name": "mcp__db__query", "error": conformance.ContentMarker,
				"tool_input":  map[string]any{"path": ".env", "file_text": conformance.ContentMarker + " " + secret},
				"tool_result": map[string]any{"text_result_for_llm": conformance.ContentMarker},
				"prompt":      "usa " + secret,
			})
			return b
		},
	})
}

func run(t *testing.T, payload []byte) (core.Event, string) {
	t.Helper()
	b, err := New().Slim(payload)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	evs, err := New().Normalize(m, core.Envelope{V: 2, Provider: ID, HookTS: 1})
	if err != nil {
		t.Fatal(err)
	}
	return evs[0], string(b)
}

func TestCapturedSession(t *testing.T) {
	count := map[core.EventType]int{}
	for _, raw := range fixtures(t) {
		e, slim := run(t, raw)
		count[e.Type]++
		if strings.Contains(slim, "CONTENIDO-PRIVADO") || strings.Contains(slim, "Quota exceeded") || strings.Contains(slim, "MAPI") {
			t.Errorf("se guardó contenido: %s", slim)
		}
		if e.TimestampSource != "provider" || e.HookTS < 1e18 {
			t.Errorf("%s: hora %d (%s)", e.ProviderEvent, e.HookTS, e.TimestampSource)
		}
		if e.ProviderEvent == "ErrorOccurred" && e.Detail["error"] != "rate_limit" {
			t.Errorf("error = %v", e.Detail)
		}
		if sub := e.AgentID != core.MainAgent; sub != (e.ProviderSessionID == "call_4") || sub != e.SessionFromProcess {
			t.Errorf("%s: agente %q de la sesión %q", e.ProviderEvent, e.AgentID, e.ProviderSessionID)
		}
	}
	for typ, want := range map[core.EventType]int{core.ToolStarted: 6, core.ToolCompleted: 3, core.ToolFailed: 3, core.PermissionRequest: 2,
		core.TurnStarted: 1, core.TurnCompleted: 1, core.AgentStarted: 1, core.AgentStopped: 1, core.TurnFailed: 0, core.Notification: 1} {
		if count[typ] != want {
			t.Errorf("%s = %d, se esperaban %d", typ, count[typ], want)
		}
	}
}
