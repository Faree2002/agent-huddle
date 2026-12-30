package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testExe() string {
	if runtime.GOOS == "windows" {
		return `C:\Apps\AgentHuddle\huddlew.exe`
	}
	return "/opt/huddle/huddle"
}

const codexExisting = `{
  "hooks": {
    "SessionStart": [{"matcher": "startup", "hooks": [{"type": "command", "command": "otro refresh", "timeout": 30}]}],
    "Stop": [{"hooks": [{"async": true, "type": "command", "command": "otro telemetry"}]}]
  }
}
`

type codexHook struct {
	Command string
	Async   bool
	Timeout int
	Args    []string
}

func readCodex(t *testing.T, p string) map[string][]struct{ Hooks []codexHook } {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Hooks map[string][]struct{ Hooks []codexHook }
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f.Hooks
}

func TestCodexInstallKeepsOtherHooksFirst(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hooks.json")
	if err := os.WriteFile(p, []byte(codexExisting), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Codex.Install(p, testExe(), nil, false)
	if err != nil || len(r.Added) != len(Codex.Events) || r.BackupPath == "" {
		t.Fatalf("%+v %v", r, err)
	}
	h := readCodex(t, p)
	// Codex remembers approvals by position: ours go last so the others keep theirs.
	for _, ev := range []string{"SessionStart", "Stop"} {
		if len(h[ev]) != 2 || !strings.HasPrefix(h[ev][0].Hooks[0].Command, "otro ") {
			t.Errorf("%s = %+v", ev, h[ev])
		}
	}
	for _, ev := range Codex.Events {
		g := h[ev][len(h[ev])-1].Hooks[0]
		if len(g.Args) != 0 || !strings.Contains(g.Command, "hook --provider codex "+Marker) {
			t.Errorf("%s: %+v", ev, g)
		}
		end := ev == "SessionEnd"
		if g.Async == end || strings.Contains(g.Command, "--spool-first") != end {
			t.Errorf("%s: async %v, command %q", ev, g.Async, g.Command)
		}
		if (end || ev == "Interrupt") && g.Timeout > 3 {
			t.Errorf("%s: timeout %d", ev, g.Timeout)
		}
	}
	if r, err := Codex.Install(p, testExe(), nil, false); err != nil || !r.Unchanged {
		t.Fatalf("la segunda vez cambió algo: %+v %v", r, err)
	}
	if others, _ := ForeignHooks(p); len(others) != 2 {
		t.Errorf("hooks ajenos = %v", others)
	}
	if _, err := Uninstall(p, false); err != nil {
		t.Fatal(err)
	}
	var got, want any
	b, _ := os.ReadFile(p)
	_ = json.Unmarshal(b, &got)
	_ = json.Unmarshal([]byte(codexExisting), &want)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("desinstalar no dejó todo como estaba:\n%s", b)
	}
}

func TestShellCommand(t *testing.T) {
	none := func(string) string { return "" }
	short := func(string) string { return `C:\Users\JUANPE~1\huddlew.exe` }
	for _, c := range []struct {
		goos, exe string
		short     func(string) string
		want      string // "" = error
	}{
		{"windows", `C:\Users\ana\huddlew.exe`, none, `C:\Users\ana\huddlew.exe A`},
		{"windows", `C:\Users\Iñaki\huddlew.exe`, none, `C:\Users\Iñaki\huddlew.exe A`},
		{"windows", `C:\Users\Juan Perez\huddlew.exe`, short, `C:\Users\JUANPE~1\huddlew.exe A`},
		{"windows", `C:\Users\O'Neil X\huddlew.exe`, none, `powershell -NoProfile -Command "& 'C:\Users\O''Neil X\huddlew.exe' A"`},
		{"windows", `C:\a $b\huddlew.exe`, none, ""},
		{"linux", "/opt/huddle", none, "/opt/huddle A"},
		{"darwin", "/Users/a b/it's/huddle", none, `'/Users/a b/it'\''s/huddle' A`},
	} {
		got, err := shellCommand(c.goos, c.exe, "A", c.short)
		if got != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%s %s: %q, %v; want %q", c.goos, c.exe, got, err, c.want)
		}
	}
	wrapped, _ := shellCommand("windows", `C:\a b\huddlew.exe`, "hook --provider codex "+Marker, none)
	if !isOurs(map[string]any{"command": wrapped}) {
		t.Errorf("no reconoce como propio: %s", wrapped)
	}
}

func TestCodexTrust(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hooks.json")
	if err := os.WriteFile(p, []byte(codexExisting), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Codex.Install(p, testExe(), nil, false); err != nil {
		t.Fatal(err)
	}
	if tr, err := ReadCodexTrust(p); err != nil || len(tr.Pending) != len(Codex.Events) {
		t.Fatalf("sin config.toml: %+v %v", tr, err)
	}
	var b strings.Builder
	for _, ev := range Codex.Events {
		group := 0
		if ev == "SessionStart" || ev == "Stop" {
			group = 1
		}
		fmt.Fprintf(&b, "[hooks.state.'%s:%s:%d:0']\ntrusted_hash = \"sha256:x\"\n", p, snake(ev), group)
	}
	cfg := filepath.Join(dir, "config.toml")
	write := func(s string) {
		if err := os.WriteFile(cfg, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(b.String())
	if tr, err := ReadCodexTrust(p); err != nil || len(tr.Pending)+len(tr.Off) != 0 || tr.AllOff {
		t.Errorf("todo aprobado: %+v %v", tr, err)
	}
	write("[features]\nhooks = false\n" + strings.Replace(b.String(), "trusted_hash", "enabled = false\ntrusted_hash", 1))
	if tr, _ := ReadCodexTrust(p); len(tr.Off) != 1 || !tr.AllOff {
		t.Errorf("desactivado: %+v", tr)
	}
	write("clave_privada = = secreto")
	if _, err := ReadCodexTrust(p); err == nil || strings.Contains(err.Error(), "secreto") {
		t.Errorf("error = %v", err)
	}
}
