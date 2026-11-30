// Command huddle is Agent Huddle: a local operations console for Claude Code agents.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/hookcli"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/logfile"
	"github.com/Faree2002/agent-huddle/internal/projects"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/server"
	"github.com/Faree2002/agent-huddle/internal/setup"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/web"
)

var version = "0.4.0-dev"

const usage = `Agent Huddle %s — centro de operaciones para agentes de Claude Code

Uso:
  huddle setup [--yes] [--lan]            Instala todo: copia el programa, registra los hooks (pide
                                          confirmación) y crea el acceso directo "Agent Huddle"
  huddle uninstall [--yes]                Quita los hooks y los accesos directos (no borra datos)
  huddle app [--lan]                      Abre Agent Huddle en su propia ventana, con ícono en la bandeja
                                          (Windows; en otros sistemas equivale a serve --open)
  huddle serve [--port N] [--open] [--lan]  Inicia solo el servidor (--open abre el navegador; no en Windows)
                                          --lan: permite verlo desde el celular en la misma red (con código)
  huddle install-hooks [--dry-run] [--gui] [--only-existing]
                                          Registra los hooks de observación (--provider claude-code);
                                          --only-existing solo refresca los ya registrados
  huddle uninstall-hooks [--dry-run]      Quita únicamente los hooks de Agent Huddle
  huddle status                           Diagnóstico: servidor, hooks, base de datos, spool
  huddle update [--check]                 Busca una versión nueva, verifica su firma y la instala (Windows).
                                          La app busca sola cada 6 h, avisa y espera tu confirmación
                                          (salvo "auto_update": false en config.json)
  huddle version

Opciones de install/uninstall:
  --settings RUTA   settings.json a modificar (por defecto, el de usuario de Claude Code)
  --exe RUTA        ejecutable que Claude debe invocar (por defecto, este mismo)

Uso interno (lo invoca Claude Code, no lo ejecutes a mano):
  huddle hook

Uso interno del actualizador:
  huddle --healthcheck                    Abre y migra la base, responde /api/health en un puerto libre
                                          y termina con 0 si la versión instalada funciona
  huddle update-apply --setup S --install-dir D [--reopen]
                                          Instala S desde una copia en updates\: cierra la app, respalda
                                          la base, aparta los .exe como *.old y vuelve atrás si falla
  huddle close-app --dir D [--timeout 30s]
                                          Cierra solo la app instalada en D (la usa el instalador)
`

func main() {
	if len(os.Args) < 2 {
		switch noArgsAction(runtime.GOOS, stdinIsConsole()) {
		case noArgsSilent:
			os.Exit(0) // e.g. a hook that lost its arguments: never disturb the AI tool
		case noArgsSetup:
			// Double-click on huddle.exe (e.g. from Descargas): run the guided installer, which
			// asks before changing anything, and keep the window open at the end.
			err := runSetup(nil)
			if err != nil {
				fmt.Fprintln(os.Stderr, "\nerror:", err)
			}
			pause()
			if err != nil {
				os.Exit(1)
			}
			return
		}
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "hook":
		hookcli.Run(os.Stdin, args)
		os.Exit(0) // always: the hook must never disturb the AI tool
	case "serve":
		exitIf(serve(args))
	case "app":
		exitIf(runApp(args))
	case "setup":
		exitIf(runSetup(args))
	case "uninstall":
		exitIf(runUninstall(args))
	case "install-hooks":
		exitIf(installHooks(args, false))
	case "uninstall-hooks":
		exitIf(installHooks(args, true))
	case "status":
		exitIf(status())
	case "update":
		exitIf(runUpdate(args))
	case "--healthcheck", "healthcheck":
		exitIf(runHealthcheck())
	case "update-apply":
		exitIf(runUpdateApply(args))
	case "close-app":
		exitIf(runCloseApp(args))
	case "version", "--version", "-v":
		fmt.Println("agent-huddle", version)
	case "help", "--help", "-h":
		fmt.Printf(usage, version)
	default:
		fmt.Fprintf(os.Stderr, "comando desconocido: %s\n\n", cmd)
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
}

func exitIf(err error) {
	code := exitCode(err)
	if code == 0 {
		return
	}
	if code == 1 {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
	os.Exit(code)
}

// exitHooksDeclined is install-hooks --gui's exit code when the user answers "No": the Setup.exe
// records it (HooksDeclined=1) so silent installs and updates do not add the hooks later.
const exitHooksDeclined = 3

// errHooksDeclined: the user did not accept the hooks. Not a failure.
var errHooksDeclined = errors.New("el usuario no aceptó los hooks")

func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errHooksDeclined):
		return exitHooksDeclined
	}
	return 1
}

// Dialogs used by install-hooks --gui (replaced in tests).
var (
	hookConfirm = guiConfirm
	hookInfo    = guiInfo
)

// running is a started Agent Huddle server.
type running struct {
	srv *server.Server
	ln  net.Listener
	st  *store.Store
	url string
	lan *server.LAN
	cfg *config.Config
}

// Run serves until the listener is closed, then releases the database.
func (r *running) Run() error {
	defer r.st.Close()
	return r.srv.Run(r.ln)
}

// LANURLs are the addresses a phone on the same network can open (empty without --lan).
func (r *running) LANURLs() []string {
	if r.lan == nil {
		return nil
	}
	var out []string
	for _, ip := range server.LANAddrs() {
		out = append(out, fmt.Sprintf("http://%s:%d", ip, r.cfg.Port))
	}
	return out
}

// errAlreadyRunning means the port is taken; url is where the existing instance answers.
var errAlreadyRunning = errors.New("ya hay un Agent Huddle escuchando")

// startServer opens the database and the listener. It does not serve yet: call Run.
func startServer(port int, lan bool) (*running, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	if port > 0 {
		cfg.Port = port
	}
	if cfg.Listen != "127.0.0.1" && cfg.Listen != "localhost" {
		return nil, errors.New(`"listen" en config.json debe ser 127.0.0.1; para acceso por red local usá: huddle serve --lan`)
	}
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}
	token, err := cfg.Token(true)
	if err != nil {
		return nil, err
	}
	if err := providers.Validate(); err != nil {
		return nil, fmt.Errorf("registro de proveedores inválido: %w", err)
	}
	static, err := fs.Sub(web.Files, ".")
	if err != nil {
		return nil, err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	bind := addr
	var lanAuth *server.LAN
	if lan {
		if lanAuth, err = server.LoadLAN(cfg.DataDir); err != nil {
			return nil, err
		}
		bind = fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	}
	ln, err := net.Listen("tcp4", bind)
	if err != nil {
		if healthy(cfg.Port) {
			return &running{url: "http://" + addr, cfg: cfg}, errAlreadyRunning
		}
		return nil, fmt.Errorf("no se pudo escuchar en %s (¿Agent Huddle ya está abierto?): %w", bind, err)
	}
	lg := newLogger(cfg)
	st, err := openStore(cfg, lg)
	if err != nil {
		lg.Printf("base de datos: %v", err)
		ln.Close()
		return nil, err
	}
	srv := server.New(cfg, st, token, static, version, lg)
	srv.LAN = lanAuth
	lg.Printf("Agent Huddle %s escuchando en http://%s (datos: %s)", version, addr, cfg.DataDir)
	if st.Recovered != "" {
		fmt.Fprintf(os.Stderr, "\nATENCIÓN: la base de datos estaba dañada. Se guardó en %s y se empezó una nueva.\n\n", st.Recovered)
	}
	return &running{srv: srv, ln: ln, st: st, url: "http://" + addr, lan: lanAuth, cfg: cfg}, nil
}

// openStore opens and migrates the database the way the app does (backup before migrating,
// quarantine of a corrupt file). The healthcheck uses it too, so it proves what the app will do.
func openStore(cfg *config.Config, lg *log.Logger) (*store.Store, error) {
	return store.Open(cfg.DBPath(), projects.NewResolver(),
		store.WithLegacyEventTypes(providers.LegacyEventTypes()),
		store.WithRecovery(cfg.BackupDir(), lg.Printf))
}

// newLogger writes to stderr and to logs\huddle.log: huddlew.exe has no console, so the file is
// the only trace the Windows app leaves. If the file cannot be opened, stderr alone is used.
func newLogger(cfg *config.Config) *log.Logger {
	var out io.Writer = os.Stderr
	if lw, err := logfile.Open(cfg.LogDir(), logfile.DefaultMaxSize, logfile.DefaultKeep); err == nil {
		// File first: in huddlew.exe stderr is not valid and MultiWriter stops at the first error.
		out = io.MultiWriter(lw, os.Stderr)
	}
	return log.New(out, "", log.LstdFlags)
}

// healthy reports whether an Agent Huddle server answers on 127.0.0.1:port.
func healthy(port int) bool {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func serve(args []string) error {
	fsg := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fsg.Int("port", 0, "puerto (por defecto 7357 o config.json)")
	open := fsg.Bool("open", false, "abrir el navegador al iniciar (Linux y macOS; en Windows la interfaz es la app)")
	lan := fsg.Bool("lan", false, "permitir acceso desde otros dispositivos de la red local (pide código)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *open && runtime.GOOS == "windows" {
		return errors.New(`en Windows Agent Huddle se usa como app: abrí el acceso directo "Agent Huddle" o ejecutá: huddlew.exe app`)
	}
	r, err := startServer(*port, *lan)
	if errors.Is(err, errAlreadyRunning) {
		if *open {
			openBrowser(r.url)
		}
		//lint:ignore ST1005 the message starts with the product name and is shown to the user as is
		return fmt.Errorf("Agent Huddle ya está abierto en %s", r.url)
	}
	if err != nil {
		return err
	}
	if r.lan != nil {
		fmt.Println()
		fmt.Println("  ACCESO DESDE EL CELULAR (misma red Wi-Fi)")
		urls := r.LANURLs()
		if len(urls) == 0 {
			fmt.Println("  No se encontró una IP de red local. ¿La PC está conectada al Wi-Fi?")
		}
		for _, u := range urls {
			fmt.Printf("  Abrí en el navegador del celular:  %s\n", u)
		}
		fmt.Printf("  Código de acceso:                  %s\n", r.lan.Code)
		fmt.Println("  Si Windows pregunta por el firewall, permití el acceso en redes PRIVADAS.")
		fmt.Println("  La conexión no está cifrada: usalo solo en una red Wi-Fi de confianza.")
		fmt.Println()
	}
	if *open {
		go func() { time.Sleep(300 * time.Millisecond); openBrowser(r.url) }()
	}
	return r.Run()
}

func installHooks(args []string, remove bool) error {
	name := "install-hooks"
	if remove {
		name = "uninstall-hooks"
	}
	fsg := flag.NewFlagSet(name, flag.ContinueOnError)
	dry := fsg.Bool("dry-run", false, "mostrar el resultado sin escribir")
	settings := fsg.String("settings", "", "ruta del settings.json")
	exe := fsg.String("exe", "", "ruta del ejecutable de huddle")
	provider := fsg.String("provider", claudecode.ID, "proveedor de IA cuyos hooks se configuran")
	gui := fsg.Bool("gui", false, "Windows: mostrar los cambios en un cuadro de diálogo y pedir confirmación (lo usa el instalador)")
	onlyExisting := fsg.Bool("only-existing", false, "solo actualizar los hooks de Agent Huddle que ya estén registrados; nunca agregarlos (lo usa la actualización silenciosa)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *gui && runtime.GOOS != "windows" {
		return errors.New("--gui solo está disponible en Windows")
	}
	if *provider != claudecode.ID {
		if _, ok := providers.Get(*provider); !ok {
			return fmt.Errorf("proveedor desconocido %q", *provider)
		}
		return fmt.Errorf("el proveedor %q todavía no tiene instalador", *provider)
	}
	path := *settings
	if path == "" {
		dir, err := config.ClaudeDir()
		if err != nil {
			return err
		}
		path = filepath.Join(dir, "settings.json")
	}
	var res *install.Result
	var err error
	if remove {
		res, err = install.Uninstall(path, *dry)
	} else {
		e := *exe
		if e == "" {
			self, err := selfPath()
			if err != nil {
				return err
			}
			e = setup.HookExe(filepath.Dir(self)) // huddlew.exe next to us → no console window
		}
		if *onlyExisting {
			// The user's earlier "No" (or a manual removal) must survive silent updates.
			inst, _, _, serr := install.Status(path)
			if serr != nil {
				return serr
			}
			if len(inst) == 0 {
				fmt.Println("No hay hooks de Agent Huddle registrados en", path+": no se agregan (--only-existing).")
				return nil
			}
			// Refresh only the events already registered: events the user removed, or that a
			// newer version observes, are never added by a silent update.
			res, err = install.InstallFor(path, e, claudecode.ID, inst, *dry)
		} else if *gui && !*dry {
			return installHooksGUI(path, e)
		} else {
			res, err = install.Install(path, e, *dry)
		}
	}
	if err != nil {
		return err
	}
	fmt.Println("Archivo:", res.SettingsPath)
	fmt.Println(res.DescribeChanges())
	if *dry {
		fmt.Println("\n--dry-run: no se escribió nada. Resultado propuesto:")
		os.Stdout.Write(res.Output)
		return nil
	}
	if res.BackupPath != "" {
		fmt.Println("Backup:", res.BackupPath)
	}
	if !remove && !res.Unchanged {
		fmt.Println("\nLas sesiones nuevas de Claude Code ya enviarán eventos. Las sesiones abiertas suelen tomar el cambio solas;")
		fmt.Println("si alguna no aparece, reiniciala. Los eventos se guardan aunque Agent Huddle esté cerrado.")
	}
	return nil
}

// installHooksGUI shows the planned changes in a dialog and applies them only on "Sí". The
// Setup.exe installer runs it as huddlew.exe, so there is no console. Errors are shown too.
func installHooksGUI(path, exe string) error {
	const title = "Agent Huddle: hooks de Claude Code"
	fail := func(err error) error {
		hookInfo(title, "No se pudieron registrar los hooks:\n\n"+err.Error()+"\n\nPodés intentarlo después con: huddle install-hooks")
		return err
	}
	preview, err := install.Install(path, exe, true)
	if err != nil {
		return fail(err)
	}
	if preview.Unchanged {
		return nil
	}
	var b strings.Builder
	b.WriteString("Agent Huddle necesita registrar hooks de observación en la configuración de Claude Code.\n")
	b.WriteString("Solo leen metadatos de cada evento: no gastan tokens ni cambian lo que hace Claude.\n\n")
	fmt.Fprintf(&b, "Archivo:\n   %s\n\nPrograma que ejecutará Claude:\n   %s\n\n", path, exe)
	b.WriteString(preview.DescribeChanges() + "\n")
	if others, err := install.ForeignHooks(path); err == nil && len(others) > 0 {
		fmt.Fprintf(&b, "\nSe conservan sin cambios %d hook(s) de otros programas:\n", len(others))
		for i, o := range others {
			if i == 8 {
				fmt.Fprintf(&b, "   … y %d más\n", len(others)-i)
				break
			}
			b.WriteString("   - " + o + "\n")
		}
	}
	b.WriteString("\nAntes de escribir se guarda una copia de seguridad del archivo.\n\n¿Registrar los hooks?")
	if !hookConfirm(title, b.String()) {
		hookInfo(title, "No se modificó la configuración de Claude Code.\n\nSin los hooks, Agent Huddle no recibe eventos. Las actualizaciones no los van a agregar. "+
			"Podés registrarlos después reinstalando o con: huddle install-hooks")
		return errHooksDeclined
	}
	if _, err := install.Install(path, exe, false); err != nil {
		return fail(err)
	}
	return nil
}

func selfPath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Abs(p)
}

func status() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	fmt.Println("Agent Huddle", version)
	fmt.Println("Datos:", cfg.DataDir)
	var names []string
	for _, a := range providers.All() {
		names = append(names, a.Info().Name)
	}
	fmt.Println("Proveedores:", strings.Join(names, ", "))

	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", cfg.Port))
	if err != nil {
		fmt.Printf("Servidor: NO responde en 127.0.0.1:%d (los eventos se acumulan en el spool)\n", cfg.Port)
	} else {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var h map[string]any
		_ = json.Unmarshal(b, &h)
		fmt.Printf("Servidor: activo en http://127.0.0.1:%d (versión %v)\n", cfg.Port, h["version"])
	}

	dir, err := config.ClaudeDir()
	if err == nil {
		sp := filepath.Join(dir, "settings.json")
		inst, missing, disabled, err := install.Status(sp)
		switch {
		case err != nil:
			fmt.Println("Hooks: no se pudo leer", sp, "-", err)
		case len(missing) == 0:
			fmt.Printf("Hooks: instalados en %s (%d eventos)\n", sp, len(inst))
		case len(inst) == 0:
			fmt.Println("Hooks: NO instalados. Ejecutá: huddle install-hooks")
		default:
			fmt.Printf("Hooks: incompletos, faltan %s. Ejecutá: huddle install-hooks\n", strings.Join(missing, ", "))
		}
		if disabled {
			fmt.Println("ATENCIÓN: disableAllHooks=true en settings.json; Claude Code no ejecutará ningún hook.")
		}
	}

	if ents, err := os.ReadDir(cfg.SpoolDir()); err == nil {
		n := 0
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".json") {
				n++
			}
		}
		fmt.Printf("Spool: %d eventos pendientes de ingesta\n", n)
	}
	if _, err := os.Stat(cfg.DBPath()); err == nil {
		// Read-only: a diagnostic must never migrate or modify the database.
		st, err := store.OpenReadOnly(cfg.DBPath())
		if err != nil {
			fmt.Println("Base de datos: no se pudo abrir:", err)
		} else {
			if v := st.SchemaVersion(); v != store.SchemaVersion {
				fmt.Printf("Base de datos: esquema %d (esta versión usa %d; se actualiza al abrir la app)\n", v, store.SchemaVersion)
			}
			if s, err := st.Stats(); err == nil {
				fmt.Printf("Base de datos: %d proyectos, %d sesiones, %d agentes, %d eventos\n", s["projects"], s["sessions"], s["agents"], s["events"])
			}
			if rej, err := st.RejectStats(time.Now().Add(-24 * time.Hour).UnixNano()); err == nil && len(rej) > 0 {
				fmt.Println("Eventos rechazados en las últimas 24 h (posible cambio de formato de un proveedor):")
				for _, r := range rej {
					fmt.Printf("  %s / %s: %d — %s\n", r.Provider, r.Reason, r.Count, r.Detail)
				}
			}
			st.Close()
		}
	}
	return nil
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
