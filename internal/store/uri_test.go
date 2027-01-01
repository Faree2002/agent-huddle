package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SQLite reads the path as an address: a user folder called "50% C#" must not open another file.
func TestFolderWithSpecialCharacters(t *testing.T) {
	for _, name := range []string{"a#b", "50%20 off", "ñandú 100%"} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "huddle.db")
		s, err := Open(path, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		mustApply(t, s, ev(t, time.Now().UnixNano(), `{"session_id":"s","hook_event_name":"UserPromptSubmit","cwd":"/w","prompt":"hola"}`))
		s.Close()
		copied, err := BackupFile(path, filepath.Join(dir, "backups"))
		if err != nil {
			t.Errorf("%s: copia: %v", name, err)
			continue
		}
		if _, err := Restore(copied, path, filepath.Join(dir, "backups")); err != nil {
			t.Errorf("%s: restaurar: %v", name, err)
		}
		ro, err := OpenReadOnly(path)
		if err != nil {
			t.Errorf("%s: solo lectura: %v", name, err)
			continue
		}
		if ss, _, _, err := ro.SessionView("s"); err != nil || ss == nil {
			t.Errorf("%s: la sesión no está: %v", name, err)
		}
		ro.Close()
	}
}
