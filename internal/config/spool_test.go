package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// packagedSpool creates the private copy that Windows gives a packaged app of our spool.
func packagedSpool(t *testing.T, local, app string) string {
	t.Helper()
	d := filepath.Join(local, "Packages", app, "LocalCache", "Local", "AgentHuddle", "spool")
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSpoolDirsIncludesPackagedApps(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	claude := packagedSpool(t, local, "Claude_abc")
	if err := os.MkdirAll(filepath.Join(local, "Packages", "Other_abc", "LocalCache"), 0o700); err != nil {
		t.Fatal(err)
	}
	c := &Config{DataDir: filepath.Join(local, "AgentHuddle")}
	want := []string{c.SpoolDir()}
	if runtime.GOOS == "windows" {
		want = append(want, claude)
	}
	if got := c.SpoolDirs(); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	// A data folder of its own (tests, portable) never reads the events of the installed one.
	c.DataDir = filepath.Join(t.TempDir(), "AgentHuddle")
	if got := c.SpoolDirs(); !slices.Equal(got, []string{c.SpoolDir()}) {
		t.Errorf("portable: got %q", got)
	}
}
