package web

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The rules for hiding sessions and dismissing notices live in dismiss.js (no DOM), so node can
// check them. The file is copied as .mjs because node reads .js as CommonJS in some versions.
func TestDismissLogic(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is required in CI")
		}
		t.Skip("node is not installed")
	}
	src, err := fs.ReadFile(Files, "dismiss.js")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("dismiss_test.mjs")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, b := range map[string][]byte{"dismiss.mjs": src, "dismiss_test.mjs": script} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(node, filepath.Join(dir, "dismiss_test.mjs")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// Everything hidden can be brought back from the screen, and hiding never calls the server: it
// is a display choice, not control over the session.
func TestHideAndDismissAreReversibleAndLocal(t *testing.T) {
	js, err := fs.ReadFile(Files, "app.js")
	if err != nil {
		t.Fatal(err)
	}
	html, err := fs.ReadFile(Files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `data-sfilter="hidden"`) {
		t.Error("index.html: missing the hidden sessions filter")
	}
	for _, fn := range []string{"hideSession", "showSession", "dismissNotice", "restoreNotices"} {
		m := regexp.MustCompile(`(?s)\nfunction ` + fn + `\(.*?\n}\r?\n`).FindString(string(js))
		if m == "" {
			t.Errorf("app.js: missing function %s", fn)
		} else if strings.Contains(m, "fetch(") {
			t.Errorf("app.js: %s calls the server", fn)
		}
		if len(regexp.MustCompile(`\b`+fn+`\b`).FindAllString(string(js), -1)) < 2 {
			t.Errorf("app.js: %s is never used", fn)
		}
	}
}
