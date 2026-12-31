package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain lets the copy that TestCommandRuns starts only repeat its arguments.
func TestMain(m *testing.M) {
	if os.Getenv("HUDDLE_COMMAND_TEST") != "" {
		os.Stdout.WriteString(strings.Join(os.Args[1:], "|"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTerminalPath(t *testing.T) {
	for _, c := range []struct {
		exe     string
		windows bool
		want    string
	}{
		{`C:\Users\ana.PC\AppData\Local\Programs\AgentHuddle\huddle.exe`, true, `C:\Users\ana.PC\AppData\Local\Programs\AgentHuddle\huddle.exe`},
		{`C:\Users\Juan Pérez\huddle.exe`, true, `cmd /c "C:\Users\Juan Pérez\huddle.exe"`},
		{`C:\Users\D'Angelo\huddle.exe`, true, `cmd /c "C:\Users\D'Angelo\huddle.exe"`},
		{"/home/ana/huddle", false, "/home/ana/huddle"},
		{"/Users/D'Angelo Ruiz/huddle", false, `'/Users/D'\''Angelo Ruiz/huddle'`},
	} {
		if got := terminalPath(c.exe, c.windows); got != c.want {
			t.Errorf("terminalPath(%q) = %s, want %s", c.exe, got, c.want)
		}
	}
}

// The command shown has to run as is in the user's terminal, whatever the folder is called.
func TestCommandRuns(t *testing.T) {
	t.Setenv("HUDDLE_COMMAND_TEST", "1")
	dir := filepath.Join(t.TempDir(), "Juan Perez")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	exe := MainExe(dir)
	if err := os.WriteFile(exe, b, 0o755); err != nil {
		t.Fatal(err)
	}
	line := Command(filepath.Join(dir, SilentExe)) + " install-hooks --provider codex"
	shells := [][]string{{"sh", "-c", line}}
	if runtime.GOOS == "windows" {
		bat := filepath.Join(t.TempDir(), "t.cmd")
		if err := os.WriteFile(bat, []byte("@"+line+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		shells = [][]string{{"cmd", "/c", bat}, {"powershell", "-NoProfile", "-Command", line}}
	}
	for _, sh := range shells {
		if out, err := exec.Command(sh[0], sh[1:]...).CombinedOutput(); err != nil || !strings.Contains(string(out), "install-hooks|--provider|codex") {
			t.Errorf("%s: %v\n%s\n%s", sh[0], err, line, out)
		}
	}

	t.Setenv("PATH", dir)
	if got := Command(exe); got != "huddle" {
		t.Errorf("in the PATH: %s", got)
	}
}
