package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/store"
)

// "--healthcheck" opens the database, migrates it to the current schema, answers /api/health on
// its own free port and succeeds, without touching the spool (a rollback would lose those events).
func TestHealthcheckMigratesAndAnswersHealth(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	spool := filepath.Join(home, "spool")
	if err := os.MkdirAll(spool, 0o700); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(spool, "pending.json")
	if err := os.WriteFile(pending, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := runHealthcheck(); err != nil {
		t.Fatalf("healthcheck: %v", err)
	}

	db, err := sql.Open("sqlite", filepath.Join(home, "huddle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != store.SchemaVersion {
		t.Fatalf("user_version = %d (%v), want %d", v, err, store.SchemaVersion)
	}
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("the healthcheck drained the spool: %v", err)
	}
}

// The health answer must come from Agent Huddle: another program on the port does not count.
func TestCheckHealthRejectsAnotherApp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"app":"something-else"}`))
	}))
	defer srv.Close()
	if err := checkHealth(srv.URL); err == nil {
		t.Fatal("accepted a health answer from another app")
	}
}

// A database written by a newer version cannot be opened: the healthcheck fails (non-zero exit).
func TestHealthcheckFailsOnNewerSchema(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	db, err := sql.Open("sqlite", filepath.Join(home, "huddle.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := runHealthcheck(); err == nil {
		t.Fatal("healthcheck passed with a database from a newer version")
	}
}
