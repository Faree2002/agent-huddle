package main

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// Acceptance: the diagnostics zip has no token, no prompts or events and no paths outside the
// data dir.
func TestDiagnosticsZipIsClean(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	token, err := cfg.Token(false)
	if err != nil {
		t.Fatal(err)
	}
	const prompt = "PROMPT-SECRETO-1234"
	const lanSecret = "LANSECRET-5678"
	foreign := filepath.Join(sb.home, "proyectos", "cliente", "main.go")
	if err := os.MkdirAll(cfg.LogDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	// Paths below Claude Code's folder or the program's folder may name projects too.
	devDir := filepath.Join(sb.home, "dev")
	logText := "2026/11/29 09:59:58 transcript " + filepath.Join(sb.claude, "projects", "C--x-cliente", "t.jsonl") + "\n" +
		"2026/11/29 09:59:59 abierto " + filepath.Join(devDir, "cliente", "main.go") + " con " + filepath.Join(devDir, "huddlew.exe") + "\n" +
		"2026/11/29 10:00:00 Agent Huddle escuchando (datos: " + cfg.DataDir + ")\n" +
		"2026/11/29 10:00:01 spool: no se pudo leer " + foreign + "\n" +
		"2026/11/29 10:00:02 otra ruta: D:\\trabajo\\repo\\x.txt y token " + token + "\n"
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cfg.LogDir(), "huddle.log"), logText)
	write(filepath.Join(cfg.DataDir, "config.json"), `{"port": 7357, "retention_days": 30}`)
	write(filepath.Join(cfg.DataDir, "lan-secret"), lanSecret)
	write(filepath.Join(cfg.DataDir, "lan-code"), "CODE-9999")
	write(filepath.Join(cfg.SpoolDir(), "00000000000000000001-1-0001.json"),
		`{"v":2,"provider":"claude-code","payload":{"prompt":"`+prompt+`"}}`)
	write(filepath.Join(cfg.BackupDir(), "huddle-backup-x.db"), prompt)

	out := filepath.Join(sb.root, "out", "diag.zip")
	env := sb.env(nil)
	env.hookExe = filepath.Join(devDir, "huddlew.exe") // not installed: the program's own folder
	got, err := exportDiagnostics(out, env)
	if err != nil {
		t.Fatal(err)
	}
	if got != out {
		t.Errorf("path = %q, want %q", got, out)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	files := map[string]string{}
	for _, f := range zr.File {
		names = append(names, f.Name)
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = string(b)
	}
	sort.Strings(names)
	want := []string{"config.json", "doctor.txt", "info.txt", "logs/huddle.log"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("entries = %v, want %v", names, want)
	}
	drive := regexp.MustCompile(`(?i)\b[a-z]:[\\/]`)
	for name, body := range files {
		for _, bad := range []string{token, prompt, lanSecret, "CODE-9999", sb.root, filepath.ToSlash(sb.root), sb.home, "cliente", "trabajo"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s contains %q", name, bad)
			}
		}
		if drive.MatchString(body) {
			t.Errorf("%s contains an absolute path:\n%s", name, body)
		}
	}
	if !strings.Contains(files["doctor.txt"], "Revisión:") || !strings.Contains(files["doctor.txt"], "Agent Huddle "+version) {
		t.Errorf("doctor.txt must hold the doctor report:\n%s", files["doctor.txt"])
	}
	if !strings.Contains(files["info.txt"], version) {
		t.Errorf("info.txt must say the version:\n%s", files["info.txt"])
	}
	// Windows only: on Unix a path can hold spaces with no drive letter to split on, so the rest of
	// the line is redacted as one <ruta> (more than needed, never less).
	if runtime.GOOS == "windows" && !strings.Contains(files["logs/huddle.log"], `<programa>`+string(filepath.Separator)+`huddlew.exe`) {
		t.Errorf("a file directly in the program folder keeps its name:\n%s", files["logs/huddle.log"])
	}
	if !strings.Contains(files["logs/huddle.log"], `%LOCALAPPDATA%\AgentHuddle`) {
		t.Errorf("paths inside the data dir stay readable:\n%s", files["logs/huddle.log"])
	}
	// Building the zip changes nothing else: the spool file is still there.
	if _, err := os.Stat(filepath.Join(cfg.SpoolDir(), "00000000000000000001-1-0001.json")); err != nil {
		t.Errorf("diagnostics must not touch the spool: %v", err)
	}
}

// S2: a path with spaces outside the data dir is hidden whole, not only up to the first space.
func TestDiagnosticsSanitizerPathsWithSpaces(t *testing.T) {
	sb := healthySandbox(t)
	clean := newSanitizer(sb.cfg(t), sb.env(nil))
	for _, in := range []string{
		`[!!] Hooks: el programa que ejecutan no existe: D:\My Tools\old huddle\huddlew.exe`,
		`spool: no se pudo leer D:\My Projects\acme-secret\main.go`,
		`abierto C:/Users/Alice Smith/Projects/x.go`,
		`ruta "E:\Program Files (x86)\Cliente Secreto\app.exe" ok`,
	} {
		got := clean(in)
		for _, leak := range []string{"Tools", "acme-secret", "Smith", "Projects", "Cliente Secreto", "huddle\\huddlew"} {
			if strings.Contains(got, leak) {
				t.Errorf("%q leaks %q: %q", in, leak, got)
			}
		}
		if !strings.Contains(got, "<ruta>") {
			t.Errorf("%q not redacted: %q", in, got)
		}
	}
}

func TestDiagnosticsRequiresExport(t *testing.T) {
	newSandbox(t)
	if err := runDiagnostics(nil); err == nil || !strings.Contains(err.Error(), "--export") {
		t.Errorf("without --export it must explain the flag, got %v", err)
	}
}
