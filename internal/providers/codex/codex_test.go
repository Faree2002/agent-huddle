package codex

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

// fixtures are hook payloads captured from codex-cli 0.154.0 (ids, paths and directories replaced).
func fixtures(t *testing.T) [][]byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fixtures", "codex_session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out [][]byte
	for _, l := range bytes.Split(b, []byte("\n")) {
		if l = bytes.TrimSpace(l); len(l) > 0 {
			out = append(out, l)
		}
	}
	return out
}

func TestConformance(t *testing.T) {
	foreign := map[string][]byte{}
	for k, v := range conformance.ForeignSamples {
		if k != ID {
			foreign[k] = v
		}
	}
	conformance.Run(t, conformance.Suite{
		Adapter:   New(),
		Valid:     fixtures(t),
		Unknown:   []byte(`{"session_id":"s","turn_id":"t","hook_event_name":"SomeFutureEvent","cwd":"/w"}`),
		NoSession: []byte(`{"hook_event_name":"Stop","turn_id":"t"}`),
		Foreign:   foreign,
		ContentProbe: func(secret string) []byte {
			b, _ := json.Marshal(map[string]any{
				"session_id": "s", "turn_id": "t", "hook_event_name": "PostToolUse", "tool_name": "apply_patch", "tool_use_id": "c",
				"tool_input":    map[string]any{"command": "*** Begin Patch\n*** Add File: .env\n+" + conformance.ContentMarker + " " + secret + "\n*** End Patch"},
				"tool_response": "Success " + conformance.ContentMarker,
				"prompt":        "usa " + secret,
			})
			return b
		},
	})
}

func run(t *testing.T, payload string) (core.Event, string) {
	t.Helper()
	slim, err := New().Slim([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(slim, &m); err != nil {
		t.Fatal(err)
	}
	evs, err := New().Normalize(m, core.Envelope{V: 2, Provider: ID, HookTS: 1})
	if err != nil {
		t.Fatal(err)
	}
	return evs[0], string(slim)
}

func TestPatchKeepsOnlyFileNames(t *testing.T) {
	for _, tool := range []string{"apply_patch", "Bash"} {
		e, slim := run(t, `{"session_id":"s","turn_id":"t","hook_event_name":"PreToolUse","tool_name":"`+tool+`","tool_use_id":"c",
			"tool_input":{"command":"*** Begin Patch\n*** Add File: a.txt\n+PRIVADO\n*** Update File: b/c.go\n@@\n-PRIVADO\n*** Delete File: d\n*** End Patch"}}`)
		if strings.Contains(slim, "PRIVADO") {
			t.Errorf("%s: el contenido del parche se guardó: %s", tool, slim)
		}
		if e.Detail["file_path"] != "a.txt" || e.Detail["file_count"] != 3.0 {
			t.Errorf("%s: detail = %v", tool, e.Detail)
		}
	}
}

func TestUnknownToolKeepsOnlyArgumentNames(t *testing.T) {
	e, slim := run(t, `{"session_id":"s","turn_id":"t","hook_event_name":"PreToolUse","tool_name":"mcp__db__query","tool_input":{"sql":"PRIVADO"},"campo_nuevo":"PRIVADO"}`)
	if strings.Contains(slim, "PRIVADO") {
		t.Fatalf("se guardó un valor desconocido: %s", slim)
	}
	if e.ToolCategory != core.ToolMCP || e.Detail["input_keys"].([]any)[0] != "sql" {
		t.Errorf("evento = %+v", e)
	}
}

// Codex sends PostToolUse for commands that failed, so the adapter must not report success.
func TestCompletedToolDoesNotClaimSuccess(t *testing.T) {
	e, _ := run(t, `{"session_id":"s","turn_id":"t","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"exit 3"},"tool_response":""}`)
	if _, said := e.Detail["success"]; said || e.Status != core.StatusUnknown {
		t.Errorf("status = %q, detail = %v", e.Status, e.Detail)
	}
}

func TestSpawnNamesTheSubagent(t *testing.T) {
	for _, tool := range []string{"spawn_agent", "multi_agent_v1spawn_agent"} {
		e, slim := run(t, `{"session_id":"s","turn_id":"t","hook_event_name":"PostToolUse","tool_name":"`+tool+`","tool_use_id":"c","tool_input":{"message":"x"},"tool_response":"{\"agent_id\":\"hijo\",\"nickname\":\"Ampere\"}"}`)
		if e.SpawnedAgentID != "hijo" || e.ToolCategory != core.ToolAgentSpawn || strings.Contains(slim, "Ampere") {
			t.Errorf("%s: evento = %+v", tool, e)
		}
	}
}

func TestClaudePayloadIsRejected(t *testing.T) {
	for _, p := range []string{
		`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Bash"}`,
		`{"session_id":"s","hook_event_name":"SessionStart","prompt_id":"p"}`,
	} {
		_, slim := run(t, p)
		var m map[string]any
		_ = json.Unmarshal([]byte(slim), &m)
		if s, _ := New().CheckShape(m); s != core.ShapeMismatch {
			t.Errorf("aceptado como Codex: %s", p)
		}
	}
}
