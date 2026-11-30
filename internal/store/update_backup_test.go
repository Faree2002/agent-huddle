package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func freshDB(t *testing.T, sessions int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "huddle.db")
	s, err := Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < sessions; i++ {
		addSession(t, p, i)
	}
	return p
}

func addSession(t *testing.T, path string, i int) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO projects(project_id,root,name,kind,alias,first_seen,last_seen) VALUES(?,?,?,?,?,1,1) ON CONFLICT DO NOTHING`,
		"p", "/w", "w", "dir", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(session_id,project_id,state,started_at,last_event_at) VALUES(?,?,?,1,1)`,
		"s"+string(rune('a'+i)), "p", "idle"); err != nil {
		t.Fatal(err)
	}
}

// S1: before an update the database is copied to backups\huddle-<version>.db.
func TestBackupForUpdate(t *testing.T) {
	p := freshDB(t, 2)
	dir := filepath.Join(t.TempDir(), "backups")
	got, err := BackupForUpdate(p, dir, "0.5.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "huddle-0.5.0.db"); got != want {
		t.Fatalf("backup = %q, want %q", got, want)
	}
	if n := countRows(t, got, "sessions"); n != 2 {
		t.Fatalf("backup has %d sessions, want 2", n)
	}
	// Same version again (a retried update): replaced, not failed.
	addSession(t, p, 2)
	if _, err := BackupForUpdate(p, dir, "0.5.0", nil); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, got, "sessions"); n != 3 {
		t.Fatalf("second backup has %d sessions, want 3", n)
	}
}

// No database yet (first run): nothing to back up, not an error.
func TestBackupForUpdateWithoutDatabase(t *testing.T) {
	dir := t.TempDir()
	got, err := BackupForUpdate(filepath.Join(dir, "huddle.db"), filepath.Join(dir, "backups"), "0.5.0", nil)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// S1: only the last 3 update backups are kept (by age, not by version text: 0.10.0 > 0.9.0), and
// the pre-migration copies (huddle-schema*) are never touched by this pruning.
func TestUpdateBackupsKeepLastThree(t *testing.T) {
	p := freshDB(t, 1)
	dir := filepath.Join(t.TempDir(), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(dir, "huddle-schema1-20260101-000000.db")
	if err := os.WriteFile(schema, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for i, v := range []string{"0.10.0", "0.9.0", "0.11.0"} {
		f := filepath.Join(dir, "huddle-"+v+".db")
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := old.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(f, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := BackupForUpdate(p, dir, "0.12.0", nil); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range backups(t, dir) {
		names = append(names, filepath.Base(f))
	}
	got := strings.Join(names, ",")
	if want := "huddle-0.11.0.db,huddle-0.12.0.db,huddle-0.9.0.db,huddle-schema1-20260101-000000.db"; got != want {
		t.Fatalf("backups = %s, want %s", got, want)
	}
}

// S3: restoring puts the backup in place, sets the failed database aside (never deleted) and
// leaves no -wal of the failed version to be replayed into the restored file.
func TestRestoreBackup(t *testing.T) {
	p := freshDB(t, 1)
	bdir := filepath.Join(t.TempDir(), "backups")
	b, err := BackupForUpdate(p, bdir, "0.5.0", nil)
	if err != nil {
		t.Fatal(err)
	}
	addSession(t, p, 1) // what the failed new version wrote
	if err := os.WriteFile(p+"-wal", []byte("stale wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	aside, err := RestoreBackup(p, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, p, "sessions"); n != 1 {
		t.Fatalf("restored database has %d sessions, want 1", n)
	}
	if _, err := os.Stat(p + "-wal"); err == nil {
		// Opening it read-only does not create a WAL; one left here would be the stale one.
		if bts, _ := os.ReadFile(p + "-wal"); string(bts) == "stale wal" {
			t.Fatal("the failed version's -wal was left next to the restored database")
		}
	}
	if !strings.Contains(filepath.Base(aside), ".failed-") {
		t.Fatalf("failed database set aside as %q", aside)
	}
	if _, err := os.Stat(aside); err != nil {
		t.Fatalf("failed database was not kept: %v", err)
	}
	if _, err := os.Stat(b); err != nil {
		t.Fatalf("the backup itself must stay: %v", err)
	}
}

// A missing backup restores nothing and keeps the current database.
func TestRestoreBackupMissingKeepsDatabase(t *testing.T) {
	p := freshDB(t, 1)
	if _, err := RestoreBackup(p, filepath.Join(t.TempDir(), "nope.db"), nil); err == nil {
		t.Fatal("restored from a missing backup")
	}
	if n := countRows(t, p, "sessions"); n != 1 {
		t.Fatalf("database changed: %d sessions", n)
	}
}

// S1: pruning update copies never deletes other files in backups\: manual copies
// (huddle-backup-*), copies taken before a restore (huddle-before-restore-*) or anything else
// named huddle-*.db that is not huddle-<version>.db.
func TestUpdateBackupsPruneKeepsForeignBackups(t *testing.T) {
	p := freshDB(t, 1)
	dir := filepath.Join(t.TempDir(), "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	foreign := []string{
		"huddle-backup-20261101-101010.db",
		"huddle-before-restore-20261101-101010.db",
		"huddle-mine.db",
	}
	for i, n := range append(append([]string{}, foreign...), "huddle-0.5.0.db", "huddle-0.5.1-rc1.db", "huddle-0.5.1.db") {
		f := filepath.Join(dir, n)
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		mt := old.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(f, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := BackupForUpdate(p, dir, "0.5.2", nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range foreign {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s was pruned: %v", n, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "huddle-0.5.0.db")); !os.IsNotExist(err) {
		t.Errorf("oldest update copy huddle-0.5.0.db should be pruned, stat err = %v", err)
	}
	for _, n := range []string{"huddle-0.5.1-rc1.db", "huddle-0.5.1.db", "huddle-0.5.2.db"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s missing: %v", n, err)
		}
	}
}
