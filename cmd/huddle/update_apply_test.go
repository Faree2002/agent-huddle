package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("AGENT_HUDDLE_HOME", t.TempDir())
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// S1: "Actualizar" (and installing on exit) now hands the verified Setup to update-apply; the app
// still closes itself only when it must come back afterwards (previous behavior of Start).
func TestManagerStartRunsUpdateApply(t *testing.T) {
	cfg := testConfig(t)
	var got []string
	old := startApplyFn
	startApplyFn = func(c *config.Config, setup string, reopen bool) error {
		got = append(got, filepath.Base(setup)+map[bool]string{true: " reopen", false: ""}[reopen])
		return nil
	}
	t.Cleanup(func() { startApplyFn = old })
	quit := make(chan struct{}, 2)
	m, closeLog := newUpdateManager(cfg, func() { quit <- struct{}{} })
	defer closeLog()

	if err := m.Start("a.exe", true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Fatal("the app did not close itself for the update")
	}
	if err := m.Start("b.exe", false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quit:
		t.Fatal("installing on exit must not call quit again")
	case <-time.After(100 * time.Millisecond):
	}
	if strings.Join(got, ",") != "a.exe reopen,b.exe" {
		t.Fatalf("update-apply started with %q", got)
	}
}

// S1: update-apply runs from a copy in the updates folder (the installed files get replaced) and
// is told which Setup, which install folder and whether to reopen the app.
func TestStartApplyCopiesItselfAndLaunches(t *testing.T) {
	cfg := testConfig(t)
	var exe string
	var args []string
	old := launchFn
	launchFn = func(e string, a ...string) error { exe, args = e, a; return nil }
	t.Cleanup(func() { launchFn = old })

	if err := startApply(cfg, `C:\x\Setup.exe`, true); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(exe) != cfg.UpdatesDir() || !strings.HasPrefix(filepath.Base(exe), "huddle-update") {
		t.Fatalf("update-apply runs from %q, want a copy in %q", exe, cfg.UpdatesDir())
	}
	self, _ := os.Executable()
	a, _ := os.Stat(self)
	b, err := os.Stat(exe)
	if err != nil || a.Size() != b.Size() {
		t.Fatalf("copy: %v (sizes %d / %v)", err, a.Size(), b)
	}
	want := "update-apply --setup C:\\x\\Setup.exe --install-dir " + installDir() + " --reopen"
	if got := strings.Join(args, " "); got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
}

// S1: at the next start the *.old of a good update are removed; the existing cleanup of the
// updates folder (installers, partial downloads) still happens and other files stay.
func TestCleanAfterUpdate(t *testing.T) {
	cfg := testConfig(t)
	inst := t.TempDir()
	files := map[string]string{
		filepath.Join(cfg.UpdatesDir(), "AgentHuddle-Setup-0.6.0.exe"): "gone",
		filepath.Join(cfg.UpdatesDir(), ".download-123"):               "gone",
		filepath.Join(cfg.UpdatesDir(), "postponed.json"):              "kept",
		filepath.Join(inst, "huddlew.exe.old"):                         "gone",
		filepath.Join(inst, "huddle.exe.old"):                          "gone",
		filepath.Join(inst, "huddlew.exe"):                             "kept",
	}
	for p := range files {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cleanAfterUpdate(cfg, inst)
	for p, want := range files {
		_, err := os.Stat(p)
		if got := map[bool]string{true: "kept", false: "gone"}[err == nil]; got != want {
			t.Errorf("%s: %s, want %s", filepath.Base(p), got, want)
		}
	}
}

// When the installer or update-apply asks the app to quit, a waiting update is not installed on
// exit (that would start a second installer). A normal "Salir" still installs it.
func TestQuitRequestSkipsInstallOnExit(t *testing.T) {
	calls := 0
	onExit := func() bool { calls++; return true }
	if exitInstall(true, onExit) || calls != 0 {
		t.Fatalf("installed on a quit request (calls=%d)", calls)
	}
	if !exitInstall(false, onExit) || calls != 1 {
		t.Fatalf("normal exit did not install (calls=%d)", calls)
	}
}
