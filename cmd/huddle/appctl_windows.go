//go:build windows

package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// quitEvent asks the running app to exit cleanly (update-apply and the installer signal it). It
// lives next to showEvent and the single-instance mutex.
const quitEvent = `Local\AgentHuddle.Quit`

// closeApp closes the Agent Huddle app installed in dir so its files can be replaced:
//
//   - only an app started from dir\huddlew.exe counts: a copy in another folder is left alone;
//   - it is asked to quit (quitEvent) and closeApp waits, up to timeout, until it released the
//     single-instance mutex and its process ended;
//   - only as a last resort (an older version without quitEvent, or no answer in time) the
//     processes whose full path is dir\huddlew.exe are terminated. Never by image name, and never
//     huddle.exe: that is what Claude Code's hooks and "huddle serve" run.
func closeApp(dir string, timeout time.Duration, logf func(string, ...any)) error {
	target := filepath.Join(longPath(dir), "huddlew.exe")
	if len(processesAt(target)) == 0 {
		return nil
	}
	if ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(quitEvent)); err == nil {
		_ = windows.SetEvent(ev)
		windows.CloseHandle(ev)
		logf("cierre: se pidió a Agent Huddle que se cierre")
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if !mutexHeld(appMutexName) && len(processesAt(target)) == 0 {
				logf("cierre: Agent Huddle se cerró")
				return nil
			}
			time.Sleep(200 * time.Millisecond)
		}
		logf("cierre: Agent Huddle no se cerró en %s", timeout)
	} else {
		logf("cierre: la versión abierta no acepta el pedido de cierre")
	}
	for _, pid := range processesAt(target) {
		if err := terminate(pid); err != nil {
			logf("cierre: no se pudo terminar %s (pid %d): %v", target, pid, err)
		} else {
			logf("cierre: se terminó %s (pid %d) como último recurso", target, pid)
		}
	}
	if len(processesAt(target)) > 0 {
		return errors.New("Agent Huddle sigue abierto")
	}
	return nil
}

// mutexHeld reports whether some process still has the named mutex open.
func mutexHeld(name string) bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(name))
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

// longPath expands 8.3 names so paths compare with what Windows reports for processes.
func longPath(p string) string {
	p = filepath.Clean(p)
	u, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return p
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(u, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

// processesAt returns the processes whose executable is exactly exe (full long path).
// A process started through a short (8.3) path is reported by Windows with that path.
func processesAt(exe string) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	base := filepath.Base(exe)
	var out []uint32
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		// The name only narrows the search; the decision is made on the full path below.
		if !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), base) {
			continue
		}
		if p, ok := imagePath(e.ProcessID); ok && strings.EqualFold(longPath(p), exe) {
			out = append(out, e.ProcessID)
		}
	}
	return out
}

func imagePath(pid uint32) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:n]), true
}

func terminate(pid uint32) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		return err
	}
	if ev, err := windows.WaitForSingleObject(h, 5000); err != nil || ev != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("no terminó a tiempo")
	}
	return nil
}
