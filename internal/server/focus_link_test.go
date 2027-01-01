package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/hookcli"
	"github.com/Faree2002/agent-huddle/internal/proc"
)

// A session of the Claude desktop app is opened by its link; any other, by its window.
func TestFocusDesktopSession(t *testing.T) {
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	e := start(t)
	var link string
	var focused bool
	var openErr error
	openLinkFn = func(l string) error { link = l; return openErr }
	focusFn = func(int, string) error { focused = true; return nil }
	t.Cleanup(func() { openLinkFn, focusFn = proc.OpenLink, proc.Focus })
	hookcli.Run(strings.NewReader(`{"session_id":"d1","hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`), nil)

	record := filepath.Join(claude, "sessions", strconv.Itoa(os.Getppid())+".json")
	if err := os.MkdirAll(filepath.Dir(record), 0o755); err != nil {
		t.Fatal(err)
	}
	const url = "claude://claude.ai/epitaxy/local_0a-1"
	for _, c := range []struct {
		name, record string
		openErr      error
		link         string
		focused      bool
	}{
		{"desktop app", `{"sessionId":"d1","entrypoint":"claude-desktop","hostSessionId":"local_0a-1"}`, nil, url, false},
		{"link fails", `{"sessionId":"d1","entrypoint":"claude-desktop","hostSessionId":"local_0a-1"}`, errors.New("no app"), url, true},
		{"terminal", `{"sessionId":"d1","entrypoint":"cli"}`, nil, "", true},
		{"another session's record", `{"sessionId":"old","entrypoint":"claude-desktop","hostSessionId":"local_0a-1"}`, nil, "", true},
		{"no app session", `{"sessionId":"d1","entrypoint":"claude-desktop"}`, nil, "", true},
		{"unsafe id", `{"sessionId":"d1","entrypoint":"claude-desktop","hostSessionId":"local_1/../x?q=y"}`, nil, "", true},
		{"not JSON", `{`, nil, "", true},
		{"no record", "", nil, "", true},
	} {
		link, focused, openErr = "", false, c.openErr
		_ = os.Remove(record)
		if c.record != "" {
			if err := os.WriteFile(record, []byte(c.record), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		code, reason := postFocus(t, e, e.base, `{"session_id":"d1"}`)
		if code != http.StatusOK || reason != "" || link != c.link || focused != c.focused {
			t.Errorf("%s: %d %q link=%q focused=%v", c.name, code, reason, link, focused)
		}
	}
}
