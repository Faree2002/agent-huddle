//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// cutUpdate runs a real update and kills its own process at the named step, like a power cut.
func cutUpdate(setup, dir, at string) int {
	cfg, err := config.Load()
	if err != nil {
		return 9
	}
	a := newApply(cfg, setup, dir, true, func(string, ...any) {})
	isolate(a)
	a.Launch = func(string, ...string) error { return nil }
	a.Step = func(name string) {
		if name == at {
			_ = windows.TerminateProcess(windows.CurrentProcess(), 77)
		}
	}
	_ = a.Do(context.Background())
	return 0
}

// A process killed in the middle of an update: opening the app does not touch the database nor the
// *.old, and the rescue leaves the old version with its data.
func TestKilledUpdateIsRecovered(t *testing.T) {
	for _, at := range []string{"journal written", "renamed huddle.exe", "renamed huddlew.exe", "setup done", "healthcheck done"} {
		t.Run(at, func(t *testing.T) {
			e := newApplyEnv(t, "ok", "real")
			self, _ := os.Executable()
			out, err := exec.Command(self, "cut-update", e.setup, e.dir, at).CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 77 {
				t.Fatalf("the update was not cut: %v %s", err, out)
			}

			before := listFiles(t, e.dir, e.cfg.UpdatesDir())
			db, _ := os.ReadFile(e.cfg.DBPath())
			if _, err := startServer(0, false); !errors.Is(err, errUpdatePending) {
				t.Fatalf("the app started over an interrupted update: %v", err)
			}
			if got := update.PendingInstallDir(e.cfg.UpdatesDir()); got != e.dir {
				t.Fatalf("the rescue would work on %q, want %q", got, e.dir)
			}
			cleanAfterUpdate(e.cfg, e.dir)
			if after := listFiles(t, e.dir, e.cfg.UpdatesDir()); after != before {
				t.Fatalf("files changed before the rescue:\n%s\n%s", before, after)
			}
			if now, _ := os.ReadFile(e.cfg.DBPath()); string(now) != string(db) {
				t.Fatal("the database changed before the rescue")
			}

			a := newApply(e.cfg, "", e.dir, false, t.Logf)
			isolate(a)
			run := a.Run
			a.Run = func(ctx context.Context, exe string, args ...string) error {
				if b, _ := os.ReadFile(exe); string(b) == "old" {
					return nil // the "old version" of these tests is not a program
				}
				return run(ctx, exe, args...)
			}
			a.Launch = func(exe string, args ...string) error {
				b, _ := os.ReadFile(exe)
				e.launched = append(e.launched, string(b))
				return nil
			}
			res, err := a.Recover(context.Background())
			if err != nil || !res.RolledBack {
				t.Fatalf("rescue: %+v %v", res, err)
			}
			for _, n := range []string{"huddle.exe", "huddlew.exe"} {
				if b, _ := os.ReadFile(filepath.Join(e.dir, n)); string(b) != "old" {
					t.Fatalf("%s not restored", n)
				}
			}
			if len(e.launched) != 1 || e.launched[0] != "old" {
				t.Fatalf("launched %d", len(e.launched))
			}
			if n := countRows(t, e.cfg.DBPath(), "sessions"); n != 1 {
				t.Fatalf("%d sessions after the rescue, want 1", n)
			}
			if err := checkUpdateState(e.cfg); err != nil {
				t.Fatalf("the app still cannot start: %v", err)
			}
		})
	}
}

func listFiles(t *testing.T, dirs ...string) string {
	t.Helper()
	var out []string
	for _, d := range dirs {
		ents, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			out = append(out, e.Name())
		}
	}
	return strings.Join(out, " ")
}

// While update-apply works, the app says so instead of starting the rescue over it.
func TestAppWaitsForRunningUpdate(t *testing.T) {
	cfg := testConfig(t)
	unlock, err := update.Lock(cfg.UpdatesDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startServer(0, false); !errors.Is(err, errUpdateRunning) {
		t.Fatalf("startServer during an update: %v", err)
	}
	unlock()
	if err := checkUpdateState(cfg); err != nil {
		t.Fatal(err)
	}
}

// useTestRunOnce points the sign-in entry to a key of this test only.
func useTestRunOnce(t *testing.T) {
	t.Helper()
	old := runOnceKey
	runOnceKey = fmt.Sprintf(`Software\AgentHuddleTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, runOnceKey)
		runOnceKey = old
	})
}

func TestRecoverAtSignInEntry(t *testing.T) {
	cfg := testConfig(t)
	useTestRunOnce(t)
	dir := `C:\Users\José Pérez\AppData\Local\Programs\AgentHuddle`
	if err := setRecoverAtSignIn(cfg, dir, true); err != nil {
		t.Fatal(err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runOnceKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	cmd, _, err := k.GetStringValue(runOnceName)
	if err != nil {
		t.Fatal(err)
	}
	args, err := windows.DecomposeCommandLine(cmd)
	want := []string{helperPath(cfg, "huddlew.exe"), "update-recover", "--install-dir", dir}
	if err != nil || strings.Join(args, "|") != strings.Join(want, "|") {
		t.Fatalf("command %q → %q, want %q", cmd, args, want)
	}
	for range 2 { // removing it twice is fine
		if err := setRecoverAtSignIn(cfg, dir, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := k.GetStringValue(runOnceName); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("entry left: %v", err)
	}
}

// The rescue starts from the copy update-apply ran from, or from a new copy if it is gone.
func TestStartRecoverUsesOrMakesTheCopy(t *testing.T) {
	cfg := testConfig(t)
	var exe, args string
	old := launchFn
	launchFn = func(e string, a ...string) error { exe, args = e, strings.Join(a, " "); return nil }
	t.Cleanup(func() { launchFn = old })
	if err := startRecover(cfg, true); err != nil {
		t.Fatal(err)
	}
	if !pathExists(exe) || filepath.Dir(exe) != cfg.UpdatesDir() || args != "update-recover --install-dir "+installDir()+" --reopen" {
		t.Fatalf("launched %q %q", exe, args)
	}
	if err := os.WriteFile(exe, []byte("kept"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := startRecover(cfg, false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "kept" {
		t.Fatal("the existing copy was replaced")
	}
}

// The Setup run by hand after a cut replaces both executables and leaves the *.old. It tells the
// app first (update-discard), so the rescue does not mix versions nor undo what the user installed.
func TestSetupByHandAfterCut(t *testing.T) {
	for _, at := range []string{"journal written", "renamed huddle.exe", "setup done"} {
		t.Run(at, func(t *testing.T) {
			e := newApplyEnv(t, "ok", "real")
			self, _ := os.Executable()
			if err := exec.Command(self, "cut-update", e.setup, e.dir, at).Run(); err == nil {
				t.Fatal("the update was not cut")
			}
			useTestRunOnce(t)
			if err := setRecoverAtSignIn(e.cfg, e.dir, true); err != nil {
				t.Fatal(err)
			}
			if err := runUpdateDiscard(nil); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"huddle.exe", "huddlew.exe"} {
				if err := os.WriteFile(filepath.Join(e.dir, n), []byte("newer"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkUpdateState(e.cfg); err != nil {
				t.Fatalf("the installed app cannot start: %v", err)
			}
			a := newApply(e.cfg, "", e.dir, false, t.Logf)
			isolate(a)
			if res, err := a.Recover(context.Background()); err != nil || res.RolledBack {
				t.Fatalf("rescue: %+v %v", res, err)
			}
			for _, n := range []string{"huddle.exe", "huddlew.exe"} {
				if b, _ := os.ReadFile(filepath.Join(e.dir, n)); string(b) != "newer" {
					t.Fatalf("%s = %.10q, want the installed one", n, b)
				}
			}
			k, err := registry.OpenKey(registry.CURRENT_USER, runOnceKey, registry.QUERY_VALUE)
			if err != nil {
				t.Fatal(err)
			}
			defer k.Close()
			if _, _, err := k.GetStringValue(runOnceName); !errors.Is(err, registry.ErrNotExist) {
				t.Fatalf("the rescue is still registered: %v", err)
			}
		})
	}
}

// Setup must stop, not install, while an update or a rescue is writing the same files.
func TestDiscardRefusesRunningUpdate(t *testing.T) {
	cfg := testConfig(t)
	useTestRunOnce(t)
	unlock, err := update.Lock(cfg.UpdatesDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := runUpdateDiscard([]string{"--timeout", "100ms"}); !errors.Is(err, update.ErrLocked) {
		t.Fatalf("err = %v, want ErrLocked", err)
	}
}

// An app started through a short (8.3) path is still found, so it can be closed.
func TestProcessesAtFindsShortPathStart(t *testing.T) {
	dir := filepath.Join(longPath(t.TempDir()), "carpeta con nombre largo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	exe := filepath.Join(dir, "huddlew.exe")
	if err := copyExe(self, exe); err != nil {
		t.Fatal(err)
	}
	p, _ := windows.UTF16PtrFromString(exe)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	short := windows.UTF16ToString(buf[:n])
	if err != nil || strings.EqualFold(short, exe) {
		t.Skip("this volume has no 8.3 names")
	}
	cmd := exec.Command(short, "wait-stdin")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); _ = cmd.Wait() }()
	got := processesAt(exe)
	if len(got) != 1 || int(got[0]) != cmd.Process.Pid {
		img, _ := imagePath(uint32(cmd.Process.Pid))
		t.Fatalf("processesAt = %v, want %d (Windows reports %q)", got, cmd.Process.Pid, img)
	}
}
