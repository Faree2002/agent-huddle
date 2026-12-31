//go:build windows

package main

import (
	"context"
	"errors"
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
	"github.com/Faree2002/agent-huddle/internal/gemini"
	"github.com/Faree2002/agent-huddle/internal/limits"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/server"
	"github.com/Faree2002/agent-huddle/internal/setup"
	"github.com/Faree2002/agent-huddle/internal/tasks"
	"github.com/Faree2002/agent-huddle/internal/update"
)

const appTitle = "Agent Huddle"

// Names shared by every instance of the app in this Windows session. The installer and older
// versions use these same names; only a test build changes them (-ldflags -X), so it can run
// next to the installed app.
var (
	appMutexName = `Local\AgentHuddle.App`
	showEvent    = `Local\AgentHuddle.Show`
	quitEvent    = `Local\AgentHuddle.Quit` // asks the running app to exit cleanly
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
	opts, err := parseAppFlags(args)
	if err != nil {
		return err
	}
	if opts.waitPID > 0 {
		waitForExit(opts.waitPID, 30*time.Second)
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

	r, err := startServer(opts.port, opts.lan)
	if errors.Is(err, errUpdatePending) {
		// Closing now lets the rescue replace the files; it opens the app again.
		if err := startRecoverFor(true, nil); err != nil {
			guiInfo(appTitle, "Una actualización quedó a medias y no se pudo deshacer:\n\n"+err.Error())
			return err
		}
		return nil
	}
	if errors.Is(err, errUpdateRunning) {
		guiInfo(appTitle, "Agent Huddle se está actualizando. Esperá un momento y volvé a abrirlo.")
		return nil
	}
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
	var restore appRestore
	var notifier atomic.Pointer[trayNotifier] // set once the tray icon exists
	win := &appWindow{url: r.url, dataDir: filepath.Join(r.cfg.DataDir, "webview2"), reqs: make(chan struct{}, 1)}
	tu := &trayUpdates{mgr: mgr}
	mgr.OnChange = tu.apply
	if !external {
		// Before the server starts serving.
		r.srv.Updates = mgr // the update notice in the UI
		r.srv.LastRestore = opts.restoreNote()
		r.srv.Notify = func(n server.Notice) {
			t := notifier.Load()
			if t == nil || (n.SessionID != "" && win.inFront()) {
				return
			}
			title, text := noticeText(n)
			id := n.SessionID
			if n.Task {
				id = taskNotice
			}
			if err := t.show(id, title, text); err != nil {
				r.srv.Log.Printf("avisos: %v", err)
			}
		}
		if m, err := tasks.Open(r.cfg.TasksDir()); err != nil {
			r.srv.Log.Printf("tareas: %v", err)
		} else {
			m.Confirm, m.OnChange, m.OnPlan = guiConfirm, r.srv.WatchTasks, r.srv.AnnouncePlan
			m.ClaudeLimits = func() (*limits.Reading, error) { return limits.Load(r.cfg.DataDir, claudecode.ID) }
			m.Choose = r.cfg.TaskWorker
			r.srv.Tasks = m
			if self, err := selfPath(); err == nil {
				g := gemini.New(r.cfg.GeminiWorkerDir(), setup.MainExe(filepath.Dir(self)))
				g.Open, g.Enabled, g.Enable = openBrowser, r.cfg.GeminiWorkerEnabled, r.cfg.SaveGeminiWorker
				g.OnChange = func() { r.srv.WatchTasks(tasks.Task{}) }
				m.Gemini, r.srv.Gemini = g, g
				defer g.Cancel()
				r.srv.MCPCommand = `claude mcp add --scope user agent-huddle -- "` + setup.HookExe(filepath.Dir(self)) + `" mcp`
			}
			defer m.Close()
		}
		r.srv.RestoreBackup = func(path string) error {
			if mgr.Status().State == update.StateInstalling {
				return errors.New("se está instalando una actualización")
			}
			return restore.request(path, systray.Quit)
		}
	}
	done := make(chan struct{})
	stopped := true // the server closed the database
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
	if opts.restored != "" {
		win.ShowPanel(backupsPanel)
	} else {
		win.Show()
	}

	// Automatic checks 30 s after start and then every 6 h (none with auto_update:false).
	// The installers of earlier updates and the *.old a good update kept are removed now.
	if self, err := os.Executable(); err == nil {
		cleanAfterUpdate(r.cfg, filepath.Dir(self))
	}
	updCtx, stopUpdates := context.WithCancel(context.Background())
	defer stopUpdates()
	go mgr.Run(updCtx, 30*time.Second, 6*time.Hour)

	// Quit runs the exit callback on the goroutine that asked for it, and systray.Run can return
	// before it finished. Waiting for it here keeps the process alive until the work is done.
	exit := sync.OnceFunc(func() {
		stopUpdates()
		win.Close()
		if !external {
			r.ln.Close()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				stopped = false
			}
		}
		if src := restore.pending(); src != "" {
			// Not the pending update: it would replace the program in the middle of this.
			err := restoreOnExit(r.cfg, src, stopped)
			if err != nil {
				r.srv.Log.Printf("restaurar %s: %v", src, err)
			}
			if err := relaunchApp(opts.relaunchArgs(os.Getpid(), filepath.Base(src), err)); err != nil {
				guiInfo(appTitle, "Agent Huddle se cerró para restaurar una copia y no se pudo volver a abrir. Abrilo desde su acceso directo.")
			}
			return
		}
		// A verified update that was not postponed is installed now, without reopening the app
		// (not when the installer or update-apply asked the app to quit: they are updating it).
		exitInstall(quitRequested.Load(), mgr.OnExit)
	})
	systray.Run(func() {
		trayReady(r, win, tu)
		if external {
			return
		}
		t, err := newTrayNotifier(func(id string) { win.ShowPanel(sessionPanel(id)) })
		if err != nil {
			r.srv.Log.Printf("avisos: %v", err)
			return
		}
		notifier.Store(t)
	}, exit)
	exit()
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
		t.install.SetTitle(trayT("tray.update_to", "version", st.Version))
		t.install.Show()
		if st.State == update.StateAvailable {
			t.postpone.Show()
		} else {
			t.postpone.Hide()
		}
		systray.SetTooltip(appTitle + ": " + trayT("tray.update_available", "version", st.Version))
	case update.StateInstalling:
		t.install.Hide()
		t.postpone.Hide()
		systray.SetTooltip(appTitle + ": " + trayT("tray.installing", "version", st.Version))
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
	open := systray.AddMenuItem(trayT("tray.open"), trayT("tray.open_tip"))
	provs := systray.AddMenuItem(trayT("tray.providers"), trayT("tray.providers_tip"))
	var phone *systray.MenuItem
	if r.lan != nil {
		phone = systray.AddMenuItem(trayT("tray.phone"), trayT("tray.phone_tip"))
	}
	upd := systray.AddMenuItem(trayT("tray.update"), trayT("tray.update_tip", "version", version))
	install := systray.AddMenuItem(trayT("tray.update_install"), trayT("tray.update_install_tip"))
	postpone := systray.AddMenuItem(trayT("tray.update_postpone"), trayT("tray.update_postpone_tip"))
	noAuto := systray.AddMenuItemCheckbox(trayT("tray.update_noauto"), trayT("tray.update_noauto_tip"), false)
	install.Hide()
	postpone.Hide()
	tu.mu.Lock()
	tu.install, tu.postpone, tu.auto = install, postpone, noAuto
	tu.mu.Unlock()
	tu.apply(tu.mgr.Status())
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
				win.ShowPanel(phonePanel)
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
// is installed when the app exits, or only on request if automatic updates are off.
func checkFromTray(mgr *update.Manager) {
	st, err := mgr.Check(context.Background())
	switch {
	case err != nil:
		guiInfo(appTitle, trayT("tray.update_failed", "error", err.Error()))
	case st.Version == "":
		guiInfo(appTitle, trayT("tray.up_to_date", "version", version))
	case st.State == update.StateInstalling:
	default:
		msg := fmt.Sprintf("Hay una versión nueva: %s (tenés %s).\n\nYa se descargó y se verificó su firma.\n\n"+
			"¿Instalarla ahora? Agent Huddle se cierra y se vuelve a abrir solo.\n\n", st.Version, version)
		if st.AutoUpdate {
			msg += "Si elegís «No», se instala cuando salgas de Agent Huddle (o elegí «Posponer la actualización» en este menú)."
		} else {
			msg += "Si elegís «No», no se instala: podés hacerlo después desde este menú."
		}
		if guiConfirm(appTitle, msg) {
			if err := mgr.Install(); err != nil {
				guiInfo(appTitle, "No se pudo instalar la actualización:\n\n"+err.Error())
			}
		}
	}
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

// phonePanel is the route of Settings → Phone, where the pairing QR is shown.
const phonePanel = "/ajustes/celular"

// backupsPanel is Settings → Backups, where the app says how a restore went.
const backupsPanel = "/ajustes/copias"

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
