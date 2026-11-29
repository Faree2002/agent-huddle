package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
)

func installedExe(t *testing.T, settings string) string {
	t.Helper()
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// S5: the silent update (and a silent install after "No") runs install-hooks --only-existing,
// which never adds hooks the user did not accept: with no Agent Huddle hooks, settings.json is
// not created nor changed.
func TestInstallHooksOnlyExistingDoesNotAdd(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	out, err := captureStdout(t, func() error {
		return installHooks([]string{"--only-existing", "--settings", settings, "--exe", `C:\new\huddlew.exe`}, false)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Fatalf("settings.json was created: %v", err)
	}
	if !strings.Contains(out, "no se agregan") {
		t.Errorf("output: %q", out)
	}

	// A settings.json with other content is left byte for byte.
	orig := []byte("{\n  \"model\": \"opus\"\n}\n")
	if err := os.WriteFile(settings, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return installHooks([]string{"--only-existing", "--settings", settings, "--exe", `C:\new\huddlew.exe`}, false)
	}); err != nil {
		t.Fatal(err)
	}
	if got := installedExe(t, settings); got != string(orig) {
		t.Fatalf("settings.json changed:\n%s", got)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("backup or temp files written: %v", ents)
	}
}

// S5: with only some hooks registered (a user removed the rest, or a newer version observes more
// events), --only-existing refreshes those and adds none.
func TestInstallHooksOnlyExistingKeepsPartialSet(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	first := install.ObservedEvents[0]
	if _, err := install.InstallFor(settings, `C:\old\huddlew.exe`, claudecode.ID, []string{first}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return installHooks([]string{"--only-existing", "--settings", settings, "--exe", `C:\new\huddlew.exe`}, false)
	}); err != nil {
		t.Fatal(err)
	}
	inst, _, _, err := install.Status(settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(inst) != 1 || inst[0] != first {
		t.Fatalf("installed events = %v, want only %s", inst, first)
	}
	if got := installedExe(t, settings); !strings.Contains(got, `C:\\new\\huddlew.exe`) {
		t.Fatalf("the remaining hook was not refreshed:\n%s", got)
	}
}

// S5: hooks the user did accept are refreshed (new program path) by the silent update.
func TestInstallHooksOnlyExistingRefreshes(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	if _, err := install.Install(settings, `C:\old\huddlew.exe`, false); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return installHooks([]string{"--only-existing", "--settings", settings, "--exe", `C:\new\huddlew.exe`}, false)
	}); err != nil {
		t.Fatal(err)
	}
	got := installedExe(t, settings)
	if !strings.Contains(got, `C:\\new\\huddlew.exe`) || strings.Contains(got, `C:\\old\\huddlew.exe`) {
		t.Fatalf("hooks not refreshed:\n%s", got)
	}
}

// Regression: install-hooks without --only-existing still adds the hooks (first install, CLI).
func TestInstallHooksStillAdds(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	if _, err := captureStdout(t, func() error {
		return installHooks([]string{"--settings", settings, "--exe", `C:\x\huddlew.exe`}, false)
	}); err != nil {
		t.Fatal(err)
	}
	if inst, _, _, err := install.Status(settings); err != nil || len(inst) == 0 {
		t.Fatalf("hooks not added: %v %v", inst, err)
	}
}

// S5: "No" in the installer's dialog exits with a distinct code (the installer then records
// HooksDeclined=1) and writes nothing.
func TestInstallHooksGUIDecline(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("--gui is Windows only")
	}
	oldConfirm, oldInfo := hookConfirm, hookInfo
	hookConfirm = func(title, text string) bool { return false }
	hookInfo = func(title, text string) {}
	t.Cleanup(func() { hookConfirm, hookInfo = oldConfirm, oldInfo })
	settings := filepath.Join(t.TempDir(), "settings.json")
	err := installHooks([]string{"--gui", "--settings", settings, "--exe", `C:\x\huddlew.exe`}, false)
	if !errors.Is(err, errHooksDeclined) || exitCode(err) != exitHooksDeclined {
		t.Fatalf("got %v (exit %d)", err, exitCode(err))
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Fatalf("settings.json written after No: %v", err)
	}

	hookConfirm = func(title, text string) bool { return true }
	if err := installHooks([]string{"--gui", "--settings", settings, "--exe", `C:\x\huddlew.exe`}, false); err != nil || exitCode(err) != 0 {
		t.Fatalf("accept: %v", err)
	}
	if inst, _, _, _ := install.Status(settings); len(inst) == 0 {
		t.Fatal("hooks not added after Sí")
	}
}

func TestExitCode(t *testing.T) {
	if exitCode(nil) != 0 || exitCode(errors.New("x")) != 1 || exitCode(errHooksDeclined) != exitHooksDeclined {
		t.Fatal("exit codes")
	}
}

// Regression (staticcheck SA4006): when refreshing the registered hooks fails, --only-existing
// returns the error instead of losing it and crashing on a nil result.
func TestInstallHooksOnlyExistingReportsWriteError(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "settings.json")
	if _, err := install.Install(settings, `C:\old\huddlew.exe`, false); err != nil {
		t.Fatal(err)
	}
	// A read-only file blocks the write on Windows; a read-only folder blocks the temporary file
	// and the rename on Unix.
	dir := filepath.Dir(settings)
	if err := os.Chmod(settings, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(dir, 0o755)
		_ = os.Chmod(settings, 0o644)
	})
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		_ = os.Remove(f.Name())
		if g, err := os.OpenFile(settings, os.O_WRONLY, 0); err == nil {
			g.Close()
			t.Skip("settings.json and its folder are still writable (running as root?)")
		}
	}
	_, err := captureStdout(t, func() error {
		return installHooks([]string{"--only-existing", "--settings", settings, "--exe", `C:\new\huddlew.exe`}, false)
	})
	if err == nil {
		t.Fatal("installHooks returned nil, want the write error")
	}
}
