package main

import (
	"bytes"
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/projects"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// markedDB creates a current-schema database at path holding one marker row.
func markedDB(t *testing.T, path, mark string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path, projects.NewResolver())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE marker(x TEXT); INSERT INTO marker VALUES (?)`, mark); err != nil {
		t.Fatal(err)
	}
}

func dbMark(t *testing.T, path string) string {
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

// S3: huddle backup leaves a copy in backups\ and says where.
func TestBackupCommand(t *testing.T) {
	sb := newSandbox(t)
	cfg := sb.cfg(t)
	markedDB(t, cfg.DBPath(), "current")
	var err error
	out := captureStdout(t, func() { err = runBackup(nil) })
	if err != nil {
		t.Fatal(err)
	}
	ents, _ := filepath.Glob(filepath.Join(cfg.BackupDir(), "huddle-backup-*.db"))
	if len(ents) != 1 {
		t.Fatalf("backups = %v", ents)
	}
	if dbMark(t, ents[0]) != "current" || !strings.Contains(out, ents[0]) {
		t.Errorf("output %q must name %s", out, ents[0])
	}
}

func TestBackupCommandWithoutDatabase(t *testing.T) {
	newSandbox(t)
	if err := runBackup(nil); err == nil || !strings.Contains(err.Error(), "no hay base") {
		t.Errorf("want a clear error, got %v", err)
	}
}

func restoreSetup(t *testing.T) (*sandbox, string, string) {
	t.Helper()
	sb := newSandbox(t)
	cfg := sb.cfg(t)
	markedDB(t, cfg.DBPath(), "current")
	src := filepath.Join(sb.root, "copia", "huddle-backup.db")
	markedDB(t, src, "restored")
	return sb, cfg.DBPath(), src
}

// S3: restore asks first, backs the current database up and replaces it.
func TestRestoreCommand(t *testing.T) {
	_, db, src := restoreSetup(t)
	before, _ := os.ReadFile(db)

	answer("n")
	var err error
	captureStdout(t, func() { err = runRestore([]string{src}) })
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(db); !bytes.Equal(before, after) {
		t.Fatal("declined: the database must not change")
	}

	answer("s")
	out := captureStdout(t, func() { err = runRestore([]string{src}) })
	if err != nil {
		t.Fatal(err)
	}
	if dbMark(t, db) != "restored" {
		t.Error("the database was not replaced")
	}
	prev, _ := filepath.Glob(filepath.Join(filepath.Dir(db), "backups", "huddle-before-restore-*.db"))
	if len(prev) != 1 || dbMark(t, prev[0]) != "current" || !strings.Contains(out, prev[0]) {
		t.Errorf("the previous database must be backed up and named: %v\n%s", prev, out)
	}
}

// --yes works before or after the file name.
func TestRestoreCommandYes(t *testing.T) {
	for _, args := range [][]string{{"--yes", "SRC"}, {"SRC", "--yes"}} {
		_, db, src := restoreSetup(t)
		for i := range args {
			if args[i] == "SRC" {
				args[i] = src
			}
		}
		var err error
		captureStdout(t, func() { err = runRestore(args) })
		if err != nil || dbMark(t, db) != "restored" {
			t.Errorf("%v: err=%v", args, err)
		}
	}
}

// S3: restore refuses while a server (Agent Huddle or anything else) holds the port.
func TestRestoreRefusesWhileRunning(t *testing.T) {
	sb, db, src := restoreSetup(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(sb.port))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	before, _ := os.ReadFile(db)
	captureStdout(t, func() { err = runRestore([]string{"--yes", src}) })
	if err == nil || !strings.Contains(err.Error(), "cerrá Agent Huddle") {
		t.Errorf("want a refusal, got %v", err)
	}
	if after, _ := os.ReadFile(db); !bytes.Equal(before, after) {
		t.Error("the database must not change")
	}
}

func TestRestoreRefusesInvalid(t *testing.T) {
	sb, db, _ := restoreSetup(t)
	bad := filepath.Join(sb.root, "x.db")
	os.WriteFile(bad, []byte("not a database, really not a database at all"), 0o600)
	before, _ := os.ReadFile(db)
	var err error
	captureStdout(t, func() { err = runRestore([]string{"--yes", bad}) })
	if err == nil {
		t.Error("an invalid file must be refused")
	}
	if after, _ := os.ReadFile(db); !bytes.Equal(before, after) {
		t.Error("the database must not change")
	}
	if err := runRestore(nil); err == nil || !strings.Contains(err.Error(), "huddle restore") {
		t.Errorf("without a file it must show the usage, got %v", err)
	}
}
