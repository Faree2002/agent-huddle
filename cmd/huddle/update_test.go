package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/update"
)

// captureStdout runs f and returns what it printed.
func captureStdout(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	ferr := f()
	w.Close()
	os.Stdout = old
	return <-done, ferr
}

// Regression: "huddle update --check" only reports the new version (and now logs the search);
// it downloads and installs nothing.
func TestUpdateCheckOnlyReports(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	var downloads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/"+update.Repo+"/releases") {
			fmt.Fprintf(w, `[{"tag_name":"v9.0.0","assets":[{"name":"AgentHuddle-Setup-9.0.0.exe","browser_download_url":"%[1]s/setup"},{"name":"SHA256SUMS.txt","browser_download_url":"%[1]s/sums"}]}]`, "http://"+r.Host)
			return
		}
		downloads++
	}))
	defer srv.Close()
	oldAPI, oldVersion := updateAPI, version
	updateAPI, version = srv.URL, "0.5.0"
	t.Cleanup(func() { updateAPI, version = oldAPI, oldVersion })

	out, err := captureStdout(t, func() error { return runUpdate([]string{"--check"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Hay una versión nueva: 9.0.0 (tenés 0.5.0).") {
		t.Fatalf("output: %q", out)
	}
	if downloads != 0 {
		t.Fatalf("--check downloaded %d files", downloads)
	}
	if ents, _ := os.ReadDir(filepath.Join(home, "updates")); len(ents) != 0 {
		t.Fatalf("--check left files: %v", ents)
	}
	b, err := os.ReadFile(filepath.Join(home, "logs", "update.log"))
	if err != nil || !strings.Contains(string(b), "búsqueda: hay una versión nueva 9.0.0") {
		t.Fatalf("update.log: %q %v", b, err)
	}
}
