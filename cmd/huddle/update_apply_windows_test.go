//go:build windows

package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// TestMain lets copies of this test binary play the fake Setup.exe and the fake new huddlew.exe
// of the update-apply integration tests (S3), driven by environment variables.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch {
		case os.Args[1] == "wait-stdin":
			_, _ = os.Stdin.Read(make([]byte, 1))
			os.Exit(0)
		case os.Args[1] == "cut-update":
			os.Exit(cutUpdate(os.Args[2], os.Args[3], os.Args[4]))
		case os.Args[1] == "/S" && os.Getenv("HUDDLE_FAKE_SETUP") != "":
			os.Exit(fakeSetup())
		case os.Args[1] == "--healthcheck" && os.Getenv("HUDDLE_FAKE_HEALTH") != "":
			os.Exit(fakeHealthcheck())
		}
	}
	os.Exit(m.Run())
}

// fakeSetup installs this binary as the new huddle.exe and huddlew.exe. "fail" stops halfway
// (only huddlew.exe written) and exits 2, like an installer that breaks in the middle.
func fakeSetup() int {
	self, _ := os.Executable()
	dir := os.Getenv("HUDDLE_FAKE_INSTALL_DIR")
	if err := copyExe(self, filepath.Join(dir, "huddlew.exe")); err != nil {
		return 9
	}
	if os.Getenv("HUDDLE_FAKE_SETUP") == "fail" {
		return 2
	}
	if err := copyExe(self, filepath.Join(dir, "huddle.exe")); err != nil {
		return 9
	}
	return 0
}

// fakeHealthcheck: "fail" writes to the database (as a new version's migration would) and exits
// 1; "real" runs the real --healthcheck.
func fakeHealthcheck() int {
	if os.Getenv("HUDDLE_FAKE_HEALTH") == "real" {
		return exitCode(runHealthcheck())
	}
	cfg, _ := config.Load()
	if db, err := sql.Open("sqlite", cfg.DBPath()); err == nil {
		_, _ = db.Exec(`CREATE TABLE broken_by_new(x)`)
		db.Close()
	}
	return 1
}

type applyEnv struct {
	cfg      *config.Config
	dir      string
	setup    string
	launched []string
	log      []string
}

func newApplyEnv(t *testing.T, setupMode, healthMode string) *applyEnv {
	t.Helper()
	e := &applyEnv{cfg: testConfig(t), dir: t.TempDir()}
	t.Setenv("HUDDLE_FAKE_SETUP", setupMode)
	t.Setenv("HUDDLE_FAKE_HEALTH", healthMode)
	t.Setenv("HUDDLE_FAKE_INSTALL_DIR", e.dir)
	for _, n := range []string{"huddle.exe", "huddlew.exe"} {
		if err := os.WriteFile(filepath.Join(e.dir, n), []byte("old"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	self, _ := os.Executable()
	e.setup = filepath.Join(t.TempDir(), "AgentHuddle-Setup-9.9.9.exe")
	if err := copyExe(self, e.setup); err != nil {
		t.Fatal(err)
	}
	if err := e.cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(e.cfg.DBPath(), nil)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, err := sql.Open("sqlite", e.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO projects(project_id,root,name,kind,first_seen,last_seen) VALUES('p','/w','w','dir',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(session_id,project_id,state,started_at,last_event_at) VALUES('s1','p','idle',1,1)`); err != nil {
		t.Fatal(err)
	}
	return e
}

// isolate keeps the tests away from this user's registry.
func isolate(a *update.Apply) {
	a.RestoreVersion = nil // the real "Aplicaciones instaladas" entry
	a.SetResume = nil      // the real RunOnce entry
}

func (e *applyEnv) run(t *testing.T) error {
	t.Helper()
	a := newApply(e.cfg, e.setup, e.dir, true, func(f string, args ...any) {
		e.log = append(e.log, fmt.Sprintf(f, args...))
	})
	isolate(a)
	a.Launch = func(exe string, args ...string) error {
		b, _ := os.ReadFile(exe)
		kind := "new"
		if string(b) == "old" {
			kind = "old"
		}
		e.launched = append(e.launched, filepath.Base(exe)+"="+kind+" "+strings.Join(args, " "))
		return nil
	}
	return a.Do(context.Background())
}

func (e *applyEnv) assertRolledBack(t *testing.T) {
	t.Helper()
	for _, n := range []string{"huddle.exe", "huddlew.exe"} {
		if b, err := os.ReadFile(filepath.Join(e.dir, n)); err != nil || string(b) != "old" {
			t.Fatalf("%s not restored (%v)", n, err)
		}
		if _, err := os.Stat(filepath.Join(e.dir, n+".old")); err == nil {
			t.Fatalf("%s.old left after the rollback", n)
		}
	}
	if len(e.launched) != 1 || !strings.HasPrefix(e.launched[0], "huddlew.exe=old app") {
		t.Fatalf("launched %q, want the old app", e.launched)
	}
	if n := countTable(t, e.cfg.DBPath(), "broken_by_new"); n != 0 {
		t.Fatal("the database written by the failed version was not replaced by the backup")
	}
	if n := countRows(t, e.cfg.DBPath(), "sessions"); n != 1 {
		t.Fatalf("restored database has %d sessions, want 1", n)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.BackupDir(), "huddle-"+version+".db")); err != nil {
		t.Fatalf("no backup kept: %v", err)
	}
	if !strings.Contains(strings.Join(e.log, "\n"), "reversión") {
		t.Fatalf("rollback not logged: %q", e.log)
	}
}

func countRows(t *testing.T, path, table string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func countTable(t *testing.T, path, name string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// S3 (integration): an installer that fails on purpose → executables and database restored, and
// the old app is started.
func TestUpdateApplyFailingSetupRollsBack(t *testing.T) {
	e := newApplyEnv(t, "fail", "real")
	if err := e.run(t); err == nil {
		t.Fatal("a failing Setup reported success")
	}
	e.assertRolledBack(t)
}

// S3 (integration): a new version whose --healthcheck exits 1 → same rollback.
func TestUpdateApplyFailingHealthcheckRollsBack(t *testing.T) {
	e := newApplyEnv(t, "ok", "fail")
	if err := e.run(t); err == nil {
		t.Fatal("a failing healthcheck reported success")
	}
	e.assertRolledBack(t)
}

// S1 (integration): a good update keeps the new version (real --healthcheck), leaves the *.old for
// the next start and opens the new app.
func TestUpdateApplySuccess(t *testing.T) {
	e := newApplyEnv(t, "ok", "real")
	if err := e.run(t); err != nil {
		t.Fatalf("update failed: %v\n%s", err, strings.Join(e.log, "\n"))
	}
	for _, n := range []string{"huddle.exe", "huddlew.exe"} {
		if b, _ := os.ReadFile(filepath.Join(e.dir, n+".old")); string(b) != "old" {
			t.Fatalf("%s.old missing", n)
		}
	}
	if len(e.launched) != 1 || !strings.HasPrefix(e.launched[0], "huddlew.exe=new app") {
		t.Fatalf("launched %q, want the new app", e.launched)
	}
	if n := countRows(t, e.cfg.DBPath(), "sessions"); n != 1 {
		t.Fatalf("database has %d sessions after the update, want 1", n)
	}
}

// close-app only closes the app installed in its folder: with none running there, it does nothing
// (an Agent Huddle open from another folder, like this PC's own, is not touched).
func TestCloseAppIgnoresOtherFolders(t *testing.T) {
	if err := closeApp(t.TempDir(), 0, t.Logf); err != nil {
		t.Fatal(err)
	}
}
