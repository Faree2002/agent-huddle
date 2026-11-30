package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Doctor: QuickCheck reports "ok" on a healthy database opened read-only, without writing it.
func TestQuickCheckReadOnly(t *testing.T) {
	p := newStoreWithData(t)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.QuickCheck()
	s.Close()
	if err != nil || got != "ok" {
		t.Fatalf("QuickCheck = %q, %v; want ok", got, err)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Error("QuickCheck must not modify the database")
	}
}

// marked creates a current-schema database holding one marker row, to tell copies apart.
func marked(t *testing.T, dir, mark string) string {
	t.Helper()
	p := filepath.Join(dir, "huddle.db")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TABLE marker(x TEXT); INSERT INTO marker VALUES (?)`, mark); err != nil {
		t.Fatal(err)
	}
	s.Close()
	return p
}

func markOf(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var m string
	if err := db.QueryRow(`SELECT x FROM marker`).Scan(&m); err != nil {
		t.Fatalf("marker in %s: %v", path, err)
	}
	return m
}

// S3: huddle backup copies the database with VACUUM INTO through a read-only connection, under a
// name the pre-migration pruning never deletes.
func TestBackupToReadOnly(t *testing.T) {
	p := marked(t, t.TempDir(), "A")
	before, _ := os.ReadFile(p)
	dir := filepath.Join(t.TempDir(), "backups")
	dst, err := BackupFile(p, dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dst) != dir || !strings.HasPrefix(filepath.Base(dst), "huddle-backup-") {
		t.Errorf("backup path = %s", dst)
	}
	if got := markOf(t, dst); got != "A" {
		t.Errorf("backup holds %q, want A", got)
	}
	if after, _ := os.ReadFile(p); string(before) != string(after) {
		t.Error("backup must not modify the database")
	}
	for i := 0; i < keepBackups+2; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("huddle-schema1-2020010%d-000000.db", i)), nil, 0o600)
	}
	pruneBackups(dir, keepBackups)
	if _, err := os.Stat(dst); err != nil {
		t.Errorf("pruning pre-migration copies must keep manual backups: %v", err)
	}
}

// The server's own (read-write) store can back up too: that is the UI button.
func TestBackupToReadWrite(t *testing.T) {
	data := t.TempDir()
	p := marked(t, data, "B")
	s, err := Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	dst, err := s.BackupTo(filepath.Join(data, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if got := markOf(t, dst); got != "B" {
		t.Errorf("backup holds %q", got)
	}
}

// S3: restore validates the file, backs the current database up first and replaces it.
func TestRestoreReplacesAfterBackup(t *testing.T) {
	data := t.TempDir()
	cur := marked(t, data, "current")
	os.WriteFile(cur+"-wal", []byte("stale"), 0o600)
	os.WriteFile(cur+"-shm", []byte("stale"), 0o600)
	src := marked(t, t.TempDir(), "restored")
	backups := filepath.Join(data, "backups")

	res, err := Restore(src, cur, backups)
	if err != nil {
		t.Fatal(err)
	}
	if got := markOf(t, cur); got != "restored" {
		t.Errorf("database holds %q after restore", got)
	}
	if res.Backup == "" || filepath.Dir(res.Backup) != backups {
		t.Fatalf("backup of the replaced database = %q", res.Backup)
	}
	if got := markOf(t, res.Backup); got != "current" {
		t.Errorf("backup holds %q, want the previous database", got)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if b, err := os.ReadFile(cur + suf); err == nil && string(b) == "stale" {
			t.Errorf("the old %s must not stay next to the restored database", suf)
		}
	}
	if res.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %d", res.SchemaVersion)
	}
	if left, _ := filepath.Glob(filepath.Join(data, "*restore*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// S3: restoring when there is no database yet just puts the file in place.
func TestRestoreWithoutCurrent(t *testing.T) {
	data := t.TempDir()
	src := marked(t, t.TempDir(), "restored")
	res, err := Restore(src, filepath.Join(data, "huddle.db"), filepath.Join(data, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup != "" {
		t.Errorf("nothing to back up, got %q", res.Backup)
	}
	if got := markOf(t, filepath.Join(data, "huddle.db")); got != "restored" {
		t.Errorf("database holds %q", got)
	}
}

// S3: an invalid file is refused and the current database is left exactly as it was.
func TestRestoreRefusesInvalidFiles(t *testing.T) {
	newer := marked(t, t.TempDir(), "x")
	func() {
		db, _ := sql.Open("sqlite", "file:"+newer)
		defer db.Close()
		if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, SchemaVersion+1)); err != nil {
			t.Fatal(err)
		}
	}()
	empty := filepath.Join(t.TempDir(), "empty.db")
	func() {
		db, _ := sql.Open("sqlite", "file:"+empty)
		defer db.Close()
		if _, err := db.Exec(`CREATE TABLE t(x)`); err != nil {
			t.Fatal(err)
		}
	}()
	garbage := filepath.Join(t.TempDir(), "garbage.db")
	os.WriteFile(garbage, []byte("this is not a database at all, not even close......"), 0o600)
	corrupt := marked(t, t.TempDir(), "x")
	b, _ := os.ReadFile(corrupt)
	copy(b, "this is not sqlite")
	os.WriteFile(corrupt, b, 0o600)

	cases := map[string]string{"newer schema": newer, "not huddle": empty, "garbage": garbage,
		"corrupt": corrupt, "missing": filepath.Join(t.TempDir(), "nope.db")}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			data := t.TempDir()
			cur := marked(t, data, "current")
			before, _ := os.ReadFile(cur)
			if _, err := Restore(src, cur, filepath.Join(data, "backups")); err == nil {
				t.Fatal("restore must refuse this file")
			}
			if after, _ := os.ReadFile(cur); string(before) != string(after) {
				t.Error("the current database must not change")
			}
			if left, _ := filepath.Glob(filepath.Join(data, "*restore*")); len(left) > 0 {
				t.Errorf("temporary files left: %v", left)
			}
		})
	}
}

// S3: a current database that cannot be copied (corrupt) is moved aside intact, never deleted.
func TestRestoreKeepsCorruptCurrent(t *testing.T) {
	data := t.TempDir()
	cur := marked(t, data, "current")
	b, _ := os.ReadFile(cur)
	copy(b, "this is not sqlite")
	os.WriteFile(cur, b, 0o600)
	src := marked(t, t.TempDir(), "restored")

	res, err := Restore(src, cur, filepath.Join(data, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(res.Backup); err != nil || string(got) != string(b) {
		t.Errorf("the corrupt database must be kept byte for byte at %s: %v", res.Backup, err)
	}
	if got := markOf(t, cur); got != "restored" {
		t.Errorf("database holds %q", got)
	}
}
