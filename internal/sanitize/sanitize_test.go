package sanitize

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

func TestCleanRedactsSecretAtTruncationBoundary(t *testing.T) {
	secret := "sk-" + "ant-" + strings.Repeat("B", 40)
	s := strings.Repeat("a", 990) + " " + secret + strings.Repeat(" z", 1000)
	out := Clean(s, 1000) // the cut falls inside the secret
	if strings.Contains(out, "sk-ant-B") || strings.Contains(out, "BBBBBBBB") {
		t.Errorf("secret partially visible: …%s", out[len(out)-30:])
	}
}
