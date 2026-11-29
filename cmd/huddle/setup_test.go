package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

// huddle setup keeps its behavior after doctor started sharing ask/stdin: it copies the program,
// registers the hooks with --yes and says how to open Huddle. --no-shortcut keeps the real
// Desktop out of the test.
func TestSetupUnchanged(t *testing.T) {
	sb := newSandbox(t)
	dir := filepath.Join(sb.root, "install")
	var err error
	out := captureStdout(t, func() {
		err = runSetup([]string{"--yes", "--no-shortcut", "--dir", dir, "--settings", sb.settings})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(setup.MainExe(dir)); err != nil {
		t.Errorf("program not copied: %v", err)
	}
	if inst, missing, _, _ := install.Status(sb.settings); len(missing) != 0 || len(inst) == 0 {
		t.Errorf("hooks: installed %v, missing %v", inst, missing)
	}
	for _, w := range []string{"1) Programa", "2) Hooks de Claude Code", "   Listo.", "\nInstalación terminada.\n"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
	if strings.Contains(out, "3) Acceso directo") {
		t.Errorf("--no-shortcut must skip the shortcuts:\n%s", out)
	}
}

// The exit status: huddle doctor fails (exit 1) while problems remain.
func TestRunDoctorFailsOnProblems(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	cfg.EnsureDirs()
	os.WriteFile(filepath.Join(cfg.SpoolDir(), "x.json"), []byte("{broken"), 0o600)
	var err error
	captureStdout(t, func() { err = runDoctor(nil) })
	if err == nil || !strings.Contains(err.Error(), "problema") {
		t.Errorf("runDoctor must return an error (exit 1) with problems, got %v", err)
	}
}

// One odd entry elsewhere in settings.json must not hide the state of Huddle's hooks.
func TestDoctorToleratesOddHookShapes(t *testing.T) {
	sb := healthySandbox(t)
	b, _ := os.ReadFile(sb.settings)
	s := strings.Replace(string(b), `"hooks": {`, `"hooks": {"Custom": "not-an-array", "Other": [{"hooks": "x"}],`, 1)
	if err := os.WriteFile(sb.settings, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n != 0 || strings.Contains(out, "no es JSON válido") {
		t.Errorf("unrelated entries must not be a problem (n=%d)\n%s", n, out)
	}
}
