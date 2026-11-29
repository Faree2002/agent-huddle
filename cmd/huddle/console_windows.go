package main

import "golang.org/x/sys/windows"

// stdinIsConsole reports whether stdin is an interactive console (a person double-clicked
// huddle.exe or ran it in a terminal), not a pipe or a file.
func stdinIsConsole() bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Stdin, &mode) == nil
}
