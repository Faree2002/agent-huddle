package install

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// Windows PowerShell 5 and older Notepads save UTF-8 with a mark at the start.
func TestSettingsWithByteOrderMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	orig := []byte("\xef\xbb\xbf" + `{"model":"x"}`)
	if err := os.WriteFile(path, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, missing, _, err := Status(path); err != nil || len(missing) != len(ObservedEvents) {
		t.Errorf("estado: faltan %d, %v", len(missing), err)
	}
	res, err := Install(path, "/h/huddle", false)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(res.BackupPath); !bytes.Equal(b, orig) {
		t.Errorf("la copia no es el original: %q", b)
	}
	if b, _ := os.ReadFile(path); !bytes.HasPrefix(b, []byte("{\n  \"model\": \"x\"")) {
		t.Errorf("quedó %q", b)
	}
	if in, _, _, err := Status(path); err != nil || len(in) != len(ObservedEvents) {
		t.Errorf("estado: %d conectados, %v", len(in), err)
	}
	if _, err := ForeignHooks(path); err != nil {
		t.Error(err)
	}
}
