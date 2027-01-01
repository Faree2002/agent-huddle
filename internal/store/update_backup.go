package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// BackupForUpdate copies the database to dir/huddle-<version>.db with VACUUM INTO before an
// update replaces the program, and keeps only the newest keepBackups of these copies (by age:
// version names do not sort as text). The database is not migrated or otherwise changed. It
// returns "" when there is no database yet. An earlier copy of the same version is replaced.
func BackupForUpdate(dbPath, dir, version string, logf func(string, ...any)) (string, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, "huddle-"+safeName(version)+".db")
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	db, err := sql.Open("sqlite", fileURI(dbPath)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	_, err = db.Exec(`VACUUM INTO ?`, tmp)
	db.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	logf("base de datos respaldada en %s antes de actualizar", dst)
	pruneUpdateBackups(dir, keepBackups)
	return dst, nil
}

// safeName keeps a version usable as part of a file name.
func safeName(v string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-', r == '+':
			return r
		}
		return '_'
	}, v)
}

// updateBackupName matches the names BackupForUpdate writes: huddle-<version>.db, where the
// version is X.Y.Z with an optional pre-release or build suffix (after safeName).
var updateBackupName = regexp.MustCompile(`^huddle-v?[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+_-]*)?\.db$`)

// isUpdateBackup matches only huddle-<version>.db. Everything else in backups\ (pre-migration
// huddle-schema* copies, manual huddle-backup-* copies, huddle-before-restore-* copies, files
// the user put there) is never pruned by an update.
func isUpdateBackup(name string) bool {
	return updateBackupName.MatchString(name)
}

// pruneUpdateBackups removes all but the newest keep update copies (by modification time).
func pruneUpdateBackups(dir string, keep int) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type backup struct {
		name string
		mod  time.Time
	}
	var list []backup
	for _, e := range ents {
		if e.IsDir() || !isUpdateBackup(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			list = append(list, backup{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].mod.Before(list[j].mod) })
	for i := 0; i < len(list)-keep; i++ {
		_ = os.Remove(filepath.Join(dir, list[i].name))
	}
}

// RestoreBackup puts backup back as the database at dbPath after a failed update. The current
// database, with its -wal and -shm so they cannot be replayed into the restored copy, is set aside
// as huddle.failed-<time>.db (never deleted); its new name is returned. Nothing may have the
// database open. If the copy fails, the set-aside files are moved back.
func RestoreBackup(dbPath, backup string, logf func(string, ...any)) (string, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if _, err := os.Stat(backup); err != nil {
		return "", err
	}
	aside := ""
	if _, err := os.Stat(dbPath); err == nil {
		if aside, err = setAside(dbPath, "failed"); err != nil {
			return "", fmt.Errorf("no se pudo apartar la base actual: %w", err)
		}
	} else {
		for _, suf := range []string{"-wal", "-shm"} {
			_ = os.Remove(dbPath + suf)
		}
	}
	if err := copyFile(backup, dbPath); err != nil {
		if aside != "" {
			for _, suf := range []string{"", "-wal", "-shm"} {
				_ = os.Rename(aside+suf, dbPath+suf)
			}
		}
		return "", err
	}
	logf("base de datos restaurada desde %s (la que falló quedó en %s)", backup, aside)
	return aside, nil
}

// copyFile writes src to dst through a temporary file, so dst is either complete or untouched.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".restore-tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
