package proc

import "time"

// clockSlack covers the clock being set after the process started.
const clockSlack = 2 * time.Minute

// StartedAfter reports whether the process that has pid now started clearly after t: the one that
// had it at t is gone and the system gave its number to another. False when it cannot be told.
func StartedAfter(pid int, t time.Time) bool {
	if pid <= 1 {
		return false
	}
	at, ok := startTime(pid)
	return ok && at.After(t.Add(clockSlack))
}
