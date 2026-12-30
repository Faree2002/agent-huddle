package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/projects"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// Pins the output of `huddle status` so doctor's refactor cannot change it.
func TestStatusOutputUnchanged(t *testing.T) {
	sb := newSandbox(t)
	if _, err := install.Install(sb.settings, sb.hookExe, false); err != nil {
		t.Fatal(err)
	}
	cfg := sb.cfg(t)
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.json", "b.json", "c.json.tmp"} {
		if err := os.WriteFile(filepath.Join(cfg.SpoolDir(), n), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(cfg.DBPath(), projects.NewResolver())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	var got string
	var runErr error
	got = capturePrint(t, func() { runErr = status() })
	if runErr != nil {
		t.Fatalf("status: %v", runErr)
	}
	want := fmt.Sprintf(`Agent Huddle %s
Datos: %s
Proveedores: Claude Code, Codex, GitHub Copilot CLI, Gemini CLI
Servidor: NO responde en 127.0.0.1:%d (los eventos se acumulan en el spool)
Hooks: instalados en %s (%d eventos)
Spool: 2 eventos pendientes de ingesta
Base de datos: 0 proyectos, 0 sesiones, 0 agentes, 0 eventos
`, version, sb.data, sb.port, sb.settings, len(install.ObservedEvents))
	if got != want {
		t.Errorf("status output changed\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestStatusDisabledHooksWarning(t *testing.T) {
	sb := newSandbox(t)
	if err := os.WriteFile(sb.settings, []byte(`{"disableAllHooks": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := capturePrint(t, func() { _ = status() })
	for _, w := range []string{
		"Hooks: NO instalados. Ejecutá: huddle install-hooks\n",
		"ATENCIÓN: disableAllHooks=true en settings.json; Claude Code no ejecutará ningún hook.\n",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
	if strings.Contains(got, "Spool:") || strings.Contains(got, "Base de datos:") {
		t.Errorf("no spool dir and no database: those lines must not appear:\n%s", got)
	}
}
