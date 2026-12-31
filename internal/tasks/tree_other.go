//go:build !windows

package tasks

import (
	"os/exec"
	"syscall"
)

func hideWindow(*exec.Cmd) {}

// startTree starts cmd in its own process group, which is stopped whole.
func startTree(cmd *exec.Cmd) (end func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	kill := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = kill
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = kill() }, nil
}
