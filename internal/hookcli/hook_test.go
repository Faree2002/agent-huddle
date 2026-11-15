package hookcli

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSlimDropsContent(t *testing.T) {
	big := strings.Repeat("x", 10000)
	in := `{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/a"},
	  "tool_response":{"file":{"content":"` + big + `"},"type":"text","agentId":"abc"},"last_assistant_message":"` + big + `"}`
	out := Slim([]byte(in))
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
	out := Slim([]byte("not json at all"))
	if !strings.Contains(string(out), "_invalid") || strings.Contains(string(out), "not json") {
		t.Errorf("got %s", out)
	}
}
