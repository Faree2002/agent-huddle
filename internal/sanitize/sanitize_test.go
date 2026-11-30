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

// fake assembles fake credentials at runtime so secret scanners do not report this file.
func fake(parts ...string) string { return strings.Join(parts, "") }

func TestRedactNewPatterns(t *testing.T) {
	const m = "«redactado»"
	cases := []struct{ name, in, want string }{
		{"stripe live key", "STRIPE=" + fake("sk_", "live_", "51HxAbCdEfGhIjKlMnOpQr"), "STRIPE=" + m},
		{"gitlab token", "git push " + fake("glpat", "-", "xY7abcdEFGhijkLMNop12"), "git push " + m},
		{"npm token", "echo " + fake("npm_", "abcdefghijklmnopqrstuvwxyz0123456789"), "echo " + m},
		{"hugging face token", "hub login " + fake("hf_", "AbCdEfGhIjKlMnOpQrStUvWxYz01234567"), "hub login " + m},
		{"google oauth token", "gcloud " + fake("ya29", ".", "a0AfH6SMBxyzABCDEFGHIJ"), "gcloud " + m},
		{"basic auth header", "curl -H 'Authorization: Basic " + fake("dXNlcjpw", "YXNzd29yZA==") + "' x", "curl -H 'Authorization: Basic " + m + "' x"},
		{"curl -u", "curl -u admin:" + fake("hunter", "2pass") + " https://x", "curl -u " + m + " https://x"},
		{"curl --user", "curl --user admin:" + fake("hunter", "2pass") + " https://x", "curl --user " + m + " https://x"},
		{"mysql -p attached", "mysql -u root -p" + fake("S3cr", "etPw") + " db", "mysql -u root -p" + m + " db"},
		{"azure account key", "DefaultEndpointsProtocol=https;AccountName=x;AccountKey=" + fake("abc123", "+/def==") + ";EndpointSuffix=core",
			"DefaultEndpointsProtocol=https;AccountName=x;AccountKey=" + m + ";EndpointSuffix=core"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); got != tc.want {
				t.Errorf("Redact(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		})
	}
}

// Ordinary text that looks a bit like the new patterns must stay untouched.
func TestRedactNewPatternsKeepOrdinaryText(t *testing.T) {
	for _, keep := range []string{
		"echo $npm_package_version",
		"npm_config_registry=https://registry.npmjs.org",
		"from huggingface_hub import hf_hub_download",
		"basic usage of the authorization module",
		"mysql -P 3306 -u root",
		"mysql -u root -p",
		"mysql -u root -p dbname",
		"curl -s https://example.com",
	} {
		if got := Redact(keep); got != keep {
			t.Errorf("Redact(%q) changed to %q", keep, got)
		}
	}
}

// Existing patterns keep producing exactly the same output as before the new ones were added.
func TestRedactExistingPatternsUnchanged(t *testing.T) {
	const m = "«redactado»"
	cases := []struct{ name, in, want string }{
		{"anthropic key", "export ANTHROPIC_API_KEY=" + fake("sk-", "ant-", "api03-", "abcdefghijklmnop"), "export ANTHROPIC_API_KEY=" + m},
		{"openai key", "k " + fake("sk-", "abcdefghijklmnopqrstuvwx"), "k " + m},
		{"bearer", "curl -H 'Authorization: " + fake("Bea", "rer ") + "abcdefghijklmnopqrstuvwx'", "curl -H 'Authorization: " + m + "'"},
		{"url credentials", "git clone https://user:hunter2pass@github.com/x/y", "git clone https://user:" + m + "@github.com/x/y"},
		{"password flag", "psql --password s3cr3tValue -h db", "psql --password " + m + " -h db"},
		{"json password", `{"password": "p4ssw0rd!"}`, `{"password": ` + m + `}`},
		{"github token", "token=" + fake("ghp", "_", "abcdefghijklmnopqrstuvwxyz0123"), "token=" + m},
		{"github pat", "x " + fake("github", "_pat_", "abcdefghijklmnopqrstuvwxyz"), "x " + m},
		{"slack token", "x " + fake("xox", "b-", "1234567890-abcdef"), "x " + m},
		{"aws key", "aws " + fake("AKIA", "ABCDEFGHIJKLMNOP"), "aws " + m},
		{"google api key", "k=" + fake("AIza", "SyAbcdefghijklmnopqrstuvwxyz012345"), "k=" + m},
		{"jwt", "t " + fake("eyJ", "hbGciOiJIUzI1", ".eyJzdWIiOiIxMjM0", ".SflKxwRJSMeKKF2QT4"), "t " + m},
		{"private key", fake("-----BEGIN RSA PRI", "VATE KEY-----\nabc\n-----END RSA PRI", "VATE KEY-----"), m},
		{"shared access key", "Endpoint=sb://x;SharedAccessKey=" + fake("abc", "def==") + ";", "Endpoint=sb://x;SharedAccessKey=" + m + ";"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Redact(tc.in); got != tc.want {
				t.Errorf("Redact(%q)\n got %q\nwant %q", tc.in, got, tc.want)
			}
		})
	}
}
