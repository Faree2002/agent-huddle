package claudecode

import (
	"strings"
	"testing"
)

func BenchmarkSlimTypical(b *testing.B) {
	raw := []byte(`{"session_id":"s","prompt_id":"p","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t","tool_input":{"command":"go test ./...","description":"Run tests"}}`)
	for i := 0; i < b.N; i++ {
		_, _ = New().Slim(raw)
	}
}

func BenchmarkSlimWrite1MB(b *testing.B) {
	raw := []byte(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"/a","content":"` + strings.Repeat("x", 1<<20) + `"}}`)
	for i := 0; i < b.N; i++ {
		_, _ = New().Slim(raw)
	}
}
