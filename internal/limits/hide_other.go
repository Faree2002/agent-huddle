//go:build !windows

package limits

import "os/exec"

func hideWindow(*exec.Cmd) {}
