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
	e := start(t)
	var got int
	focusFn = func(pid int) error { got = pid; return nil }
	t.Cleanup(func() { focusFn = proc.Focus })

	// The hook records its parent process (Claude Code) as the session's pid.
	hookcli.Run(strings.NewReader(`{"session_id":"f1","hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`), nil)

	if code, _ := postFocus(t, e, "http://evil.example.com", `{"session_id":"f1"}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin focus allowed: %d", code)
	}
	if code, _ := postFocus(t, e, e.base, `{"session_id":"nope"}`); code != http.StatusNotFound {
		t.Fatalf("unknown session: %d", code)
	}
	if code, _ := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusOK || got != os.Getppid() {
		t.Fatalf("focus: %d pid=%d want %d", code, got, os.Getppid())
	}

	focusFn = func(int) error { return proc.ErrNoWindow }
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusConflict || reason != "no_window" {
		t.Fatalf("no window: %d %q", code, reason)
	}
	focusFn = func(int) error { return proc.ErrUnsupported }
	if code, reason := postFocus(t, e, e.base, `{"session_id":"f1"}`); code != http.StatusNotImplemented || reason != "unsupported" {
		t.Fatalf("unsupported: %d %q", code, reason)
	}
}
