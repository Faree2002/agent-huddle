package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/hookcli"
	"github.com/Faree2002/agent-huddle/internal/proc"
)

func postFocus(t *testing.T, e *env, origin, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+"/api/sessions/focus", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Reason string }
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out.Reason
}

func TestFocusSession(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir()) // never the real sessions of this PC
	e := start(t)
	var got int
	var dir string
	focusFn = func(pid int, d string) error { got, dir = pid, d; return nil }
	t.Cleanup(func() { focusFn = proc.Focus })

	// The hook records its parent process (Claude Code) as the session's pid.
	hookcli.Run(strings.NewReader(`{"session_id":"f1","hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`), nil)

	if code, _ := postFocus(t, e, "http://evil.example.com", `{"session_id":"f1"}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin focus allowed: %d", code)
	}
	if code, _ := postFocus(t, e, e.base, `{"session_id":"nope"}`); code != http.StatusNotFound {
		t.Fatalf("unknown session: %d", code)
	}
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusOK || reason != "" || got != os.Getppid() || dir != "/w" {
		t.Fatalf("focus: %d %q pid=%d want %d, dir=%q", code, reason, got, os.Getppid(), dir)
	}

	// A window came to the front, but it may not be the session's: never reported as a plain success.
	focusFn = func(int, string) error { return proc.ErrUnsure }
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusOK || reason != "unsure" {
		t.Fatalf("unsure: %d %q", code, reason)
	}

	focusFn = func(int, string) error { return proc.ErrNoWindow }
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusConflict || reason != "no_window" {
		t.Fatalf("no window: %d %q", code, reason)
	}
	focusFn = func(int, string) error { return proc.ErrUnsupported }
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusNotImplemented || reason != "unsupported" {
		t.Fatalf("unsupported: %d %q", code, reason)
	}
}
