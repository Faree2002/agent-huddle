//go:build !windows

package proc

import (
	"errors"
	"syscall"
)

// Check reports whether pid exists. EPERM means it exists but belongs to someone else.
func Check(pid int) Status {
	if pid <= 1 {
		return Unknown
	}
	err := syscall.Kill(pid, 0)
	switch {
	case err == nil:
		return Alive
	case errors.Is(err, syscall.ESRCH):
		return Gone
	case errors.Is(err, syscall.EPERM):
		return Alive
	default:
		return Unknown
	}
}
