package ingest

import (
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	// Fake credentials are assembled at runtime so secret scanners (gitleaks, GitHub push
	// protection) do not report this test file. None of them is a real key.
	fake := func(parts ...string) string { return strings.Join(parts, "") }
	cases := map[string]string{
		"export ANTHROPIC_API_KEY=" + fake("sk-", "ant-", "api03-", "abcdefghijklmnop"): fake("sk-", "ant"),
		"curl -H 'Authorization: " + fake("Bea", "rer ") + "abcdefghijklmnopqrstuvwx'":  "abcdefghijklmnop",
		"git clone https://user:hunter2pass@github.com/x/y":                             "hunter2pass",
		"psql --password s3cr3tValue -h db":                                             "s3cr3tValue",
		`{"password": "p4ssw0rd!"}`:                                                     "p4ssw0rd",
		"token=" + fake("ghp", "_", "abcdefghijklmnopqrstuvwxyz0123"):                   fake("ghp", "_"),
		"aws " + fake("AKIA", "ABCDEFGHIJKLMNOP"):                                       fake("AKIA", "ABCDEFGHIJKLMNOP"),
	}
	for in, secret := range cases {
		out := Redact(in)
		if strings.Contains(out, secret) {
			t.Errorf("Redact(%q) = %q still contains %q", in, out, secret)
		}
		if !strings.Contains(out, "«redactado»") {
			t.Errorf("Redact(%q) = %q has no marker", in, out)
		}
	}
	// Ordinary text must survive.
	for _, keep := range []string{"Get auth status", "npm run test -- --token-file ./x", "List files in current directory", "go test ./..."} {
		if got := Redact(keep); got != keep && !strings.Contains(keep, "--token") {
			t.Errorf("Redact(%q) changed to %q", keep, got)
		}
	}
}

func TestTruncRuneSafe(t *testing.T) {
	s := strings.Repeat("ñ", 10) // 2 bytes each
	out := Trunc(s, 5)
	if !strings.HasSuffix(out, "…") || strings.ContainsRune(out, '�') {
		t.Errorf("bad trunc %q", out)
	}
}

func TestNormalizeMetadataOnly(t *testing.T) {
	p := `{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Write","tool_input":{"file_path":"/a/b.go","content":"SECRET CONTENT"}}`
	e, err := Normalize([]byte(p), 1, 1, 0, OriginLive)
	if err != nil {
		t.Fatal(err)
	}
	if e.AgentID != MainAgent || e.Detail["file_path"] != "/a/b.go" || e.Detail["content_len"] != 14 {
		t.Errorf("detail=%v", e.Detail)
	}
	if _, ok := e.Detail["content"]; ok {
		t.Error("file content must not be stored")
	}
	if _, err := Normalize([]byte(`{"hook_event_name":"Stop"}`), 1, 1, 0, OriginLive); err != ErrNoSession {
		t.Errorf("want ErrNoSession, got %v", err)
	}
	tn := `{"session_id":"s","hook_event_name":"UserPromptSubmit","prompt":"<task-notification>\n<status>completed</status>\n<summary>Agent \"x\" finished</summary></task-notification>"}`
	e, _ = Normalize([]byte(tn), 1, 1, 0, OriginLive)
	if e.Detail["system_turn"] != true || e.Detail["task_status"] != "completed" {
		t.Errorf("task notification: %v", e.Detail)
	}
}
