//go:build !linux && !darwin && !windows

package proc

import "time"

func startTime(int) (time.Time, bool) { return time.Time{}, false }
