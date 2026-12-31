package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/core"
)

// notifier collects the notices and runs the scheduled checks by hand.
type notifier struct {
	t       *testing.T
	e       *env
	got     []Notice
	pending []func()
}

func newNotifier(t *testing.T) *notifier {
	n := &notifier{t: t, e: start(t)}
	n.e.srv.Notify = func(x Notice) { n.got = append(n.got, x) }
	n.e.srv.notices.schedule = func(_ time.Duration, f func()) { n.pending = append(n.pending, f) }
	return n
}

func (n *notifier) event(age time.Duration, origin string, session, event, extra string) {
	n.t.Helper()
	p := fmt.Sprintf(`{"session_id":%q,"cwd":%q,"hook_event_name":%q%s}`, session, n.e.cfg.DataDir, event, extra)
	if err := n.e.srv.ingest(core.Envelope{V: 2, Provider: "claude-code", HookTS: time.Now().Add(-age).UnixNano(), Payload: json.RawMessage(p)}, origin); err != nil {
		n.t.Fatal(err)
	}
}

const stillWaiting = `,"notification_type":"permission_prompt","message":"x"`

const secretAsk = `,"tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"deploy --secret"}`

func (n *notifier) ask(age time.Duration, origin string, session string) {
	n.t.Helper()
	n.event(age, origin, session, "PermissionRequest", secretAsk)
	n.event(0, origin, session, "Notification", stillWaiting)
}

// check runs what was scheduled and returns the new notices.
func (n *notifier) check() []Notice {
	run := n.pending
	n.pending, n.got = nil, nil
	for _, f := range run {
		f()
	}
	return n.got
}

func TestNotifiesOnceWhenAnAgentWaits(t *testing.T) {
	n := newNotifier(t)
	n.ask(4*time.Second, core.OriginLive, "s1")
	got := n.check()
	if len(got) != 1 || got[0].SessionID != "s1" || got[0].Question || got[0].Agent != "Claude Code" || got[0].Project == "" {
		t.Fatalf("got %+v", got)
	}
	if strings.Contains(fmt.Sprintf("%+v", got[0]), "deploy") {
		t.Error("the notice carries the command")
	}
	n.event(0, core.OriginLive, "s1", "Notification", stillWaiting)
	if got := n.check(); len(got) != 0 {
		t.Errorf("announced again: %+v", got)
	}
}

// Approving sends no event: until the command ends, the request looks open.
func TestAnApprovedLongCommandDoesNotNotify(t *testing.T) {
	n := newNotifier(t)
	n.event(20*time.Second, core.OriginLive, "s1", "PermissionRequest", secretAsk)
	n.event(0, core.OriginLive, "s1", "Notification", `,"notification_type":"idle_prompt"`)
	if got := n.check(); len(got) != 0 {
		t.Errorf("notified without Claude Code saying it still waits: %+v", got)
	}
}

func TestNotifiesAQuestionUnlessItIsAnsweredQuickly(t *testing.T) {
	const q = `,"tool_name":"AskUserQuestion","tool_use_id":"q1","tool_input":{"questions":[{"question":"A?"}]}`
	n := newNotifier(t)
	n.event(0, core.OriginLive, "s1", "PreToolUse", q)
	if got := n.check(); len(got) != 0 || len(n.pending) != 1 {
		t.Fatalf("too soon: %+v, %d checks left", got, len(n.pending))
	}
	n.event(0, core.OriginLive, "s1", "PostToolUse", q)
	if got := n.check(); len(got) != 0 {
		t.Errorf("already answered: %+v", got)
	}
	n.event(4*time.Second, core.OriginLive, "s2", "PreToolUse", q)
	if got := n.check(); len(got) != 1 || !got[0].Question {
		t.Errorf("unanswered question: %+v", got)
	}
}

func TestDoesNotNotify(t *testing.T) {
	for name, set := range map[string]func(*notifier){
		"deferred": func(n *notifier) { n.ask(4*time.Second, core.OriginDeferred, "s1") },
		"old":      func(n *notifier) { n.ask(time.Hour, core.OriginLive, "s1") },
		"ended": func(n *notifier) {
			n.ask(4*time.Second, core.OriginLive, "s1")
			n.event(0, core.OriginLive, "s1", "SessionEnd", "")
		},
		"off": func(n *notifier) {
			n.post(`{"on":false}`, http.StatusOK)
			n.ask(4*time.Second, core.OriginLive, "s1")
		},
		"hidden session": func(n *notifier) {
			n.post(`{"hidden":["s1"]}`, http.StatusOK)
			n.ask(4*time.Second, core.OriginLive, "s1")
		},
		"hidden provider": func(n *notifier) {
			n.e.cfg.UI = &config.UIPrefs{HiddenProviders: []string{"claude-code"}}
			n.ask(4*time.Second, core.OriginLive, "s1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := newNotifier(t)
			set(n)
			if got := n.check(); len(got) != 0 {
				t.Errorf("notified: %+v", got)
			}
		})
	}
}

func (n *notifier) post(body string, want int) string {
	n.t.Helper()
	code, out := postJSON(n.t, n.e, "/api/notify", n.e.base, body)
	if code != want {
		n.t.Fatalf("%s: %d, want %d", body, code, want)
	}
	return out
}

func TestNotifySwitch(t *testing.T) {
	n := newNotifier(t)
	if out := n.post(`{"on":false}`, http.StatusOK); !strings.Contains(out, `"on":false`) || !strings.Contains(out, `"available":true`) {
		t.Errorf("got %s", out)
	}
	if n.e.cfg.NotificationsEnabled() {
		t.Error("still on")
	}
	n.post(`{"sample":true}`, http.StatusOK)
	if len(n.got) != 1 || n.got[0].SessionID != "" {
		t.Errorf("sample: %+v", n.got)
	}
	n.post(`{"other":1}`, http.StatusBadRequest)
	if code, _ := postJSON(t, n.e, "/api/notify", "http://evil.example.com", `{"on":true}`); code != http.StatusForbidden {
		t.Errorf("another site: %d", code)
	}
	n.e.srv.Notify = nil
	n.post(`{"on":true}`, http.StatusNotImplemented)
}
