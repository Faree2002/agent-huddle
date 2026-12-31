package gemini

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

// fixtures are hook payloads captured from gemini-cli 0.45.2 (ids and paths replaced).
func fixtures(t *testing.T) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fixtures", "gemini_session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(b), []byte("\n"))
}

func TestConformance(t *testing.T) {
	foreign := map[string][]byte{
		"claude-code": []byte(`{"session_id":"s","hook_event_name":"SessionStart","source":"startup"}`),
		"copilot":     []byte(`{"session_id":"s","timestamp":"2026-12-30T01:44:17.980Z","hook_event_name":"PreToolUse","tool_name":"Bash"}`),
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
		NoSession: []byte(`{"hook_event_name":"AfterAgent","timestamp":"2026-12-30T01:44:17.980Z"}`),
		Foreign:   foreign,
		ContentProbe: func(secret string) []byte {
			b, _ := json.Marshal(map[string]any{
				"session_id": "s", "timestamp": "2026-12-30T01:44:17.980Z", "hook_event_name": "AfterTool", "tool_name": "mcp_db_query",
				"tool_input":    map[string]any{"file_path": ".env", "content": conformance.ContentMarker + " " + secret},
				"tool_response": map[string]any{"error": map[string]any{"type": "mcp_tool_error", "message": conformance.ContentMarker}, "llmContent": conformance.ContentMarker, "returnDisplay": map[string]any{"newContent": conformance.ContentMarker}},
				"details":       map[string]any{"originalContent": conformance.ContentMarker},
				"prompt":        "usa " + secret,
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
		if strings.Contains(slim, "CONTENIDO-PRIVADO") {
			t.Errorf("se guardó contenido: %s", slim)
		}
		if e.TimestampSource != "provider" || e.HookTS < 1e18 {
			t.Errorf("%s: hora %d (%s)", e.ProviderEvent, e.HookTS, e.TimestampSource)
		}
	}
	// A file that does not exist and "exit 3" are the two failures; two tools asked for permission.
	for typ, want := range map[core.EventType]int{core.ToolStarted: 4, core.ToolCompleted: 2, core.ToolFailed: 2, core.PermissionRequest: 2, core.TurnStarted: 1, core.TurnCompleted: 1} {
		if count[typ] != want {
			t.Errorf("%s = %d, se esperaban %d", typ, count[typ], want)
		}
	}
}

func TestShellFailureIsReadOnlyFromGeminisOwnLine(t *testing.T) {
	for out, failed := range map[string]bool{
		"Output: (empty)\nExit Code: 3\nProcess Group PGID: 932":             true,
		"Output: hola\nProcess Group PGID: 1":                                false,
		"Output: Exit Code: 3\nmás texto del comando\nProcess Group PGID: 1": false,
	} {
		b, _ := json.Marshal(map[string]any{"session_id": "s", "timestamp": "2026-12-30T01:44:17.980Z", "hook_event_name": "AfterTool",
			"tool_name": "run_shell_command", "tool_input": map[string]any{"command": "x"}, "tool_response": map[string]any{"llmContent": out}})
		if e, _ := run(t, b); (e.Type == core.ToolFailed) != failed {
			t.Errorf("%q → %s", out, e.Type)
		}
	}
}
