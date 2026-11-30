//go:build windows

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/systray"
	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"

	"github.com/Faree2002/agent-huddle/assets/branding"
	"github.com/Faree2002/agent-huddle/internal/update"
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
	// update-apply and the installer ask the app to quit with this event instead of killing it.
	quitEv, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(quitEvent))
	if err != nil {
		return err
	}
	var quitRequested atomic.Bool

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
	// Updates: checked, downloaded and verified in the background; installed only when the user
	// confirms (the app then closes and the installer reopens it) or when the app exits.
	mgr, closeUpdateLog := newUpdateManager(r.cfg, systray.Quit)
	defer closeUpdateLog()
	tu := &trayUpdates{mgr: mgr}
	mgr.OnChange = tu.apply
	if !external {
		r.srv.Updates = mgr // the update notice in the UI (before the server starts serving)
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
	go func() {
		if ev, err := windows.WaitForSingleObject(quitEv, windows.INFINITE); err == nil && ev == windows.WAIT_OBJECT_0 {
			quitRequested.Store(true)
			systray.Quit()
		}
	}()
	win.Show()

	// Automatic checks 30 s after start and then every 6 h (none with auto_update:false).
	// The installers of earlier updates and the *.old a good update kept are removed now.
	if self, err := os.Executable(); err == nil {
		cleanAfterUpdate(r.cfg, filepath.Dir(self))
	}
	updCtx, stopUpdates := context.WithCancel(context.Background())
	defer stopUpdates()
	go mgr.Run(updCtx, 30*time.Second, 6*time.Hour)

	systray.Run(func() { trayReady(r, win, tu) }, func() {
		stopUpdates()
		win.Close()
		if !external {
			r.ln.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
		// A verified update that was not postponed is installed now, without reopening the app
		// (not when the installer or update-apply asked the app to quit: they are updating it).
		exitInstall(quitRequested.Load(), mgr.OnExit)
	})
	return nil
}

// trayUpdates keeps the tray's update items in step with the update manager.
type trayUpdates struct {
	mgr *update.Manager

	mu                      sync.Mutex
	install, postpone, auto *systray.MenuItem
}

func (t *trayUpdates) apply(st update.Status) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.install == nil {
		return // tray not ready yet; trayReady applies the current status
	}
	switch st.State {
	case update.StateAvailable, update.StatePostponed:
		t.install.SetTitle("Actualizar a " + st.Version)
		t.install.Show()
		if st.State == update.StateAvailable {
			t.postpone.Show()
		} else {
			t.postpone.Hide()
		}
		systray.SetTooltip(appTitle + ": hay una versión nueva (" + st.Version + ")")
	case update.StateInstalling:
		t.install.Hide()
		t.postpone.Hide()
		systray.SetTooltip(appTitle + ": instalando " + st.Version + "…")
	default:
		t.install.Hide()
		t.postpone.Hide()
		systray.SetTooltip(appTitle + " " + version)
	}
	if st.AutoUpdate {
		t.auto.Uncheck()
	} else {
		t.auto.Check()
	}
}

func trayReady(r *running, win *appWindow, tu *trayUpdates) {
	systray.SetIcon(branding.ICO)
	systray.SetTitle(appTitle)
	systray.SetTooltip(appTitle + " " + version)
	systray.SetOnTapped(win.Show)
	open := systray.AddMenuItem("Abrir Agent Huddle", "Mostrar la ventana")
	var phone *systray.MenuItem
	if r.lan != nil {
		phone = systray.AddMenuItem("Acceso desde el celular…", "Dirección y código de acceso")
	}
	upd := systray.AddMenuItem("Buscar actualizaciones", "Versión instalada: "+version)
	install := systray.AddMenuItem("Actualizar", "Instalar la versión nueva (ya descargada y verificada)")
	postpone := systray.AddMenuItem("Posponer la actualización", "No avisar ni instalar hasta mañana")
	noAuto := systray.AddMenuItemCheckbox("No buscar actualizaciones", "No buscar versiones nuevas automáticamente", false)
	install.Hide()
	postpone.Hide()
	tu.mu.Lock()
	tu.install, tu.postpone, tu.auto = install, postpone, noAuto
	tu.mu.Unlock()
	tu.apply(tu.mgr.Status())
	systray.AddSeparator()
	quit := systray.AddMenuItem("Salir", "Cerrar Agent Huddle (los eventos se siguen guardando y se cargan al volver a abrirlo)")
	var phoneCh chan struct{}
	if phone != nil {
		phoneCh = phone.ClickedCh
	}
	go func() {
		for {
			select {
			case <-open.ClickedCh:
				win.Show()
			case <-phoneCh:
				guiInfo("Acceso desde el celular", phoneText(r))
			case <-upd.ClickedCh:
				go func() {
					upd.Disable()
					defer upd.Enable()
					checkFromTray(tu.mgr)
				}()
			case <-install.ClickedCh:
				if err := tu.mgr.Install(); err != nil {
					go guiInfo(appTitle, "No se pudo instalar la actualización:\n\n"+err.Error())
				}
			case <-postpone.ClickedCh:
				tu.mgr.Postpone()
			case <-noAuto.ClickedCh:
				// Checked = "No buscar actualizaciones" is on; clicking toggles it.
				if err := tu.mgr.SetAuto(noAuto.Checked()); err != nil {
					go guiInfo(appTitle, "No se pudo guardar la opción en config.json:\n\n"+err.Error())
				}
			case <-quit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

// checkFromTray is "Buscar actualizaciones": looks for a new version now (even with automatic
// checks off), downloads and verifies it, and asks before installing. "No" leaves it waiting: it
// is installed when the app exits.
func checkFromTray(mgr *update.Manager) {
	st, err := mgr.Check(context.Background())
	switch {
	case err != nil:
		guiInfo(appTitle, "No se pudo buscar actualizaciones:\n\n"+err.Error())
	case st.Version == "":
		guiInfo(appTitle, "Ya tenés la última versión ("+version+").")
	case st.State == update.StateInstalling:
	default:
		msg := fmt.Sprintf("Hay una versión nueva: %s (tenés %s).\n\nYa se descargó y se verificó su firma.\n\n"+
			"¿Instalarla ahora? Agent Huddle se cierra y se vuelve a abrir solo.\n\nSi elegís «No», se instala cuando salgas de Agent Huddle "+
			"(o elegí «Posponer la actualización» en este menú).", st.Version, version)
		if guiConfirm(appTitle, msg) {
			if err := mgr.Install(); err != nil {
				guiInfo(appTitle, "No se pudo instalar la actualización:\n\n"+err.Error())
			}
		}
	}
}

func phoneText(r *running) string {
	var b strings.Builder
	b.WriteString("Con el celular en la misma red Wi-Fi, abrí en el navegador:\n\n")
	urls := r.LANURLs()
	if len(urls) == 0 {
		b.WriteString("   (no se encontró una IP de red local: ¿la PC está conectada al Wi-Fi?)\n")
	}
	for _, u := range urls {
		b.WriteString("   " + u + "\n")
	}
	fmt.Fprintf(&b, "\nCódigo de acceso: %s\n\n", r.lan.Code)
	b.WriteString("Si Windows pregunta por el firewall, permití el acceso solo en redes privadas. ")
	b.WriteString("La conexión no está cifrada: usalo solo en una red Wi-Fi de confianza.")
	return b.String()
}

// appWindow owns the WebView2 window. Windows are created and run on one locked OS thread; other
// goroutines ask for it with Show and Close.
type appWindow struct {
	url, dataDir string
	reqs         chan struct{}

	mu     sync.Mutex
	cur    webview2.WebView
	closed bool
}

func (a *appWindow) Show() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	if w := a.cur; w != nil {
		w.Dispatch(func() { bringToFront(uintptr(w.Window())) })
		return
	}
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
		a.mu.Unlock()
		w.Navigate(a.url)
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

// scaled keeps the window inside small screens: at most 90% of the screen dimension.
func scaled(want uint, metric uintptr) uint {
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
