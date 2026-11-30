//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// startInstaller runs the downloaded (and verified) Setup.exe silently, keeping the user's
// choices: /KEEPHOOKS refreshes the hooks only if they are registered, never adds them. The
// installer closes this app and replaces the files; with reopen it opens the new version
// afterwards (/UPDATE). Without reopen (installing on exit) the app stays closed.
func startInstaller(path string, reopen bool) error {
	args := []string{"/S", "/KEEPHOOKS"}
	if reopen {
		args = append(args, "/UPDATE")
	}
	cmd := exec.Command(path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	return cmd.Start()
}
