package proc

import (
	"os"
	"testing"
)

func TestAncestorSkipsTheShell(t *testing.T) {
	table := map[int]process{
		50: {40, "huddlew.exe"}, 40: {30, "pwsh.exe"}, 30: {20, "Codex.exe"}, 20: {10, "WindowsTerminal.exe"},
		60: {61, "huddlew.exe"}, // the shell already exited
		70: {71, "a"}, 71: {70, "b"},
	}
	for _, c := range []struct {
		pid, want int
	}{{50, 30}, {60, 0}, {70, 0}, {20, 0}} {
		if got := ancestorOf(c.pid, "codex", table); got != c.want {
			t.Errorf("ancestorOf(%d) = %d, want %d", c.pid, got, c.want)
		}
	}
}

func TestProcessTableKnowsThisProcess(t *testing.T) {
	if p := processTable()[os.Getpid()]; p.parent != os.Getppid() || p.name == "" {
		t.Errorf("este proceso = %+v, padre real %d", p, os.Getppid())
	}
}
