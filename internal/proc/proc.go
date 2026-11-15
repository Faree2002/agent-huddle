// Package proc answers one question with the operating system: is this process still running?
// Used to mark sessions whose Claude Code process disappeared without a SessionEnd event.
package proc

// Status of a process check.
type Status int

const (
	Unknown Status = iota // could not determine (no pid, permission problem…)
	Alive
	Gone
)
