package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
)

func TestCodexHooksAreOptIn(t *testing.T) {
	sb := newSandbox(t)
	codexFile := filepath.Join(sb.home, ".codex", "hooks.json")
	cmd := func(remove bool, args ...string) string {
		t.Helper()
		out, err := captureStdout(t, func() error { return installHooks(append(args, "--exe", sb.hookExe), remove) })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	cmd(false)
	cmd(false, "--only-existing")
	if _, err := os.Stat(codexFile); !os.IsNotExist(err) {
		t.Fatalf("se tocó Codex sin pedirlo: %v", err)
	}
	if out := cmd(false, "--provider", "codex"); !strings.Contains(out, "/hooks") {
		t.Errorf("no avisa que falta aprobarlos: %s", out)
	}
	if got := capturePrint(t, func() { _ = status() }); !strings.Contains(got, "falta aprobarlos") {
		t.Errorf("status:\n%s", got)
	}
	// Reinstalling elsewhere refreshes them, and removing the hooks removes them too.
	moved := filepath.Join(sb.programs, "otra", "huddlew.exe")
	if _, err := captureStdout(t, func() error { return installHooks([]string{"--only-existing", "--exe", moved}, false) }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(codexFile); !strings.Contains(string(b), "otra") {
		t.Errorf("no se actualizó la ruta: %s", b)
	}
	cmd(true)
	if inst, _, _, _ := install.Codex.Status(codexFile); len(inst) != 0 {
		t.Errorf("quedaron hooks de Codex: %v", inst)
	}
}
