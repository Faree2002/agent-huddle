package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/core"
)

// On Windows the hooks of a packaged app write in that app's private copy of the spool. Its events
// are loaded together with ours, oldest first, and a damaged file is set aside in its own folder.
func TestDrainReadsPackagedAppSpool(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows redirects packaged apps")
	}
	s, cfg, _ := spoolEnv(t)
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	cfg.DataDir = filepath.Join(local, "AgentHuddle")
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(local, "Packages", "Claude_abc", "LocalCache", "Local", "AgentHuddle", "spool")
	if err := os.MkdirAll(private, 0o700); err != nil {
		t.Fatal(err)
	}
	put := func(dir string, ts int64) {
		b, _ := json.Marshal(core.Envelope{V: 2, Provider: "claude-code", HookTS: ts, Payload: json.RawMessage(`{}`)})
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%020d.json", ts)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(cfg.SpoolDir(), 1)
	put(private, 2)
	put(cfg.SpoolDir(), 3)
	damaged := fmt.Sprintf("%020d.json", 4)
	if err := os.WriteFile(filepath.Join(private, damaged), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []int64
	s.ingestFn = func(env core.Envelope, origin string) error {
		if origin != core.OriginDeferred {
			t.Errorf("%d: origin %q", env.HookTS, origin)
		}
		got = append(got, env.HookTS)
		return nil
	}
	s.drainSpool()
	if !slices.Equal(got, []int64{1, 2, 3}) {
		t.Errorf("loaded %v, want 1 2 3 in order", got)
	}
	if left := append(spoolNames(t, private), spoolNames(t, cfg.SpoolDir())...); len(left) != 0 {
		t.Errorf("left in the spool: %v", left)
	}
	if bad := spoolNames(t, filepath.Join(private, "bad")); !slices.Equal(bad, []string{damaged}) {
		t.Errorf("set aside: %v", bad)
	}
}
