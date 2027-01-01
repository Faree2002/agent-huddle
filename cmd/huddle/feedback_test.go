package main

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The report page opens with the version and the system only: the user writes and sends the rest.
func TestFeedbackURLCarriesOnlyVersionAndSystem(t *testing.T) {
	cfg := testConfig(t)
	token, err := cfg.Token(true)
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	home, _ := os.UserHomeDir()
	want := map[string]string{
		"bug":      "template=bug.yml&version=0.6.0-rc1&os=Windows 11",
		"idea":     "template=feature.yml",
		"security": "",
	}
	for kind, params := range want {
		raw, err := feedbackURL(kind, "0.6.0-rc1", "Windows 10.0.26300")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.Fragment != "" {
			t.Fatalf("%s: unexpected address %q (%v)", kind, raw, err)
		}
		q, err := url.ParseQuery(strings.ReplaceAll(params, " ", "%20"))
		if err != nil {
			t.Fatal(err)
		}
		if got := u.Query(); got.Encode() != q.Encode() {
			t.Errorf("%s: parameters %v, want %v", kind, got, q)
		}
		dec, _ := url.QueryUnescape(raw)
		for _, secret := range []string{token, cfg.DataDir, wd, home} {
			if strings.Contains(strings.ToLower(dec), strings.ToLower(secret)) {
				t.Errorf("%s: the address leaks %q", kind, secret)
			}
		}
	}
	if u, _ := feedbackURL("security", "1", ""); !strings.HasSuffix(u, "/security/advisories/new") {
		t.Errorf("security reports must be private, got %q", u)
	}
	if u, _ := feedbackURL("gemini-terms", "1", ""); u != "https://antigravity.google/terms" {
		t.Errorf("unexpected address for Google's terms: %q", u)
	}
	for _, kind := range []string{"nanobanana-key", "nanobanana-prices", "nanobanana-terms"} {
		if u, err := feedbackURL(kind, "1", ""); err != nil || !regexp.MustCompile(`^https://(ai|aistudio)\.google\.(dev|com)/`).MatchString(u) {
			t.Errorf("%s: %q %v", kind, u, err)
		}
	}
	if u, err := feedbackURL("https://example.com", "1", ""); err == nil {
		t.Errorf("unknown kind accepted: %q", u)
	}
}

func TestFeedbackSystemNames(t *testing.T) {
	for in, want := range map[string]string{
		"Windows 10.0.22000": "Windows 11", "Windows 10.0.26300": "Windows 11",
		"Windows 10.0.19045": "Windows 10", "Windows 6.1.7601": "Otro", "": "Otro",
	} {
		if got := feedbackOS(in); got != want {
			t.Errorf("feedbackOS(%q) = %q, want %q", in, got, want)
		}
	}
}

// The parameters only work if the issue forms have those fields and options.
func TestFeedbackMatchesIssueForms(t *testing.T) {
	bug, err := os.ReadFile("../../.github/ISSUE_TEMPLATE/bug.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, re := range []string{`(?m)^\s+id: version\r?$`, `(?m)^\s+id: os\r?$`, `(?m)^\s+- Windows 11\r?$`, `(?m)^\s+- Windows 10\r?$`, `(?m)^\s+- Otro\r?$`} {
		if !regexp.MustCompile(re).Match(bug) {
			t.Errorf("bug.yml does not match %s", re)
		}
	}
	if _, err := os.Stat("../../.github/ISSUE_TEMPLATE/feature.yml"); err != nil {
		t.Error(err)
	}
}
