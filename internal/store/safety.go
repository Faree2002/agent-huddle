package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// keepBackups is how many pre-migration copies are kept in the backup directory.
const keepBackups = 3

// SQLite primary result codes (the low byte of extended codes).
const (
	sqliteBusy     = 5
	sqliteLocked   = 6
	sqliteReadOnly = 8
	sqliteIOErr    = 10
	sqliteCorrupt  = 11
	sqliteFull     = 13
	sqliteCantOpen = 14
	sqliteNotADB   = 26
)

func sqliteCode(err error) (int, bool) {
	var c interface{ Code() int }
	if errors.As(err, &c) {
		return c.Code() & 0xff, true
	}
	return 0, false
}

// IsTransient reports whether err is a storage outage (disk full, I/O error, database busy or
// locked, read-only, cannot open) rather than a problem with the data being written. Callers
// retry these later instead of blaming the event.
func IsTransient(err error) bool {
	// A closed database or connection (a drain racing with shutdown) is not the event's fault.
	if errors.Is(err, sql.ErrConnDone) || (err != nil && strings.Contains(err.Error(), "sql: database is closed")) {
		return true
	}
	code, ok := sqliteCode(err)
	if !ok {
		return false
	}
	switch code {
	case sqliteBusy, sqliteLocked, sqliteReadOnly, sqliteIOErr, sqliteFull, sqliteCantOpen:
		return true
	}
	return false
}

func isCorrupt(err error) bool {
	code, ok := sqliteCode(err)
	return ok && (code == sqliteCorrupt || code == sqliteNotADB)
}

// checkOrQuarantine runs PRAGMA quick_check on an existing database. If SQLite reports it as
// corrupt, the file (and its -wal/-shm) is renamed to huddle.corrupt-<time>.db so a new one can
// be created; it is never deleted. It returns the new name, or "" when the database is fine or
// does not exist. Other errors (e.g. the file is locked) are returned unchanged.
func checkOrQuarantine(path string, logf func(string, ...any)) (string, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	// Read-only: a read-write connection that hits SQLITE_NOTADB deletes the -wal and -shm when
	// it closes, losing the last transactions before they can be quarantined.
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	result, err := quickCheck(db)
	db.Close()
	if err == nil && result == "ok" {
		return "", nil
	}
	if err != nil && !isCorrupt(err) {
		return "", err
	}
	why := result
	if err != nil {
		why = err.Error()
	}
	why = shortReason(why)
	dst, qerr := quarantine(path)
	if qerr != nil {
		return "", fmt.Errorf("la base de datos está dañada (%s) y no se pudo apartar: %w", why, qerr)
	}
	logf("base de datos dañada (%s): se movió a %s y se creó una nueva", why, dst)
	return dst, nil
}

func quickCheck(db *sql.DB) (string, error) {
	rows, err := db.Query(`PRAGMA quick_check`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return "", err
		}
		lines = append(lines, s)
		if len(lines) == 5 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return strings.Join(lines, "; "), nil
}

func quarantine(path string) (string, error) { return setAside(path, "corrupt") }

// setAside renames the database (and its -wal/-shm) to <name>.<tag>-<time>.db, all or nothing.
func setAside(path, tag string) (string, error) {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	dst := fmt.Sprintf("%s.%s-%s.db", base, tag, time.Now().Format("20060102-150405"))
	for i := 1; ; i++ {
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			break
		}
		dst = fmt.Sprintf("%s.%s-%s-%d.db", base, tag, time.Now().Format("20060102-150405"), i)
	}
	// All or nothing: a -wal left behind would be replayed into the new database.
	moved := []string{}
	undo := func() {
		for i := len(moved) - 1; i >= 0; i-- {
			_ = os.Rename(dst+moved[i], path+moved[i])
		}
	}
	for _, suf := range []string{"", "-wal", "-shm"} {
		if suf != "" {
			if _, err := os.Stat(path + suf); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if err := os.Rename(path+suf, dst+suf); err != nil {
			undo()
			return "", err
		}
		moved = append(moved, suf)
	}
	return dst, nil
}

// backupBeforeMigrate copies the database (schema v) with VACUUM INTO, a consistent snapshot
// that includes the WAL, then keeps only the newest copies.
func backupBeforeMigrate(db *sql.DB, dir string, v int, logf func(string, ...any)) error {
	dst, err := vacuumInto(db, dir, fmt.Sprintf("huddle-schema%d", v))
	if err != nil {
		return err
	}
	logf("base de datos respaldada en %s antes de actualizar el esquema %d → %d", dst, v, SchemaVersion)
	pruneBackups(dir, keepBackups)
	return nil
}

// backupName returns dir/<prefix>-<time>.db, with a counter when that name is taken.
func backupName(dir, prefix string) string {
	stamp := time.Now().Format("20060102-150405")
	dst := filepath.Join(dir, fmt.Sprintf("%s-%s.db", prefix, stamp))
	for i := 1; ; i++ {
		if _, err := os.Stat(dst); errors.Is(err, os.ErrNotExist) {
			return dst
		}
		dst = filepath.Join(dir, fmt.Sprintf("%s-%s-%d.db", prefix, stamp, i))
	}
}

// vacuumInto writes a consistent copy of db (WAL included) to dir/<prefix>-<time>.db.
func vacuumInto(db *sql.DB, dir, prefix string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := backupName(dir, prefix)
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		_ = os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// shortReason turns a quick_check report into one log line of at most 300 characters.
func shortReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// schemaBackupRe matches huddle-schema<v>-<YYYYMMDD-HHMMSS>[-<n>].db.
var schemaBackupRe = regexp.MustCompile(`^huddle-schema(\d+)-(\d{8}-\d{6})(?:-(\d+))?\.db$`)

// pruneBackups keeps the newest keep pre-migration copies plus the newest copy of each schema
// version, so a chain of migrations never removes the only copy of an older schema. Copies
// made in the same second carry a -n suffix and are newer than the one without it.
func pruneBackups(dir string, keep int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type backup struct {
		name, schema, stamp string
		n                   int
	}
	var all []backup
	for _, e := range ents {
		m := schemaBackupRe.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[3])
		all = append(all, backup{e.Name(), m[1], m[2], n})
	}
	sort.Slice(all, func(i, j int) bool { // newest first
		if all[i].stamp != all[j].stamp {
			return all[i].stamp > all[j].stamp
		}
		return all[i].n > all[j].n
	})
	seen := map[string]bool{}
	for i, b := range all {
		if i < keep || !seen[b.schema] {
			seen[b.schema] = true
			continue
		}
		_ = os.Remove(filepath.Join(dir, b.name))
	}
}
