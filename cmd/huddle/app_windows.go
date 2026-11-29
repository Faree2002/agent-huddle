//go:build windows

package main

import (
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"

	"github.com/Faree2002/agent-huddle/assets/branding"
)

// Names shared by every instance of the app in this Windows session.
const (
	appMutexName = `Local\AgentHuddle.App`
	showEvent    = `Local\AgentHuddle.Show`
	appTitle     = "Agent Huddle"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	procShowWindow      = user32.NewProc("ShowWindow")
	procSetForeground   = user32.NewProc("SetForegroundWindow")
	procIsIconic        = user32.NewProc("IsIconic")
	procGetSystemMetric = user32.NewProc("GetSystemMetrics")
	procGetDpiForSystem = user32.NewProc("GetDpiForSystem") // Windows 10 1607+
)

// runApp is what the "Agent Huddle" shortcut starts (as huddlew.exe, so no console): the server
// plus a native window (WebView2) and a tray icon. On Windows this is the only interface on the
// PC: there is no browser mode (phones on the LAN still use their browser with --lan). Closing the window keeps Huddle running in the
// tray so events and alerts keep flowing; "Salir" in the tray menu stops it.
func runApp(args []string) error {
	fsg := flag.NewFlagSet("app", flag.ContinueOnError)
	port := fsg.Int("port", 0, "puerto (por defecto 7357 o config.json)")
	lan := fsg.Bool("lan", false, "permitir acceso desde el celular en la red local (pide código)")
	if err := fsg.Parse(args); err != nil {
		return err
	}

	// Single instance: a second launch just brings the existing window to the front.
	mu, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(appMutexName))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(showEvent)); err == nil {
			_ = windows.SetEvent(ev)
			windows.CloseHandle(ev)
		}
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(mu)
	ev, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(showEvent))
	if err != nil {
		return err
	}

	r, err := startServer(*port, *lan)
	external := errors.Is(err, errAlreadyRunning) // e.g. "huddle serve" open in a console
	if err != nil && !external {
		guiInfo(appTitle, "No se pudo iniciar Agent Huddle:\n\n"+err.Error())
		return err
	}
	if !external && r.st.Recovered != "" {
		// In the background: the server must start while the message is on screen.
		go guiInfo(appTitle, "La base de datos de Agent Huddle estaba dañada y no se podía leer.\n\n"+
			"Se guardó una copia en:\n   "+r.st.Recovered+"\n\nSe empezó un historial nuevo. Los hooks y la configuración no cambiaron.")
	}
	done := make(chan struct{})
	if external {
		close(done)
	} else {
		go func() {
			defer close(done)
			if err := r.Run(); err != nil && !errors.Is(err, net.ErrClosed) {
				guiInfo(appTitle, "Agent Huddle se detuvo por un error:\n\n"+err.Error())
				os.Exit(1)
			}
		}()
	}

	win := &appWindow{url: r.url, dataDir: filepath.Join(r.cfg.DataDir, "webview2"), reqs: make(chan struct{}, 1)}
	go win.loop()
	go func() {
		for {
			if ev, err := windows.WaitForSingleObject(ev, windows.INFINITE); err != nil || ev != windows.WAIT_OBJECT_0 {
				return
			}
			win.Show()
		}
	}()
	win.Show()

	// Automatic updates: when one starts, close so the installer can replace the files; it
	// reopens the new version.
	go autoUpdate(r.cfg, func(string) { systray.Quit() })

	systray.Run(func() { trayReady(r, win) }, func() {
		win.Close()
		if !external {
			r.ln.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
	})
	return nil
}

func trayReady(r *running, win *appWindow) {
	systray.SetIcon(branding.ICO)
	systray.SetTitle(appTitle)
	systray.SetTooltip(appTitle + " " + version)
	systray.SetOnTapped(win.Show)
	open := systray.AddMenuItem(trayT("tray.open"), trayT("tray.open_tip"))
	provs := systray.AddMenuItem(trayT("tray.providers"), trayT("tray.providers_tip"))
	var phone *systray.MenuItem
	if r.lan != nil {
		phone = systray.AddMenuItem(trayT("tray.phone"), trayT("tray.phone_tip"))
	}
	upd := systray.AddMenuItem(trayT("tray.update"), trayT("tray.update_tip", "version", version))
	systray.AddSeparator()
	quit := systray.AddMenuItem(trayT("tray.quit"), trayT("tray.quit_tip"))
	var phoneCh chan struct{}
	if phone != nil {
		phoneCh = phone.ClickedCh
	}
	go func() {
		for {
			select {
			case <-open.ClickedCh:
				win.Show()
			case <-provs.ClickedCh:
				win.ShowPanel(providersPanel)
			case <-phoneCh:
				guiInfo(trayT("phone.title"), phoneText(r))
			case <-upd.ClickedCh:
				go func() {
					upd.Disable()
					defer upd.Enable()
					ver, err := checkAndInstall(r.cfg)
					switch {
					case err == nil:
						// The installer closes this app and reopens the new version in a few seconds.
						systray.SetTooltip(appTitle + ": " + trayT("tray.installing", "version", ver))
						systray.Quit()
					case errors.Is(err, errUpToDate):
						guiInfo(appTitle, trayT("tray.up_to_date", "version", version))
					default:
						guiInfo(appTitle, trayT("tray.update_failed", "error", err.Error()))
					}
				}()
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func phoneText(r *running) string {
	return phoneMessage(trayDict(), r.LANURLs(), r.lan.CurrentCode())
}

// appWindow owns the WebView2 window. Windows are created and run on one locked OS thread; other
// goroutines ask for it with Show and Close.
type appWindow struct {
	url, dataDir string
	reqs         chan struct{}

	mu     sync.Mutex
	cur    webview2.WebView
	closed bool
	panel  string // panel to open when the next window is created ("" = none)
}

// providersPanel is the URL fragment the UI answers by opening the providers panel.
const providersPanel = "providers"

func (a *appWindow) Show() { a.ShowPanel("") }

// ShowPanel brings the window up and, when panel is set, asks the UI to open that panel (the UI
// listens for #<panel> in the URL and clears it on close, so a second request works again).
func (a *appWindow) ShowPanel(panel string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	if w := a.cur; w != nil {
		w.Dispatch(func() {
			bringToFront(uintptr(w.Window()))
			if panel != "" {
				w.Eval("location.hash = '#" + panel + "'")
			}
		})
		return
	}
	a.panel = panel
	select {
	case a.reqs <- struct{}{}:
	default:
	}
}

func (a *appWindow) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	if w := a.cur; w != nil {
		w.Dispatch(w.Destroy)
	}
}

func (a *appWindow) loop() {
	runtime.LockOSThread()
	// WebView2 needs a single-threaded COM apartment on the thread that owns the window.
	_ = windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED)
	if _, err := webviewloader.GetInstalledVersion(); err != nil {
		// No WebView2 Runtime (very rare on Windows 10/11). Huddle is an app only, so say how to
		// get it instead of opening a browser.
		for range a.reqs {
			guiInfo(appTitle, webview2Missing)
		}
		return
	}
	for range a.reqs {
		w := webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath:  a.dataDir,
			AutoFocus: true,
			WindowOptions: webview2.WindowOptions{
				Title:  appTitle,
				Width:  scaled(1280, 0),
				Height: scaled(820, 1),
				IconId: 1, // the application icon in rsrc_windows_amd64.syso
				Center: true,
			},
		})
		if w == nil {
			guiInfo(appTitle, webview2Missing)
			continue
		}
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			w.Destroy()
			return
		}
		a.cur = w
		url := a.url
		if a.panel != "" && !strings.Contains(url, "#") {
			url += "#" + a.panel
		}
		a.panel = ""
		a.mu.Unlock()
		w.Navigate(url)
		bringToFront(uintptr(w.Window()))
		w.Run() // until the window is closed
		a.mu.Lock()
		a.cur = nil
		a.mu.Unlock()
	}
}

const webview2Missing = "No se pudo abrir la ventana de Agent Huddle porque falta el componente " +
	"Microsoft Edge WebView2 Runtime (viene con Windows 10 y 11 actualizados).\n\n" +
	"Instalalo desde Windows Update o desde la página de Microsoft «WebView2 Runtime» y volvé a abrir " +
	"Agent Huddle. Mientras tanto sigue funcionando en la bandeja y guardando los eventos."

// scaled converts a size in 96-DPI pixels to physical pixels (the manifest makes the process
// DPI-aware, so a 1280 px window would otherwise shrink at 150 %) and keeps the window inside small
// screens: at most 90% of the screen dimension.
func scaled(want uint, metric uintptr) uint {
	if procGetDpiForSystem.Find() == nil {
		if dpi, _, _ := procGetDpiForSystem.Call(); dpi > 96 {
			want = want * uint(dpi) / 96
		}
	}
	if n, _, _ := procGetSystemMetric.Call(metric); n > 0 && uint(n)*9/10 < want {
		return uint(n) * 9 / 10
	}
	return want
}

func bringToFront(hwnd uintptr) {
	const swRestore, swShow = 9, 5
	if hwnd == 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	procSetForeground.Call(hwnd)
}

// guiConfirm shows a Yes/No dialog; true means "Sí".
func guiConfirm(title, text string) bool {
	const mbYesNo, mbIconQuestion, mbDefButton2, mbSetForeground, idYes = 0x4, 0x20, 0x100, 0x10000, 6
	r, _ := windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(title), mbYesNo|mbIconQuestion|mbDefButton2|mbSetForeground)
	return r == idYes
}

// guiInfo shows an information dialog.
func guiInfo(title, text string) {
	const mbOK, mbIconInfo, mbSetForeground = 0x0, 0x40, 0x10000
	windows.MessageBox(0, windows.StringToUTF16Ptr(text), windows.StringToUTF16Ptr(title), mbOK|mbIconInfo|mbSetForeground)
}
