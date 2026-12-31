package proc

import "testing"

func TestAppOf(t *testing.T) {
	table := map[int]process{
		1:  {0, "/sbin/launchd"},
		10: {1, "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"},
		11: {10, "login"}, 12: {11, "-zsh"}, 13: {12, "claude"},
		20: {1, "/Applications/Visual Studio Code.app/Contents/MacOS/Electron"},
		21: {20, "/Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper (Plugin).app/Contents/MacOS/Code Helper (Plugin)"},
		22: {21, "node"},
		30: {1, "sshd"}, 31: {30, "claude"},
		40: {41, "a"}, 41: {40, "b"},
	}
	for pid, want := range map[int]string{
		13: "/System/Applications/Utilities/Terminal.app", 22: "/Applications/Visual Studio Code.app", 31: "", 40: "", 99: "",
	} {
		if got := appOf(pid, table); got != want {
			t.Errorf("appOf(%d) = %q, se esperaba %q", pid, got, want)
		}
	}
}
