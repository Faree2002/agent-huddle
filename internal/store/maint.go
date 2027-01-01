package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// QuickCheck runs PRAGMA quick_check and returns its first lines joined ("ok" when healthy).
// It only reads, so it is safe on a store opened with OpenReadOnly.
func (s *Store) QuickCheck() (string, error) { return quickCheck(s.db) }

// BackupTo writes a consistent copy of the open database (WAL included) to dir as
// huddle-backup-<time>.db and returns its path. Manual backups are never pruned. It needs a
// store from Open; for a database another process has open, use BackupFile.
func (s *Store) BackupTo(dir string) (string, error) {
	return vacuumInto(s.db, dir, "huddle-backup")
}

// BackupFile is BackupTo for the database at dbPath, read through its own read-only connection
// so it works while the app is open (OpenReadOnly's query_only mode refuses VACUUM INTO).
func BackupFile(dbPath, dir string) (string, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", fileURI(dbPath)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	return vacuumInto(db, dir, "huddle-backup")
}

// RestoreResult describes a completed Restore.
type RestoreResult struct {
	// Backup is the copy of the database that was replaced ("" when there was none).
	Backup string
	// SchemaVersion of the restored file (older ones are migrated, with a backup, on next open).
	SchemaVersion int
}

// Restore replaces the database at dbPath with the copy at src. The caller must make sure no
// Agent Huddle server has the database open. Steps, each of which leaves the current database
// untouched if it fails:
//  1. src is copied with VACUUM INTO next to dbPath (this also absorbs a -wal next to src);
//  2. the copy must pass quick_check and have a schema between 1 and SchemaVersion;
//  3. the current database is copied to backupDir with VACUUM INTO; if it cannot be read
//     (corrupt), its files are moved to backupDir as they are; it is never deleted unbacked;
//  4. the copy replaces dbPath, and the old -wal/-shm are removed so they are not replayed.
func Restore(src, dbPath, backupDir string) (RestoreResult, error) {
	var res RestoreResult
	if _, err := os.Stat(src); err != nil {
		return res, fmt.Errorf("no se puede leer %s: %w", src, err)
	}
	tmp := dbPath + ".restore-tmp"
	_ = os.Remove(tmp)
	defer os.Remove(tmp)
	if err := copyDatabase(src, tmp); err != nil {
		return res, fmt.Errorf("%s no es una base de Agent Huddle legible: %w", src, err)
	}
	v, err := validateCopy(tmp)
	if err != nil {
		return res, err
	}
	res.SchemaVersion = v

	if _, err := os.Stat(dbPath); err == nil {
		if res.Backup, err = backupCurrent(dbPath, backupDir); err != nil {
			return res, fmt.Errorf("no se pudo respaldar la base actual (no se cambió nada): %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	for _, suf := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suf); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, fmt.Errorf("no se pudo quitar %s%s (¿Agent Huddle está abierto?): %w", dbPath, suf, err)
		}
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		return res, fmt.Errorf("no se pudo reemplazar la base (la copia anterior está en %s): %w", res.Backup, err)
	}
	return res, nil
}

// copyDatabase writes a consistent single-file copy of the database at src to dst.
func copyDatabase(src, dst string) error {
	db, err := sql.Open("sqlite", fileURI(src)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(`VACUUM INTO ?`, dst)
	return err
}

func validateCopy(path string) (int, error) {
	db, err := sql.Open("sqlite", fileURI(path)+"?mode=ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	if res, err := quickCheck(db); err != nil || res != "ok" {
		if err == nil {
			err = errors.New(res)
		}
		return 0, fmt.Errorf("la copia está dañada (quick_check: %v)", err)
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return 0, err
	}
	switch {
	case v < 1:
		return 0, errors.New("el archivo no es una base de Agent Huddle")
	case v > SchemaVersion:
		return 0, fmt.Errorf("la copia es de una versión más nueva de Agent Huddle (esquema %d; esta usa %d)", v, SchemaVersion)
	}
	return v, nil
}

// backupCurrent copies the database about to be replaced into backupDir. A database that cannot
// be copied is moved there instead, byte for byte, with its -wal and -shm.
func backupCurrent(dbPath, backupDir string) (string, error) {
	db, err := sql.Open("sqlite", fileURI(dbPath)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err == nil {
		var dst string
		dst, err = vacuumInto(db, backupDir, "huddle-before-restore")
		db.Close()
		if err == nil {
			return dst, nil
		}
	}
	if !isCorrupt(err) && !strings.Contains(err.Error(), "malformed") {
		return "", err
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return "", err
	}
	dst := backupName(backupDir, "huddle-before-restore")
	moved := []string{}
	for _, suf := range []string{"", "-wal", "-shm"} {
		if suf != "" {
			if _, err := os.Stat(dbPath + suf); errors.Is(err, os.ErrNotExist) {
				continue
			}
		}
		if err := os.Rename(dbPath+suf, dst+suf); err != nil {
			for i := len(moved) - 1; i >= 0; i-- {
				_ = os.Rename(dst+moved[i], dbPath+moved[i])
			}
			return "", err
		}
		moved = append(moved, suf)
	}
	return dst, nil
}
