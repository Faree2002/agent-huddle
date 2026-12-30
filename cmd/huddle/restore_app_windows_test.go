//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/store"
)

func TestRestoreOnExit(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	copyPath, err := store.BackupFile(cfg.DBPath(), cfg.BackupDir())
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		l, err := store.ListBackups(cfg.BackupDir())
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	unchanged := func(what string) {
		t.Helper()
		if now, _ := os.ReadFile(cfg.DBPath()); string(now) != string(before) || count() != 1 {
			t.Errorf("%s: the database or the backups changed", what)
		}
	}
	if err := restoreOnExit(cfg, copyPath, false); err == nil {
		t.Error("restored while the server could still have the database open")
	}
	unchanged("server not stopped")

	bad := filepath.Join(cfg.BackupDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restoreOnExit(cfg, bad, true); err == nil {
		t.Error("restored a damaged copy")
	}
	unchanged("damaged copy")

	if err := restoreOnExit(cfg, copyPath, true); err != nil {
		t.Fatal(err)
	}
	if count() != 2 {
		t.Error("the replaced database was not backed up")
	}
}

func TestRelaunchArgsKeepOptions(t *testing.T) {
	f, err := parseAppFlags([]string{"--lan", "--port", "18400", "--restored", "old.db", "--restore-failed", "x"})
	if err != nil {
		t.Fatal(err)
	}
	args := f.relaunchArgs(42, "huddle-backup-1.db", nil)
	if got := strings.Join(args, " "); got != "app --port 18400 --lan --wait-pid 42 --restored huddle-backup-1.db" {
		t.Errorf("args = %q", got)
	}
	again, err := parseAppFlags(f.relaunchArgs(42, "a b.db", errors.New(`no se "pudo"`))[1:])
	if err != nil || !again.lan || again.port != 18400 || again.waitPID != 42 {
		t.Errorf("round trip: %+v, %v", again, err)
	}
	if n := again.restoreNote(); n == nil || n.Name != "a b.db" || n.Error != `no se "pudo"` {
		t.Errorf("note = %+v", n)
	}
	if (appFlags{}).restoreNote() != nil {
		t.Error("a normal start must not report a restore")
	}
}

func TestOnlyOneRestoreAtATime(t *testing.T) {
	var a appRestore
	quit := make(chan struct{}, 2)
	if err := a.request("a.db", func() { quit <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	if err := a.request("b.db", func() { quit <- struct{}{} }); err == nil {
		t.Error("a second restore was accepted")
	}
	<-quit
	if a.pending() != "a.db" {
		t.Errorf("pending = %q", a.pending())
	}
}
