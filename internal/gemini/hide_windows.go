//go:build windows

package gemini

import (
	"os/exec"
	"syscall"
)

// hideWindow prevents a console window from flashing when the tool runs.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
