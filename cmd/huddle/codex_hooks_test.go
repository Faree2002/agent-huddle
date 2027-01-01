package main

import (
	"os"
	"path/filepath"
	"runtime"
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
	if out := cmd(false, "--provider", "codex"); !strings.Contains(out, codexHooksWhere) {
		t.Errorf("no avisa que falta aprobarlos: %s", out)
	}
	if got := capturePrint(t, func() { _ = status() }); !strings.Contains(got, "falta aprobarlos ("+codexHooksWhere) {
		t.Errorf("status:\n%s", got)
	}
	// Reinstalling elsewhere refreshes them, and removing the hooks removes them too.
	moved := filepath.Join(sb.programs, "otra", "huddlew.exe")
	out, err := captureStdout(t, func() error { return installHooks([]string{"--only-existing", "--exe", moved}, false) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, codexHooksWhere) {
		t.Errorf("no avisa que hay que aprobarlos de nuevo: %s", out)
	}
	if b, _ := os.ReadFile(codexFile); !strings.Contains(string(b), "otra") {
		t.Errorf("no se actualizó la ruta: %s", b)
	}
	cmd(true)
	if inst, _, _, _ := install.Codex.Status(codexFile); len(inst) != 0 {
		t.Errorf("quedaron hooks de Codex: %v", inst)
	}
}

// A Codex file that cannot be read never changes the result of the Claude Code command.
func TestBrokenCodexFileDoesNotAffectClaude(t *testing.T) {
	sb := newSandbox(t)
	dir := filepath.Join(sb.home, ".codex")
	file := filepath.Join(dir, "hooks.json")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	run := func(content string, remove bool, args ...string) error {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := captureStdout(t, func() error { return installHooks(append(args, "--exe", sb.hookExe), remove) })
		if b, _ := os.ReadFile(file); string(b) != content {
			t.Errorf("%v: se modificó el archivo de Codex: %s", args, b)
		}
		return err
	}
	const foreign, ours = `{"hooks":,}`, `{"hooks":, "x hook --provider codex --agent-huddle"}`
	for _, content := range []string{foreign, ours} {
		if err := run(content, false); err != nil {
			t.Errorf("install-hooks: %v", err)
		}
		if err := run(content, false, "--only-existing"); err != nil {
			t.Errorf("--only-existing: %v", err)
		}
	}
	if err := run(foreign, true); err != nil {
		t.Errorf("uninstall-hooks con un archivo ajeno: %v", err)
	}
	if err := run(ours, true); err == nil {
		t.Error("no avisa que pueden quedar hooks de Agent Huddle en Codex")
	}
	if inst, _, _, _ := install.Claude.Status(filepath.Join(sb.home, ".claude", "settings.json")); len(inst) != 0 {
		t.Errorf("quedaron hooks de Claude Code: %v", inst)
	}
}

func TestDeclinedHooksKeepTheirExitCode(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("--gui is Windows only")
	}
	newSandbox(t)
	oldConfirm, oldInfo := hookConfirm, hookInfo
	hookConfirm = func(string, string) bool { return false }
	hookInfo = func(string, string) {}
	t.Cleanup(func() { hookConfirm, hookInfo = oldConfirm, oldInfo })
	if err := installHooks([]string{"--gui", "--exe", `C:\x\huddlew.exe`}, false); exitCode(err) != exitHooksDeclined {
		t.Errorf("código %d (%v)", exitCode(err), err)
	}
}
