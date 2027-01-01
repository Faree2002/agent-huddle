package proc

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestStartedAfter(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
	default:
		t.Skip("not known on this system")
	}
	if at, ok := startTime(os.Getpid()); !ok || time.Since(at) > time.Hour || time.Until(at) > time.Minute {
		t.Errorf("este proceso empezó %v, %v", at, ok)
	}
	if StartedAfter(os.Getpid(), time.Now()) {
		t.Error("este proceso ya estaba")
	}
	if !StartedAfter(os.Getpid(), time.Now().Add(-24*time.Hour)) {
		t.Error("este proceso no estaba hace un día")
	}
	if StartedAfter(0, time.Time{}) || StartedAfter(1, time.Time{}) {
		t.Error("sin proceso conocido no se puede decir")
	}
}
