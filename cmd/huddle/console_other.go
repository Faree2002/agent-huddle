//go:build !windows

package main

import "os"

// stdinIsConsole reports whether stdin is a terminal, not a pipe or a file.
func stdinIsConsole() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}
