package install

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGeminiKeepsTheUsersSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	const before = `{"theme":"x","hooks":{"BeforeTool":[{"matcher":"write_file","hooks":[{"type":"command","command":"mine.sh"}]}]}}`
	if err := os.WriteFile(p, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Gemini.Install(p, testExe(), nil, false); err != nil {
		t.Fatal(err)
	}
	if r, err := Gemini.Install(p, testExe(), nil, false); err != nil || !r.Unchanged {
		t.Errorf("repetir cambió algo: %v", err)
	}
	if inst, missing, off, err := Gemini.Status(p); err != nil || len(missing) != 0 || len(inst) != len(Gemini.Events) || off {
		t.Errorf("estado: %v %v %v %v", inst, missing, off, err)
	}
	if _, err := Gemini.Uninstall(p, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	var got, want any
	_ = json.Unmarshal(b, &got)
	_ = json.Unmarshal([]byte(before), &want)
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("no quedó como estaba: %s", b)
	}
	for _, cfg := range []string{`{"hooksConfig":{"enabled":false}}`, `{"hooksConfig":{"disabled":["agent-huddle"]}}`} {
		_ = os.WriteFile(p, []byte(cfg), 0o600)
		if _, _, off, err := Gemini.Status(p); err != nil || !off {
			t.Errorf("%s: apagado = %v, %v", cfg, off, err)
		}
	}
}

func TestCopilotUsesItsOwnFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hooks", "agent-huddle.json")
	if _, err := Copilot.Install(p, testExe(), nil, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"version": 1`) {
		t.Errorf("archivo = %s", b)
	}
	if r, err := Copilot.Install(p, testExe(), nil, false); err != nil || !r.Unchanged {
		t.Errorf("repetir cambió algo: %v", err)
	}
	if _, err := Copilot.Uninstall(p, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("quedó el archivo: %v", err)
	}
}

// Copilot blocks every tool when this hook fails, so it must end in 0 even if Huddle is gone.
func TestCopilotHookNeverFails(t *testing.T) {
	gone := "/no/existe/huddle"
	if runtime.GOOS == "windows" {
		gone = `C:\no\existe\huddle.exe`
	}
	e, err := copilotEntry(gone, "PreToolUse")
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	for _, a := range e["args"].([]any) {
		args = append(args, a.(string))
	}
	if out, err := exec.Command(e["exec"].(string), args...).Output(); err != nil || len(out) > 0 {
		t.Errorf("terminó con %v, salida %q", err, out)
	}
	if !isOurs(e) {
		t.Error("no se reconoce como propio")
	}
}
