//go:build windows

package proc

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FocusSupported reports whether Focus can work on this OS.
const FocusSupported = true

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	kernel32                     = windows.NewLazySystemDLL("kernel32.dll")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindow                = user32.NewProc("GetWindow")
	procGetAncestor              = user32.NewProc("GetAncestor")
	procShowWindow               = user32.NewProc("ShowWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procAttachConsole            = kernel32.NewProc("AttachConsole")
	procFreeConsole              = kernel32.NewProc("FreeConsole")
	procGetConsoleWindow         = kernel32.NewProc("GetConsoleWindow")
)

const (
	gwOwner      = 4
	gaRootOwner  = 3
	swRestore    = 9
	swShow       = 5
	maxAncestors = 16
)

// Focus brings to the front the window where the process pid (a Claude Code session) is shown:
//
//  1. its console window. With Windows Terminal that is a hidden pseudo-console window whose
//     owner is the terminal window, so the root owner is used.
//  2. otherwise, the first visible top-level window of the process or of one of its parents
//     (VS Code, an IDE, a terminal emulator…).
func Focus(pid int) error {
	if pid <= 0 || Check(pid) == Gone {
		return ErrGone
	}
	if h := consoleWindow(pid); h != 0 {
		activate(h)
		return nil
	}
	parents := parentMap()
	for p, i := uint32(pid), 0; p > 4 && i < maxAncestors; p, i = parents[p], i+1 {
		if h := topWindowOf(p); h != 0 {
			activate(h)
			return nil
		}
	}
	return ErrNoWindow
}

var consoleMu sync.Mutex

// consoleWindow attaches to pid's console just long enough to read its window. Only done when this
// process has no console of its own (the app, huddlew.exe): FreeConsole would detach the console
// of "huddle serve".
func consoleWindow(pid int) uintptr {
	consoleMu.Lock()
	defer consoleMu.Unlock()
	if own, _, _ := procGetConsoleWindow.Call(); own != 0 {
		return 0
	}
	if r, _, _ := procAttachConsole.Call(uintptr(pid)); r == 0 {
		return 0
	}
	h, _, _ := procGetConsoleWindow.Call()
	procFreeConsole.Call()
	if h == 0 {
		return 0
	}
	if root, _, _ := procGetAncestor.Call(h, gaRootOwner); root != 0 {
		h = root
	}
	if vis, _, _ := procIsWindowVisible.Call(h); vis == 0 {
		return 0
	}
	return h
}

// parentMap maps every running process id to its parent process id.
func parentMap() map[uint32]uint32 {
	m := map[uint32]uint32{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return m
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		m[e.ProcessID] = e.ParentProcessID
	}
	return m
}

var (
	enumMu     sync.Mutex
	enumPID    uint32
	enumFound  uintptr
	enumCallbk = windows.NewCallback(func(h, _ uintptr) uintptr {
		var owner uint32
		procGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&owner)))
		if owner != enumPID {
			return 1
		}
		if vis, _, _ := procIsWindowVisible.Call(h); vis == 0 {
			return 1
		}
		if o, _, _ := procGetWindow.Call(h, gwOwner); o != 0 {
			return 1 // owned windows (dialogs, tool windows): keep looking for the main one
		}
		enumFound = h
		return 0
	})
)

// topWindowOf returns a visible, unowned top-level window of pid, or 0.
func topWindowOf(pid uint32) uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumPID, enumFound = pid, 0
	procEnumWindows.Call(enumCallbk, 0)
	return enumFound
}

func activate(h uintptr) {
	if iconic, _, _ := procIsIconic.Call(h); iconic != 0 {
		procShowWindow.Call(h, swRestore)
	} else {
		procShowWindow.Call(h, swShow)
	}
	procBringWindowToTop.Call(h)
	procSetForegroundWindow.Call(h)
}
