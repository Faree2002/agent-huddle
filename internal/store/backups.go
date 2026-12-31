package store

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

// BackupInfo is one copy in the backup directory.
type BackupInfo struct {
	Name string `json:"name"`
	// Kind: manual, restore (made before a restore), schema (before a migration) or update.
	Kind string `json:"kind"`
	Time int64  `json:"time"` // modification time, Unix nanoseconds
	Size int64  `json:"size"`
}

var backupKinds = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`^huddle-backup-\d{8}-\d{6}(-\d+)?\.db$`), "manual"},
	{regexp.MustCompile(`^huddle-before-restore-\d{8}-\d{6}(-\d+)?\.db$`), "restore"},
	{schemaBackupRe, "schema"},
	{regexp.MustCompile(`^huddle-\d+\.\d+\.\d+[0-9A-Za-z.+_-]*\.db$`), "update"},
}

// ListBackups returns the copies Agent Huddle made in dir, newest first. Other files are left out.
func ListBackups(dir string) ([]BackupInfo, error) {
	out := []BackupInfo{}
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		for _, k := range backupKinds {
			if !k.re.MatchString(e.Name()) {
				continue
			}
			if fi, err := e.Info(); err == nil {
				out = append(out, BackupInfo{e.Name(), k.kind, fi.ModTime().UnixNano(), fi.Size()})
			}
			break
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out, nil
}

// CheckBackup tells whether Restore would accept the copy at path, without changing anything.
func CheckBackup(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	_, err := validateCopy(filepath.Clean(path))
	return err
}
