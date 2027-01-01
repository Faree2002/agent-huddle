//go:build !windows

package gemini

import "os/exec"

func hideWindow(*exec.Cmd) {}
