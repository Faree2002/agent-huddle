package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cut is what the tests panic with to stop an update exactly where a power cut would.
type cut struct{ at string }

// cutAt runs f and stops it at the n-th step (1-based). It returns the name of the step, or ""
// when f finished before reaching it.
func cutAt(t *testing.T, a *Apply, n int, f func(*Apply)) (at string) {
	t.Helper()
	count := 0
	a.Step = func(name string) {
		if count++; count == n {
			panic(cut{name})
		}
	}
	defer func() {
		a.Step = nil
		if r := recover(); r != nil {
			c, ok := r.(cut)
			if !ok {
				panic(r)
			}
			at = c.at
		}
	}()
	f(a)
	return ""
}

// checkUsable: after a rescue the install is whole and of one version, the journal is gone, and the
// database was restored if and only if the new version may have touched it.
func (f *fakeInstall) checkUsable(at string) {
	f.t.Helper()
	a, b := f.read("huddle.exe"), f.read("huddlew.exe")
	if a != b || (a != "old" && a != "new") {
		f.t.Fatalf("cut at %q: huddle.exe=%q huddlew.exe=%q", at, a, b)
	}
	if Pending(f.jdir) {
		f.t.Fatalf("cut at %q: still pending after the rescue", at)
	}
	if a == "old" && f.db != "old data" {
		f.t.Fatalf("cut at %q: old version with database %q", at, f.db)
	}
	if a == "old" && (f.read("huddle.exe.old") != "<missing>" || f.read("huddlew.exe.old") != "<missing>") {
		f.t.Fatalf("cut at %q: *.old left after going back", at)
	}
	if f.resume {
		f.t.Fatalf("cut at %q: the rescue is still registered to run at sign-in", at)
	}
}

// A cut before or after any step, including between the two renames, is repaired by the rescue.
func TestCutAtEveryStepIsRecovered(t *testing.T) {
	seen := map[string]bool{}
	for n := 1; ; n++ {
		f := newFakeInstall(t)
		at := cutAt(t, f.applier(), n, func(a *Apply) { _ = a.Do(context.Background()) })
		if at == "" {
			break
		}
		seen[at] = true
		if f.read("huddlew.exe") != f.read("huddle.exe") && !Pending(f.jdir) {
			t.Fatalf("cut at %q: broken install with no journal", at)
		}
		if Pending(f.jdir) && !f.resume {
			t.Fatalf("cut at %q: nothing would run the rescue at sign-in", at)
		}
		if _, err := f.applier().Recover(context.Background()); err != nil {
			t.Fatalf("cut at %q: rescue: %v", at, err)
		}
		f.resume = f.resume && Pending(f.jdir) // Windows drops a RunOnce entry once it ran
		f.checkUsable(at)
	}
	for _, want := range []string{"rename huddle.exe", "renamed huddle.exe", "rename huddlew.exe", "renamed huddlew.exe",
		"setup", "setup done", "healthcheck", "healthcheck done", "confirm", "confirmed"} {
		if !seen[want] {
			t.Errorf("no cut was tried at %q (tried %v)", want, seen)
		}
	}
}

// Cutting the rescue itself anywhere and running it again gives the same result.
func TestCutRescueIsRepeatable(t *testing.T) {
	tried := 0
	for _, start := range []string{"renamed huddle.exe", "setup done", "healthcheck done"} {
		for n := 1; ; n++ {
			f := newFakeInstall(t)
			f.cutUpdate(start)
			at := cutAt(t, f.applier(), n, func(a *Apply) { _, _ = a.Recover(context.Background()) })
			if at == "" {
				break
			}
			tried++
			if _, err := f.applier().Recover(context.Background()); err != nil {
				t.Fatalf("%s, rescue cut at %q: %v", start, at, err)
			}
			f.resume = f.resume && Pending(f.jdir)
			f.checkUsable(start + " / " + at)
			if got := f.read("huddlew.exe"); got != "old" {
				t.Fatalf("%s, rescue cut at %q: huddlew.exe = %q, want old", start, at, got)
			}
		}
	}
	if tried < 10 {
		t.Fatalf("only %d cuts tried", tried)
	}
}

// cutUpdate leaves the install as a cut at the named step does.
func (f *fakeInstall) cutUpdate(at string) {
	f.t.Helper()
	a := f.applier()
	a.Step = func(name string) {
		if name == at {
			panic(cut{name})
		}
	}
	defer func() {
		if r := recover(); r == nil {
			f.t.Fatalf("the update never reached %q", at)
		}
	}()
	_ = a.Do(context.Background())
}

// The rescue checks that the old version works, records its version and opens it.
func TestRecoverReopensOldVersion(t *testing.T) {
	f := newFakeInstall(t)
	f.cutUpdate("setup done")
	f.runs = nil
	res, err := f.applier().Recover(context.Background())
	if err != nil || !res.RolledBack || res.Version != "0.5.0" {
		t.Fatalf("result %+v, %v", res, err)
	}
	if strings.Join(f.runs, "|") != "huddlew.exe --healthcheck" || f.version != "0.5.0" {
		t.Fatalf("runs=%q version=%q", f.runs, f.version)
	}
	if len(f.launched) != 1 || f.launched[0] != "huddlew.exe=old app" {
		t.Fatalf("launched = %q", f.launched)
	}
}

// With nothing to undo no file changes, but an app that closed itself to ask for the rescue is
// opened again.
func TestRecoverWithNothingPending(t *testing.T) {
	f := newFakeInstall(t)
	f.write("huddle.exe.old", "older") // left by a manual install: not an interrupted update
	res, err := f.applier().Recover(context.Background())
	if err != nil || res.RolledBack || f.read("huddle.exe") != "old" || len(f.launched) != 1 {
		t.Fatalf("%+v %v huddle.exe=%q launched=%q", res, err, f.read("huddle.exe"), f.launched)
	}
}

// A *.old left by an earlier update must never be taken for the version being replaced.
func TestStaleOldIsNotRestored(t *testing.T) {
	for n := 1; ; n++ {
		f := newFakeInstall(t)
		f.write("huddle.exe.old", "ancient")
		f.write("huddlew.exe.old", "ancient")
		at := cutAt(t, f.applier(), n, func(a *Apply) { _ = a.Do(context.Background()) })
		if at == "" {
			break
		}
		if _, err := f.applier().Recover(context.Background()); err != nil {
			t.Fatal(err)
		}
		if f.read("huddle.exe") == "ancient" || f.read("huddlew.exe") == "ancient" {
			t.Fatalf("cut at %q: restored a stale *.old", at)
		}
	}
}

// Another installation took over after the cut (no *.old left): its history must not be replaced
// with the backup of the interrupted update.
func TestRecoverKeepsDatabaseOfLaterInstall(t *testing.T) {
	f := newFakeInstall(t)
	f.cutUpdate("setup done")
	f.db = "newer data"
	_ = os.Remove(filepath.Join(f.dir, "huddle.exe.old"))
	_ = os.Remove(filepath.Join(f.dir, "huddlew.exe.old"))
	res, err := f.applier().Recover(context.Background())
	if len(f.launched) != 1 {
		t.Fatalf("the app that asked for the rescue was not opened again: %q", f.launched)
	}
	if err != nil || res.RolledBack || f.db != "newer data" || f.read("huddlew.exe") != "new" || Pending(f.jdir) {
		t.Fatalf("%+v %v db=%q exe=%q pending=%v", res, err, f.db, f.read("huddlew.exe"), Pending(f.jdir))
	}
}

// If the database cannot be put back (still open elsewhere), the rescue stays pending and works
// when it is run again; the app is not opened meanwhile.
func TestRecoverRetriesWhenDatabaseIsBusy(t *testing.T) {
	f := newFakeInstall(t)
	f.cutUpdate("healthcheck done")
	a := f.applier()
	a.RestoreDB = func(string) error { return errors.New("in use") }
	if _, err := a.Recover(context.Background()); err == nil {
		t.Fatal("reported success")
	}
	if !Pending(f.jdir) || len(f.launched) != 0 {
		t.Fatalf("pending=%v launched=%q", Pending(f.jdir), f.launched)
	}
	if _, err := f.applier().Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.resume = false
	f.checkUsable("busy database")
}

// The same when the update rolls back by itself: an incomplete rollback stays pending.
func TestIncompleteRollbackStaysPending(t *testing.T) {
	f := newFakeInstall(t)
	f.healthOK = false
	a := f.applier()
	a.RestoreDB = func(string) error { return errors.New("in use") }
	err := a.Do(context.Background())
	if !errors.Is(err, ErrIncomplete) || !Pending(f.jdir) || len(f.launched) != 0 {
		t.Fatalf("err=%v pending=%v launched=%q", err, Pending(f.jdir), f.launched)
	}
}

// An unreadable journal still gives the executables back, without guessing about the database.
func TestRecoverDamagedJournal(t *testing.T) {
	f := newFakeInstall(t)
	f.cutUpdate("renamed huddle.exe")
	if err := os.WriteFile(filepath.Join(f.jdir, JournalName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.applier().Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.read("huddle.exe") != "old" || f.restored != "" || Pending(f.jdir) {
		t.Fatalf("huddle.exe=%q restored=%q", f.read("huddle.exe"), f.restored)
	}
}

// While an update runs, a second one or a rescue stays out; the lock is free before the app is
// opened (the app checks it when it starts).
func TestLockWhileUpdating(t *testing.T) {
	f := newFakeInstall(t)
	a := f.applier()
	run := a.Run
	a.Run = func(ctx context.Context, exe string, args ...string) error {
		if _, err := Lock(f.jdir, 0); !errors.Is(err, ErrLocked) {
			t.Errorf("lock during the update: %v", err)
		}
		other := f.applier()
		other.LockWait = 1
		if _, err := other.Recover(ctx); !errors.Is(err, ErrLocked) {
			t.Errorf("rescue during the update: %v", err)
		}
		return run(ctx, exe, args...)
	}
	launch := a.Launch
	a.Launch = func(exe string, args ...string) error {
		unlock, err := Lock(f.jdir, 0)
		if err != nil {
			t.Errorf("lock still held when the app opens: %v", err)
		} else {
			unlock()
		}
		return launch(exe, args...)
	}
	if err := a.Do(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(f.launched) != 1 {
		t.Fatalf("launched = %q", f.launched)
	}
}
