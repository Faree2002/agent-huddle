//go:build windows

package proc

import (
	"os"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Two windows of one process, as VS Code has: both are found, with their titles.
func TestWindowsOf(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const popupVisible, toolNoActivate = 0x90000000, 0x08000080
	open := func(title string, owner uintptr) uintptr {
		class, name := windows.StringToUTF16Ptr("STATIC"), windows.StringToUTF16Ptr(title)
		h, _, err := user32.NewProc("CreateWindowExW").Call(toolNoActivate, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)),
			popupVisible, 0, 0, 1, 1, owner, 0, 0, 0)
		if h == 0 {
			t.Skipf("no desktop to open windows on: %v", err)
		}
		t.Cleanup(func() { user32.NewProc("DestroyWindow").Call(h) })
		return h
	}
	a := open("uno - agent-huddle - Prueba", 0)
	b := open("dos - ñandú - Prueba", 0)
	dialog := open("diálogo", a)
	untitled := open("", 0)

	hs, titles := windowsOf(uint32(os.Getpid()))
	for h, want := range map[uintptr]string{a: "uno - agent-huddle - Prueba", b: "dos - ñandú - Prueba"} {
		if i := slices.Index(hs, h); i < 0 || titles[i] != want {
			t.Errorf("window %q not found: %q", want, titles)
		}
	}
	if slices.Contains(hs, dialog) || slices.Contains(hs, untitled) {
		t.Errorf("dialogs and untitled windows must not count: %q", titles)
	}
}
