package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
)

// The private spool of a packaged app counts, but only once: a program run by that app sees the
// same files in our folder too.
func TestScanSpoolsCountsEachFileOnce(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows redirects packaged apps")
	}
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	cfg := &config.Config{DataDir: filepath.Join(local, "AgentHuddle")}
	private := filepath.Join(local, "Packages", "Claude_abc", "LocalCache", "Local", "AgentHuddle", "spool")
	for _, f := range []string{
		filepath.Join(cfg.SpoolDir(), "1.json"), filepath.Join(private, "1.json"),
		filepath.Join(private, "2.json"), filepath.Join(private, "bad", "3.json"),
	} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	si, err := scanSpools(cfg)
	if err != nil || si.pending != 2 || len(si.corrupt) != 2 || si.bad != 1 {
		t.Errorf("got %+v, %v; want 2 pending, 2 damaged, 1 set aside", si, err)
	}
}
