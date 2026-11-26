package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSlimDropsContent(t *testing.T) {
	big := strings.Repeat("x", 10000)
	in := `{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/a"},
	  "tool_response":{"file":{"content":"` + big + `"},"type":"text","agentId":"abc"},"last_assistant_message":"` + big + `"}`
	out := slim(t, []byte(in))
	if len(out) > 3000 {
		t.Errorf("slim output too large: %d", len(out))
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatal(err)
	}
	tr := m["tool_response"].(map[string]any)
	if tr["agentId"] != "abc" || tr["file"] != nil {
		t.Errorf("tool_response=%v", tr)
	}
	if strings.Contains(string(out), big[:500]) && len(m["last_assistant_message"].(string)) > 2100 {
		t.Error("message not truncated")
	}
}

func TestSlimInvalid(t *testing.T) {
	out := slim(t, []byte("not json at all"))
	if !strings.Contains(string(out), "_invalid") || strings.Contains(string(out), "not json") {
		t.Errorf("got %s", out)
	}
}

func TestSlimNeverForwardsContentOrSecrets(t *testing.T) {
	fakeKey := "sk-" + "ant-" + strings.Repeat("Z", 24)
	in := `{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Edit",
	  "tool_input":{"file_path":"/a/.env","old_string":"API_KEY=` + fakeKey + `","new_string":"SECRET BODY",
	    "edits":[{"old_string":"x1","new_string":"PRIVATE"}]},
	  "tool_response":{"stdout":"short but private","agentId":"A1"},
	  "prompt":"use ` + fakeKey + `"}`
	out := string(slim(t, []byte(in)))
	for _, leak := range []string{fakeKey, "SECRET BODY", "PRIVATE", "short but private"} {
		if strings.Contains(out, leak) {
			t.Errorf("slim output leaks %q: %s", leak, out)
		}
	}
	if !strings.Contains(out, `"old_string_len"`) || !strings.Contains(out, `"agentId":"A1"`) || !strings.Contains(out, "/a/.env") {
		t.Errorf("metadata lost: %s", out)
	}
}

func slim(t *testing.T, raw []byte) []byte {
	t.Helper()
	out, err := New().Slim(raw)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
