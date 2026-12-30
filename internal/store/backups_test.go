package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestListAndCheckBackups(t *testing.T) {
	dir := t.TempDir()
	if l, err := ListBackups(filepath.Join(dir, "none")); err != nil || len(l) != 0 {
		t.Fatalf("missing directory: %v, %v", l, err)
	}
	s := testStore(t)
	good, err := s.BackupTo(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, n := range []string{"huddle-before-restore-20260101-000000.db", "huddle-schema1-20260101-000000.db", "huddle-0.5.3-rc1.db"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("not a database"), 0o600); err != nil {
			t.Fatal(err)
		}
		old := now.Add(-time.Duration(i+1) * time.Hour)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"notes.txt", "other.db", "huddle.corrupt-20260101.db", "huddle-0.5.3.db.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l, err := ListBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	kinds := ""
	for _, b := range l {
		kinds += b.Kind + " "
	}
	if kinds != "manual restore schema update " {
		t.Errorf("kinds, newest first = %q", kinds)
	}
	if err := CheckBackup(good); err != nil {
		t.Errorf("good copy: %v", err)
	}
	if err := CheckBackup(filepath.Join(dir, "huddle-0.5.3-rc1.db")); err == nil {
		t.Error("a file that is not a database was accepted")
	}
}
