//go:build darwin

package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAppIsBuiltSignedAndRemoved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	exe := filepath.Join(home, `it's "a" test`, "huddle")
	for range 2 { // installing again replaces it
		paths, err := CreateShortcuts(exe, "app", home)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("codesign", "--verify", "--strict", paths[0]).CombinedOutput(); err != nil {
			t.Errorf("firma: %v %s", err, out)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(home, "Applications")); len(ents) != 1 {
		t.Errorf("quedaron archivos temporales: %v", ents)
	}
	if removed, err := RemoveShortcuts(); err != nil || len(removed) != 1 {
		t.Errorf("quitar = %v, %v", removed, err)
	}
	other := filepath.Join(home, "Applications", ShortcutName+".app")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateShortcuts(exe, "app", home); err == nil {
		t.Error("pisó un programa ajeno")
	}
	if removed, _ := RemoveShortcuts(); len(removed) != 0 {
		t.Error("borró un programa ajeno")
	}
}
