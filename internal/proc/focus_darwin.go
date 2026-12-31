//go:build darwin

package proc

import "os/exec"

// FocusSupported reports whether Focus can work on this OS.
const FocusSupported = true

// Focus brings to the front the app where the process pid runs (Terminal, iTerm, VS Code…). macOS
// shows the app, not the exact tab: choosing a tab needs a permission to control other apps.
func Focus(pid int, _ string) error {
	if Check(pid) == Gone {
		return ErrGone
	}
	app := appOf(pid, processPaths())
	if app == "" {
		return ErrNoWindow
	}
	return exec.Command("open", app).Run()
}
