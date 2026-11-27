package claudecode

import (
	"bufio"
	"os"
	"path/filepath"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/providers/conformance"
)

func realFixtures(t *testing.T) [][]byte {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "..", "testdata", "fixtures", "session_subagent.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		if len(sc.Bytes()) > 0 {
			out = append(out, append([]byte(nil), sc.Bytes()...))
		}
	}
	return out
}

func TestConformance(t *testing.T) {
	conformance.Run(t, conformance.Suite{
		Adapter:   New(),
		Valid:     realFixtures(t),
		Unknown:   []byte(`{"session_id":"s","hook_event_name":"SomeFutureEvent","cwd":"/w"}`),
		NoSession: []byte(`{"hook_event_name":"Stop"}`),
		Foreign:   conformance.ForeignSamples,
		ContentProbe: func(secret string) []byte {
			return []byte(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Write","tool_use_id":"t",` +
				`"tool_input":{"file_path":"/a/.env","content":"` + conformance.ContentMarker + ` ` + secret + `"},` +
				`"tool_response":{"stdout":"` + conformance.ContentMarker + `"},"prompt":"usa ` + secret + `"}`)
		},
	})
}
