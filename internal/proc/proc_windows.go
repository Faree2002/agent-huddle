//go:build windows

package proc

import (
	"errors"

	"golang.org/x/sys/windows"
)

const stillActive = 259

// Check opens the process with the minimum right needed and reads its exit code.
func Check(pid int) Status {
	if pid <= 0 {
		return Unknown
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			return Gone
		}
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return Alive
		}
		return Unknown
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return Unknown
	}
	if code == stillActive {
		return Alive
	}
	return Gone
}
