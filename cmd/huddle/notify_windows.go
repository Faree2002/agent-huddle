//go:build windows

package main

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Faree2002/agent-huddle/internal/server"
)

// The systray library shows the icon but neither notifications nor their clicks, so both are done
// here on its own icon and hidden window (class SystrayClass, icon 100, callback WM_USER+1).
const (
	trayClass    = "SystrayClass"
	trayIconID   = 100
	trayCallback = 0x0400 + 1 // WM_USER+1

	ninBalloonShow  = 0x0400 + 2
	ninBalloonClick = 0x0400 + 5
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procFindWindowEx    = user32.NewProc("FindWindowExW")
	procSetWindowLong   = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc  = user32.NewProc("CallWindowProcW")
	procGetForeground   = user32.NewProc("GetForegroundWindow")
)

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	Size                       uint32
	Wnd                        windows.Handle
	ID, Flags, CallbackMessage uint32
	Icon                       windows.Handle
	Tip                        [128]uint16
	State, StateMask           uint32
	Info                       [256]uint16
	Version                    uint32
	InfoTitle                  [64]uint16
	InfoFlags                  uint32
	GUID                       windows.GUID
	BalloonIcon                windows.Handle
}

// trayNotifier shows a notification from the tray icon and calls onClick with the session of the
// last one when the user clicks it.
type trayNotifier struct {
	hwnd    uintptr
	old     uintptr // the library's window procedure
	last    atomic.Value
	onClick func(sessionID string)
	event   func(code uintptr) // nil except in tests
}

// newTrayNotifier must be called once the tray icon exists.
func newTrayNotifier(onClick func(string)) (*trayNotifier, error) {
	hwnd := ownWindow(trayClass)
	if hwnd == 0 {
		return nil, errors.New("no se encontró la ventana del ícono de la bandeja")
	}
	t := &trayNotifier{hwnd: hwnd, onClick: onClick}
	t.last.Store("")
	if err := t.hook(); err != nil {
		return nil, err
	}
	return t, nil
}

// ownWindow finds this process's hidden window of that class: other programs that use the same
// library have one too.
func ownWindow(class string) uintptr {
	name := windows.StringToUTF16Ptr(class)
	for h := uintptr(0); ; {
		h, _, _ = procFindWindowEx.Call(0, h, uintptr(unsafe.Pointer(name)), 0)
		if h == 0 {
			return 0
		}
		var pid uint32
		_, _ = windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
		if int(pid) == os.Getpid() {
			return h
		}
	}
}

func (t *trayNotifier) hook() error {
	const gwlpWndProc = ^uintptr(3) // -4
	ready := make(chan struct{})
	proc := windows.NewCallback(func(hwnd, msg, wparam, lparam uintptr) uintptr {
		<-ready
		if msg == trayCallback {
			if t.event != nil {
				t.event(lparam)
			}
			if lparam == ninBalloonClick {
				go t.onClick(t.last.Load().(string))
				return 0
			}
		}
		r, _, _ := procCallWindowProc.Call(t.old, hwnd, msg, wparam, lparam)
		return r
	})
	old, _, err := procSetWindowLong.Call(t.hwnd, gwlpWndProc, proc)
	t.old = old
	close(ready)
	if old == 0 {
		return err
	}
	return nil
}

func (t *trayNotifier) show(sessionID, title, text string) error {
	const nimModify, nifInfo, niifInfo, niifRespectQuietTime = 1, 0x10, 0x1, 0x80
	d := notifyIconData{Wnd: windows.Handle(t.hwnd), ID: trayIconID, Flags: nifInfo, InfoFlags: niifInfo | niifRespectQuietTime}
	d.Size = uint32(unsafe.Sizeof(d))
	putUTF16(d.InfoTitle[:], title)
	putUTF16(d.Info[:], text)
	t.last.Store(sessionID)
	if ok, _, err := procShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&d))); ok == 0 {
		return err
	}
	return nil
}

// putUTF16 copies s, cut to fit with its final NUL and never in the middle of a character.
func putUTF16(dst []uint16, s string) {
	n := 0
	for _, r := range s {
		u := utf16.AppendRune(nil, r)
		if r == 0 || n+len(u) >= len(dst) {
			break
		}
		n += copy(dst[n:], u)
	}
	dst[n] = 0
}

// noticeText is what the notification says, in the language of Windows.
func noticeText(n server.Notice) (title, text string) {
	if n.Plan != "" {
		return trayT("notify.plan." + n.Plan), n.Project
	}
	if n.Task {
		return trayT("notify.task", "agent", n.Agent), n.Project
	}
	if n.SessionID == "" {
		return trayT("notify.sample_title"), trayT("notify.sample_text")
	}
	key := "notify.permission"
	if n.Question {
		key = "notify.question"
	}
	if text = n.Project; text == "" {
		text = trayT("notify.no_project")
	}
	return trayT(key, "agent", n.Agent), text
}

// taskNotice stands for the session in the notices about a task for Codex.
const taskNotice = "tareas"

// sessionPanel is the route of a session's detail. The escaped id is safe inside the script that
// opens it: url.PathEscape leaves no quote except the apostrophe, escaped here.
func sessionPanel(id string) string {
	switch id {
	case "":
		return ""
	case taskNotice:
		return "/tareas"
	}
	return "/sesiones/" + strings.ReplaceAll(url.PathEscape(id), "'", "%27")
}

// inFront reports whether the user is already looking at Agent Huddle.
func (a *appWindow) inFront() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cur == nil {
		return false
	}
	h, _, _ := procGetForeground.Call()
	return h != 0 && h == uintptr(a.cur.Window())
}
