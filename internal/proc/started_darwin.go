package proc

import (
	"time"

	"golang.org/x/sys/unix"
)

func startTime(pid int) (time.Time, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return time.Time{}, false
	}
	tv := k.Proc.P_starttime
	return time.Unix(tv.Sec, int64(tv.Usec)*1000), tv.Sec > 0
}
