package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"

	"github.com/Faree2002/agent-huddle/internal/providers"
)

func userVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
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

func backups(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out
}

// S2: a migration backs the database up first.
func TestMigrationBacksUpFirst(t *testing.T) {
	p := buildV1(t)
	bdir := filepath.Join(t.TempDir(), "backups")
	s, err := Open(p, nil, WithLegacyEventTypes(providers.LegacyEventTypes()), WithRecovery(bdir, nil))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	b := backups(t, bdir)
	if len(b) != 1 {
		t.Fatalf("want 1 backup, got %v", b)
	}
	if !strings.Contains(filepath.Base(b[0]), "schema1") {
		t.Errorf("backup name should say which schema it holds: %s", b[0])
	}
	if v := userVersion(t, b[0]); v != 1 {
		t.Errorf("backup user_version = %d, want 1", v)
	}
	if n := countRows(t, b[0], "events"); n != 4 {
		t.Errorf("backup has %d events, want 4", n)
	}
	// Already at the current schema: no new backup.
	s, err = Open(p, nil, WithRecovery(bdir, nil))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if b := backups(t, bdir); len(b) != 1 {
		t.Errorf("re-open made another backup: %v", b)
	}
}

// S2: a migration that fails halfway leaves the previous version and the backup.
func TestFailedMigrationKeepsPreviousVersionAndBackup(t *testing.T) {
	p := buildV1(t)
	db, _ := sql.Open("sqlite", p)
	// migrateV2 adds this column after other ALTERs: the duplicate makes it fail halfway.
	if _, err := db.Exec(`ALTER TABLE events ADD COLUMN event_type TEXT`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	bdir := filepath.Join(t.TempDir(), "backups")
	if _, err := Open(p, nil, WithRecovery(bdir, nil)); err == nil {
		t.Fatal("migration should have failed")
	}
	if v := userVersion(t, p); v != 1 {
		t.Errorf("user_version = %d after a failed migration, want 1", v)
	}
	db, _ = sql.Open("sqlite", "file:"+p+"?mode=ro")
	var cols int
	_ = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name='provider'`).Scan(&cols)
	db.Close()
	if cols != 0 {
		t.Error("the first ALTER of the failed migration was not rolled back")
	}
	if n := countRows(t, p, "events"); n != 4 {
		t.Errorf("events = %d, want 4", n)
	}
	if b := backups(t, bdir); len(b) != 1 {
		t.Errorf("want the backup to exist, got %v", b)
	}
}

// S2: only the newest backups are kept.
func TestKeepsNewestBackups(t *testing.T) {
	bdir := t.TempDir()
	for i := 0; i < 5; i++ {
		os.WriteFile(filepath.Join(bdir, fmt.Sprintf("huddle-schema1-2026010%d-000000.db", i)), []byte("x"), 0o600)
	}
	os.WriteFile(filepath.Join(bdir, "notes.txt"), []byte("x"), 0o600)
	pruneBackups(bdir, 3)
	var names []string
	for _, b := range backups(t, bdir) {
		names = append(names, filepath.Base(b))
	}
	want := "huddle-schema1-20260102-000000.db huddle-schema1-20260103-000000.db huddle-schema1-20260104-000000.db notes.txt"
	if strings.Join(names, " ") != want {
		t.Errorf("kept %v", names)
	}
}

// A8: a copy made in the same second (suffix -1) is newer than the one without suffix, and
// the newest copy of each schema survives later migrations.
func TestPruneBackupsOrderAndPerSchema(t *testing.T) {
	bdir := t.TempDir()
	for _, n := range []string{
		"huddle-schema1-20260101-000000.db",
		"huddle-schema1-20260101-000000-1.db",
		"huddle-schema2-20260102-000000.db",
		"huddle-schema2-20260102-000000-1.db",
		"huddle-schema2-20260102-000000-2.db",
		"huddle-schema3-20260103-000000.db",
	} {
		os.WriteFile(filepath.Join(bdir, n), []byte("x"), 0o600)
	}
	pruneBackups(bdir, 3)
	var names []string
	for _, b := range backups(t, bdir) {
		names = append(names, filepath.Base(b))
	}
	want := "huddle-schema1-20260101-000000-1.db huddle-schema2-20260102-000000-1.db huddle-schema2-20260102-000000-2.db huddle-schema3-20260103-000000.db"
	if strings.Join(names, " ") != want {
		t.Errorf("kept %v", names)
	}
}

// A5: the quarantine reason is one short line even when quick_check reports a lot.
func TestShortReason(t *testing.T) {
	long := strings.Repeat("Tree 2 page 102 cell 7: bad\n", 100)
	got := shortReason(long)
	if strings.ContainsAny(got, "\r\n") || len([]rune(got)) > 301 {
		t.Errorf("reason not capped to one short line: %d runes", len([]rune(got)))
	}
	if shortReason("ok then") != "ok then" {
		t.Error("short reasons must be kept as they are")
	}
}

func newStoreWithData(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "huddle.db")
	s, err := Open(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	return p
}

// S3: a corrupt database is renamed (never deleted) and a fresh one is created.
func TestCorruptDatabaseIsQuarantined(t *testing.T) {
	p := newStoreWithData(t)
	orig, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), orig...)
	copy(bad, "this is not sqlite")
	if err := os.WriteFile(p, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	var logged []string
	logf := func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	s, err := Open(p, nil, WithRecovery(filepath.Join(t.TempDir(), "b"), logf))
	if err != nil {
		t.Fatalf("a corrupt database must not stop the app: %v", err)
	}
	defer s.Close()
	if s.Recovered == "" {
		t.Fatal("Recovered should name the quarantined file")
	}
	got, err := os.ReadFile(s.Recovered)
	if err != nil || string(got) != string(bad) {
		t.Errorf("quarantined file must keep the original bytes: %v", err)
	}
	if !strings.Contains(filepath.Base(s.Recovered), "corrupt") {
		t.Errorf("quarantine name: %s", s.Recovered)
	}
	if _, err := s.Stats(); err != nil {
		t.Errorf("fresh database unusable: %v", err)
	}
	if len(logged) == 0 {
		t.Error("the quarantine must be logged")
	}
}

// S3: the -wal and -shm of a corrupt database travel with it; the check must not delete them.
func TestCorruptDatabaseKeepsItsWAL(t *testing.T) {
	p := newStoreWithData(t)
	b, _ := os.ReadFile(p)
	copy(b, "this is not sqlite")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(p+suf, []byte("pending"+suf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(p, nil, WithRecovery(filepath.Join(t.TempDir(), "b"), func(string, ...any) {}))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The -wal holds the last transactions and must keep its bytes; the -shm is an index
	// SQLite rebuilds, so it only has to travel along.
	if got, err := os.ReadFile(s.Recovered + "-wal"); err != nil || string(got) != "pending-wal" {
		t.Errorf("-wal must be moved intact next to the quarantined file: %.20q, %v", got, err)
	}
	if _, err := os.Stat(s.Recovered + "-shm"); err != nil {
		t.Errorf("-shm must be moved next to the quarantined file: %v", err)
	}
}

// S3: without WithRecovery (e.g. status) a corrupt database is reported, not moved.
func TestCorruptDatabaseUntouchedWithoutRecovery(t *testing.T) {
	p := newStoreWithData(t)
	b, _ := os.ReadFile(p)
	copy(b, "this is not sqlite")
	os.WriteFile(p, b, 0o600)
	if _, err := Open(p, nil); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(p); err != nil {
		t.Errorf("database moved without recovery: %v", err)
	}
}

// S3: a healthy database is not touched by the check.
func TestHealthyDatabaseIsNotQuarantined(t *testing.T) {
	p := newStoreWithData(t)
	s, err := Open(p, nil, WithRecovery(t.TempDir(), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Recovered != "" {
		t.Errorf("healthy database quarantined: %s", s.Recovered)
	}
}

// S4: the read-only open used by status never migrates.
func TestOpenReadOnlyDoesNotMigrate(t *testing.T) {
	p := buildV1(t)
	s, err := OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	if s.SchemaVersion() != 1 {
		t.Errorf("SchemaVersion = %d, want 1", s.SchemaVersion())
	}
	s.Close()
	if v := userVersion(t, p); v != 1 {
		t.Errorf("user_version changed to %d", v)
	}
	if b := backups(t, filepath.Join(filepath.Dir(p), "backups")); len(b) != 0 {
		t.Errorf("read-only open made backups: %v", b)
	}
}

// S4: status still shows the counts of an older database it no longer migrates.
func TestStatsOnOlderSchema(t *testing.T) {
	p := buildV1(t)
	s, err := OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats on schema 1: %v", err)
	}
	want := map[string]int64{"projects": 1, "sessions": 1, "agents": 3, "events": 4, "requests": 0, "rejects": 0}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
}

func TestOpenReadOnlyReadsCurrentSchema(t *testing.T) {
	p := newStoreWithData(t)
	s, err := OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Stats(); err != nil {
		t.Fatal(err)
	}
}

func TestIsTransient(t *testing.T) {
	if IsTransient(errors.New("plain")) {
		t.Error("a plain error is not a storage outage")
	}
	if !IsTransient(fmt.Errorf("wrap: %w", fakeSQLiteErr(13))) { // SQLITE_FULL
		t.Error("disk full is transient")
	}
	if !IsTransient(fakeSQLiteErr(5 | 1<<8)) { // extended SQLITE_BUSY
		t.Error("busy (extended code) is transient")
	}
	if IsTransient(fakeSQLiteErr(19)) { // SQLITE_CONSTRAINT
		t.Error("a constraint error belongs to the event, not the storage")
	}
	// A4: a drain racing with shutdown sees a closed database; that is not the file's fault.
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = db.Exec(`SELECT 1`)
	if err == nil || !IsTransient(fmt.Errorf("ingest: %w", err)) {
		t.Errorf("a closed database must be transient: %v", err)
	}
	if !IsTransient(fmt.Errorf("x: %w", sql.ErrConnDone)) {
		t.Error("a closed connection must be transient")
	}
}

// fakeSQLiteErr mimics the driver's *sqlite.Error (an error with a Code method).
func fakeSQLiteErr(code int) error {
	return &codeErr{code}
}

type codeErr struct{ code int }

func (e *codeErr) Error() string { return fmt.Sprintf("sqlite code %d", e.code) }
func (e *codeErr) Code() int     { return e.code }

// The real driver error must satisfy the same interface IsTransient relies on.
var _ interface{ Code() int } = (*sqlite.Error)(nil)
