package proc

import "testing"

func TestPickWindow(t *testing.T) {
	const (
		plan   = "PLAN_V1.md - Visual Studio Code"
		huddle = "● Claude Code - agent-huddle - Visual Studio Code"
		other  = "main.go - web - Visual Studio Code"
	)
	const dir = `C:\Users\ana\src\agent-huddle`
	for _, c := range []struct {
		name   string
		titles []string
		dir    string
		want   int
		sure   bool
	}{
		{"no window", nil, dir, -1, false},
		{"a single window is the one", []string{plan}, dir, 0, true},
		{"the last used window is another one", []string{plan, huddle}, dir, 1, true},
		{"the session's window is first", []string{huddle, plan}, dir, 0, true},
		{"the session works in a subfolder", []string{other, huddle}, dir + `\internal\proc`, 1, true},
		{"trailing separator and other case", []string{plan, huddle}, `c:\users\ana\src\Agent-Huddle\`, 1, true},
		{"slashes", []string{plan, huddle}, "/home/ana/src/agent-huddle", 1, true},
		{"only the folder is shown", []string{plan, "agent-huddle - Visual Studio Code"}, dir, 1, true},
		{"workspace file", []string{plan, "a.go - agent-huddle (Workspace) - Visual Studio Code"}, dir, 1, true},
		{"remote folder", []string{plan, "a.go - agent-huddle [WSL: Ubuntu] - Visual Studio Code"}, dir, 1, true},
		{"JetBrains", []string{"web – main.go", "agent-huddle – main.go"}, dir, 1, true},
		{"the name is only part of another one", []string{plan, "a.go - agent-huddle-old - Visual Studio Code"}, dir, 0, false},
		{"none shows the folder", []string{plan, other}, dir, 0, false},
		{"two show the same folder", []string{plan, huddle, "b.go - agent-huddle - Visual Studio Code"}, dir, 1, false},
		{"a subfolder has its own window", []string{huddle, other}, dir + `\web`, 1, false},
		{"unknown folder", []string{plan, huddle}, "", 0, false},
	} {
		if got, sure := pickWindow(c.titles, c.dir); got != c.want || sure != c.sure {
			t.Errorf("%s: window %d sure=%v, want %d %v", c.name, got, sure, c.want, c.sure)
		}
	}
}
