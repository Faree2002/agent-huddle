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

// The rules for hiding sessions and dismissing notices live in dismiss.js, who sits at the table in
// ronda.js, the connection in live.js, the example in demo.js and the clean-up of messages in text.js (no DOM needed), so
// node can check them. The files are copied as .mjs because node reads .js as CommonJS in some versions.
func TestLogicWithNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is required in CI")
		}
		t.Skip("node is not installed")
	}
	for _, name := range []string{"demo", "dismiss", "live", "ronda", "text"} {
		t.Run(name, func(t *testing.T) {
			src, err := fs.ReadFile(Files, name+".js")
			if err != nil {
				t.Fatal(err)
			}
			script, err := os.ReadFile(name + "_test.mjs")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for file, b := range map[string][]byte{name + ".mjs": src, name + "_test.mjs": script} {
				if err := os.WriteFile(filepath.Join(dir, file), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			out, err := exec.Command(node, filepath.Join(dir, name+"_test.mjs")).CombinedOutput()
			if err != nil || !strings.Contains(string(out), "ok") {
				t.Fatalf("%v\n%s", err, out)
			}
		})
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
