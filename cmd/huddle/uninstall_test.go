package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/gemini"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

// huddle uninstall keeps its behavior: it removes the hooks (after confirmation) and the
// shortcuts, and never deletes the history or the configuration.
func TestUninstallKeepsData(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	sb.shortcuts = []string{filepath.Join(sb.root, "Desktop", "Agent Huddle.lnk")}
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "config.json"), []byte(`{"port":7357}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var err error
	out := capturePrint(t, func() { err = runUninstall([]string{"--yes"}) })
	if err != nil {
		t.Fatal(err)
	}
	if inst, _, _, _ := install.Status(sb.settings); len(inst) != 0 {
		t.Errorf("hooks still installed: %v", inst)
	}
	for _, p := range []string{cfg.DBPath(), cfg.TokenPath(), filepath.Join(cfg.DataDir, "config.json")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s must be kept: %v", p, err)
		}
	}
	want := []string{
		"Copia de seguridad: ",
		"No se borraron archivos del programa ni datos.",
		cfg.DataDir + " (historial y configuración)",
	}
	if setup.ShortcutsSupported {
		want = append(want, "Acceso directo eliminado: "+sb.shortcuts[0])
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

// Declining keeps the hooks too.
func TestUninstallDeclined(t *testing.T) {
	sb := healthySandbox(t)
	before, _ := os.ReadFile(sb.settings)
	answer("n")
	var err error
	capturePrint(t, func() { err = runUninstall(nil) })
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(sb.settings); string(before) != string(after) {
		t.Error("declined: settings.json must not change")
	}
}

// The help text says what uninstall keeps, in line with the Windows uninstaller.
func TestUsageUninstallLine(t *testing.T) {
	if !strings.Contains(usage, "huddle uninstall [--yes]                Quita los hooks y los accesos directos; conserva el historial") {
		t.Errorf("uninstall help line changed:\n%s", usage)
	}
	for _, cmd := range []string{"huddle doctor", "huddle diagnostics --export", "huddle backup", "huddle restore"} {
		if !strings.Contains(usage, cmd) {
			t.Errorf("help must list %q", cmd)
		}
	}
}

// The Windows uninstaller closes Google's session before it removes anything, and stops if it
// cannot: afterwards there would be no program left to close it.
func TestUninstallerStopsIfGoogleStaysSignedIn(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "installer", "agent-huddle.nsi"))
	if err != nil {
		t.Fatal(err)
	}
	_, s, ok := strings.Cut(string(b), `Section "Uninstall"`)
	if !ok {
		t.Fatal("no uninstall section")
	}
	if c := exitCode(&gemini.LeftoverError{Err: errors.New("x")}); c != exitGeminiLeftovers {
		t.Fatal("leftover files:", c)
	}
	if c := exitCode(gemini.UserError("x")); c != 1 {
		t.Fatal("session still open:", c)
	}
	at := 0
	for _, w := range []string{"!insertmacro CloseHuddle", " gemini-remove' $0", `${If} $0 != "0"`, fmt.Sprintf(`${AndIf} $0 != "%d"`, exitGeminiLeftovers), "IDRETRY gemini_remove", "Abort ", "Delete ", " uninstall-hooks' $0", "RMDir /r "} {
		i := strings.Index(s, w)
		if i < at {
			t.Fatalf("%q is missing or out of order", w)
		}
		at = i
	}
}
