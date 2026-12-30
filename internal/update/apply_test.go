package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeInstall is an install dir with the two executables of version "old", plus recorders for
// every step update-apply takes.
type fakeInstall struct {
	t        *testing.T
	dir      string
	log      []string
	runs     []string
	launched []string
	restored string
	version  string
	setupErr error // what the fake Setup returns (after writing the new files)
	writeNew bool  // the fake Setup writes the new executables
	healthOK bool
	closeErr error
	backup   string
	jdir     string // updates folder (journal and lock)
	db       string // stands for the content of the database
	resume   bool   // the rescue is registered to run at sign-in
}

func newFakeInstall(t *testing.T) *fakeInstall {
	t.Helper()
	f := &fakeInstall{t: t, dir: t.TempDir(), writeNew: true, healthOK: true, backup: "backups/huddle-0.5.0.db",
		jdir: t.TempDir(), db: "old data"}
	for _, n := range []string{"huddle.exe", "huddlew.exe"} {
		f.write(n, "old")
	}
	return f
}

func (f *fakeInstall) write(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, name), []byte(content), 0o700); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fakeInstall) read(name string) string {
	b, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		return "<missing>"
	}
	return string(b)
}

func (f *fakeInstall) applier() *Apply {
	return &Apply{
		InstallDir: f.dir,
		Setup:      filepath.Join(f.t.TempDir(), "AgentHuddle-Setup-0.6.0.exe"),
		Version:    "0.5.0",
		Reopen:     true,
		AppArgs:    []string{"app"},
		CloseApp:   func() error { return f.closeErr },
		BackupDB:   func() (string, error) { return f.backup, nil },
		RestoreDB:  func(b string) error { f.restored, f.db = b, "old data"; return nil },
		JournalDir: f.jdir,
		SetResume:  func(on bool) error { f.resume = on; return nil },
		RestoreVersion: func(v string) error {
			f.version = v
			return nil
		},
		Run: func(ctx context.Context, exe string, args ...string) error {
			f.runs = append(f.runs, filepath.Base(exe)+" "+strings.Join(args, " "))
			if strings.Contains(filepath.Base(exe), "Setup") {
				if f.writeNew {
					f.write("huddle.exe", "new")
					f.write("huddlew.exe", "new")
				}
				return f.setupErr
			}
			if f.read(filepath.Base(exe)) == "new" {
				f.db = "migrated by new"
			}
			if !f.healthOK {
				return errors.New("exit status 1")
			}
			return nil
		},
		Launch: func(exe string, args ...string) error {
			f.launched = append(f.launched, filepath.Base(exe)+"="+f.read(filepath.Base(exe))+" "+strings.Join(args, " "))
			return nil
		},
		Logf: func(format string, args ...any) { f.log = append(f.log, format) },
	}
}

// S1: a good update closes the app, backs up, keeps the old executables as *.old, runs the Setup
// silently without letting it reopen the app, healthchecks the new version and then opens it.
func TestApplySuccess(t *testing.T) {
	f := newFakeInstall(t)
	if err := f.applier().Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.read("huddlew.exe"); got != "new" {
		t.Fatalf("huddlew.exe = %q", got)
	}
	for _, n := range []string{"huddle.exe.old", "huddlew.exe.old"} {
		if got := f.read(n); got != "old" {
			t.Fatalf("%s = %q (kept for the next start to remove)", n, got)
		}
	}
	want := []string{"AgentHuddle-Setup-0.6.0.exe /S /UPDATE /KEEPHOOKS /NORUN", "huddlew.exe --healthcheck"}
	if strings.Join(f.runs, "|") != strings.Join(want, "|") {
		t.Fatalf("runs = %q, want %q", f.runs, want)
	}
	if len(f.launched) != 1 || f.launched[0] != "huddlew.exe=new app" {
		t.Fatalf("launched = %q", f.launched)
	}
	if f.restored != "" {
		t.Fatalf("restored the database after a good update: %q", f.restored)
	}
}

// S3: an installer that fails restores the executables and the database, and the old app starts.
func TestApplySetupFailsRollsBack(t *testing.T) {
	f := newFakeInstall(t)
	f.setupErr = errors.New("exit status 2")
	err := f.applier().Do(context.Background())
	if err == nil {
		t.Fatal("a failed Setup reported success")
	}
	assertRolledBack(t, f)
	if len(f.runs) != 1 {
		t.Fatalf("healthcheck ran after a failed Setup: %q", f.runs)
	}
}

// S3: a new version whose --healthcheck exits non-zero is rolled back the same way.
func TestApplyHealthcheckFailsRollsBack(t *testing.T) {
	f := newFakeInstall(t)
	f.healthOK = false
	if err := f.applier().Do(context.Background()); err == nil {
		t.Fatal("a failed healthcheck reported success")
	}
	assertRolledBack(t, f)
}

// S3: a Setup that "succeeds" without writing the program is a failure too.
func TestApplySetupLeavesNoProgramRollsBack(t *testing.T) {
	f := newFakeInstall(t)
	f.writeNew = false
	if err := f.applier().Do(context.Background()); err == nil {
		t.Fatal("reported success with no new program in place")
	}
	assertRolledBack(t, f)
}

func assertRolledBack(t *testing.T, f *fakeInstall) {
	t.Helper()
	for _, n := range []string{"huddle.exe", "huddlew.exe"} {
		if got := f.read(n); got != "old" {
			t.Fatalf("%s = %q after rollback, want old", n, got)
		}
		if got := f.read(n + ".old"); got != "<missing>" {
			t.Fatalf("%s.old still there after rollback", n)
		}
	}
	if f.restored != f.backup {
		t.Fatalf("database restored from %q, want %q", f.restored, f.backup)
	}
	if f.version != "0.5.0" {
		t.Fatalf("installed version recorded as %q, want 0.5.0", f.version)
	}
	if len(f.launched) != 1 || f.launched[0] != "huddlew.exe=old app" {
		t.Fatalf("launched = %q, want the old app", f.launched)
	}
	if !strings.Contains(strings.Join(f.log, "\n"), "reversión") {
		t.Fatalf("rollback not logged: %q", f.log)
	}
}

// If the app cannot be closed, nothing is touched and the Setup does not run.
func TestApplyCloseFailsChangesNothing(t *testing.T) {
	f := newFakeInstall(t)
	f.closeErr = errors.New("still running")
	if err := f.applier().Do(context.Background()); err == nil {
		t.Fatal("went on with the app still open")
	}
	if len(f.runs) != 0 || f.read("huddlew.exe.old") != "<missing>" {
		t.Fatalf("runs=%q, renamed anyway", f.runs)
	}
}

// Without a database backup the update does not run (as with migrations), and the app comes back.
func TestApplyBackupFailsChangesNothing(t *testing.T) {
	f := newFakeInstall(t)
	a := f.applier()
	a.BackupDB = func() (string, error) { return "", errors.New("disk full") }
	if err := a.Do(context.Background()); err == nil {
		t.Fatal("went on without a backup")
	}
	if len(f.runs) != 0 || f.read("huddlew.exe") != "old" || f.read("huddlew.exe.old") != "<missing>" {
		t.Fatalf("runs=%q, huddlew=%q", f.runs, f.read("huddlew.exe"))
	}
	if len(f.launched) != 1 || f.launched[0] != "huddlew.exe=old app" {
		t.Fatalf("launched = %q, want the old app back", f.launched)
	}
}

// Installing on exit (no reopen): neither the new nor the old app is started.
func TestApplyWithoutReopenStartsNothing(t *testing.T) {
	f := newFakeInstall(t)
	a := f.applier()
	a.Reopen = false
	if err := a.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.launched) != 0 {
		t.Fatalf("launched = %q", f.launched)
	}
}

// A leftover *.old from an earlier update is replaced, not an error.
func TestApplyReplacesLeftoverOld(t *testing.T) {
	f := newFakeInstall(t)
	f.write("huddlew.exe.old", "older")
	if err := f.applier().Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.read("huddlew.exe.old"); got != "old" {
		t.Fatalf("huddlew.exe.old = %q", got)
	}
}

// The Setup and the healthcheck get their own time limits.
func TestApplyTimeouts(t *testing.T) {
	f := newFakeInstall(t)
	a := f.applier()
	a.HealthTimeout = 10 * time.Millisecond
	a.Run = func(ctx context.Context, exe string, args ...string) error {
		if strings.Contains(exe, "Setup") {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	if err := a.Do(context.Background()); err == nil {
		t.Fatal("a hung healthcheck reported success")
	}
	if f.read("huddlew.exe") != "old" {
		t.Fatal("not rolled back after the healthcheck timed out")
	}
}

// S1: the *.old executables of a good update are removed at the next start.
func TestCleanOld(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"huddle.exe.old", "huddlew.exe.old", "huddle.exe", "huddle.exe.failed-1"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	CleanOld(dir)
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 || ents[0].Name() != "huddle.exe" {
		t.Fatalf("left %v", ents)
	}
}
