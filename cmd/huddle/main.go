// Command huddle is Agent Huddle: a local operations console for Claude Code agents.
package main

import (
	"context"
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
	"github.com/Faree2002/agent-huddle/internal/gemini"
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
  huddle uninstall [--yes]                Quita los hooks y los accesos directos; conserva el historial
                                          y la configuración (el desinstalador de Windows pregunta si
                                          borrarlos; con /S los conserva)
  huddle app [--lan]                      Abre Agent Huddle en su propia ventana, con ícono en la bandeja
                                          (Windows; en otros sistemas equivale a serve --open)
  huddle serve [--port N] [--open] [--lan]  Inicia solo el servidor (--open abre el navegador; no en Windows)
                                          --lan: permite verlo desde el celular en la misma red (con código)
  huddle install-hooks [--provider codex|gemini-cli|copilot-cli] [--dry-run] [--gui] [--only-existing]
                                          Registra los hooks de observación (--provider claude-code);
                                          --only-existing solo refresca los ya registrados
  huddle limits [codex | claude on|off]   Límites de uso: «codex» los consulta; «claude on» los lee
                                          de su barra de estado (solo si no tenés una propia)
  huddle uninstall-hooks [--dry-run]      Quita únicamente los hooks de Agent Huddle
  huddle status                           Diagnóstico: servidor, hooks, base de datos, spool
  huddle doctor [--fix] [--yes]           status + revisión: programa de los hooks, args/async,
                                          disableAllHooks, WebView2, token, base (quick_check),
                                          spool y puerto. --fix vuelve a registrar los hooks (pide
                                          confirmación salvo --yes) y aparta el spool dañado
  huddle diagnostics --export [--out ARCHIVO.zip]
                                          Arma un zip para pedir ayuda: versión, sistema, doctor, logs
                                          y config.json, sin token, eventos ni prompts. No lo envía
  huddle backup [--dir CARPETA]           Copia de seguridad de la base (en backups; funciona con la app
                                          abierta). También desde la ayuda («?») de la app
  huddle restore [--yes] ARCHIVO          Vuelve a una copia: la valida, respalda la base actual antes
                                          y la reemplaza. Pide cerrar Agent Huddle antes
  huddle update [--check]                 Busca una versión nueva, verifica su firma y la instala (Windows).
                                          La app busca sola cada 6 h, avisa y espera tu confirmación
                                          (salvo "auto_update": false en config.json)
  huddle version

Opciones de install/uninstall:
  --settings RUTA   settings.json a modificar (por defecto, el de usuario de Claude Code)
  --exe RUTA        ejecutable que Claude debe invocar (por defecto, este mismo)

Uso interno (lo invoca Claude Code, no lo ejecutes a mano):
  huddle hook

  huddle mcp                              Conexión para que Claude proponga tareas a otras IAs (se
                                          enciende en Ajustes, Reparto de tareas)
  huddle gemini-guard                     Control de cada acción de Gemini durante una tarea
  huddle gemini-remove                    Cierra la sesión de Google de Gemini y borra su programa
                                          (lo usa el desinstalador)

Uso interno del actualizador:
  huddle --healthcheck                    Abre y migra la base, responde /api/health en un puerto libre
                                          y termina con 0 si la versión instalada funciona
  huddle update-apply --setup S --install-dir D [--reopen]
                                          Instala S desde una copia en updates\: cierra la app, respalda
                                          la base, aparta los .exe como *.old y vuelve atrás si falla
  huddle update-recover --install-dir D [--reopen]
                                          Deshace una actualización que quedó cortada a la mitad (se
                                          lanza sola al abrir la app o al iniciar sesión)
  huddle update-discard [--timeout 30s]   Olvida una actualización a medias (la usa el instalador
                                          antes de instalar otra versión por encima)
  huddle close-app --dir D [--timeout 30s]
                                          Cierra solo la app instalada en D (la usa el instalador)
`

func main() {
	if len(os.Args) < 2 || (os.Args[1] != "hook" && os.Args[1] != "statusline" && os.Args[1] != "gemini-guard") { // those only have to be fast
		if self, err := selfPath(); err == nil {
			cmdName = setup.Command(self)
		}
	}
	if len(os.Args) < 2 {
		if inInstallerApp() { // macOS: a person double-clicked the downloaded installer
			exitIf(runInstallerApp(nil))
			return
		}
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
	case "statusline":
		runStatusLine(os.Stdin, os.Stdout)
		os.Exit(0) // like "hook": never an error in the AI tool
	case "gemini-guard":
		gemini.Guard(os.Stdin, os.Stdout, ".") // Antigravity CLI starts it in the folder of its settings
		os.Exit(0)
	case "gemini-remove":
		exitIf(removeGemini())
	case "mcp":
		exitIf(runMCP())
	case "limits":
		exitIf(runLimits(args))
	case "serve":
		exitIf(serve(args))
	case "app":
		exitIf(runApp(args))
	case "setup":
		exitIf(runSetup(args))
	case "install-app":
		exitIf(runInstallerApp(args))
	case "uninstall":
		exitIf(runUninstall(args))
	case "install-hooks":
		exitIf(installHooks(args, false))
	case "uninstall-hooks":
		exitIf(installHooks(args, true))
	case "status":
		exitIf(status())
	case "doctor":
		exitIf(runDoctor(args))
	case "diagnostics":
		exitIf(runDiagnostics(args))
	case "backup":
		exitIf(runBackup(args))
	case "restore":
		exitIf(runRestore(args))
	case "update":
		exitIf(runUpdate(args))
	case "--healthcheck", "healthcheck":
		exitIf(runHealthcheck())
	case "update-apply":
		exitIf(runUpdateApply(args))
	case "update-recover":
		exitIf(runUpdateRecover(args))
	case "update-discard":
		exitIf(runUpdateDiscard(args))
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
	if code != exitHooksDeclined {
		fmt.Fprintln(os.Stderr, "error:", err)
	}
	os.Exit(code)
}

// exitHooksDeclined is install-hooks --gui's exit code when the user answers "No": the Setup.exe
// records it (HooksDeclined=1) so silent installs and updates do not add the hooks later.
const exitHooksDeclined = 3

// exitGeminiLeftovers is gemini-remove's exit code when Google's session is closed but some files are
// left: the uninstaller goes on, since it deletes the data folder itself.
const exitGeminiLeftovers = 4

// errHooksDeclined: the user did not accept the hooks. Not a failure.
var errHooksDeclined = errors.New("el usuario no aceptó los hooks")

func exitCode(err error) int {
	var leftovers *gemini.LeftoverError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errHooksDeclined):
		return exitHooksDeclined
	case errors.As(err, &leftovers):
		return exitGeminiLeftovers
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
	// Before the database is opened (and migrated).
	if err := checkUpdateState(cfg); err != nil {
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
	srv.OpenFeedback = openFeedback
	srv.Command = cmdName
	srv.Doctor = func() []server.DoctorItem { return doctorItems(cfg, defaultDoctorEnv(false)) }
	srv.Repair = func(kind string) string { return repairFromUI(cfg, defaultDoctorEnv(false), kind) }
	srv.ChangeHooks = func(provider string, remove, apply bool) (string, error) {
		return hooksFromUI(defaultDoctorEnv(false), provider, remove, apply)
	}
	srv.ExportDiagnostics = func() (string, error) { return exportDiagnostics("", defaultDoctorEnv(false)) }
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
			_ = openBrowser(r.url)
		}
		//lint:ignore ST1005 the message starts with the product name and is shown to the user as is
		return fmt.Errorf("Agent Huddle ya está abierto en %s", r.url)
	}
	if errors.Is(err, errUpdatePending) {
		return startRecoverFor(false, err)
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
		if runtime.GOOS == "windows" {
			fmt.Println("  Si Windows pregunta por el firewall, permití el acceso en redes PRIVADAS.")
		}
		fmt.Println("  La conexión no está cifrada: usalo solo en una red Wi-Fi de confianza.")
		fmt.Println()
	}
	if *open {
		go func() { time.Sleep(300 * time.Millisecond); _ = openBrowser(r.url) }()
	}
	return r.Run()
}

func installHooks(args []string, remove bool) (err error) {
	name := "install-hooks"
	if remove {
		name = "uninstall-hooks"
	}
	fsg := flag.NewFlagSet(name, flag.ContinueOnError)
	dry := fsg.Bool("dry-run", false, "mostrar el resultado sin escribir")
	settings := fsg.String("settings", "", "ruta del settings.json")
	exe := fsg.String("exe", "", "ruta del ejecutable de huddle")
	provider := fsg.String("provider", "", "proveedor de IA cuyos hooks se configuran: claude-code (por defecto), codex, gemini-cli o copilot-cli")
	gui := fsg.Bool("gui", false, "Windows: mostrar los cambios en un cuadro de diálogo y pedir confirmación (lo usa el instalador)")
	onlyExisting := fsg.Bool("only-existing", false, "solo actualizar los hooks de Agent Huddle que ya estén registrados; nunca agregarlos (lo usa la actualización silenciosa)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *gui && runtime.GOOS != "windows" {
		return errors.New("--gui solo está disponible en Windows")
	}
	target := install.Claude
	if *provider != "" {
		t, ok := install.TargetFor(*provider)
		if !ok {
			return fmt.Errorf("proveedor desconocido %q", *provider)
		}
		target = t
	}
	path := *settings
	if path == "" {
		var err error
		if path, err = target.Path(); err != nil {
			return err
		}
	}
	// Without --provider or --settings the command covers Claude Code and, only where the user
	// already has our hooks, the other providers: removing or refreshing must not leave any of them
	// running a program that is gone.
	if *provider == "" && *settings == "" {
		defer func() {
			// The result of the command is Claude Code's: a problem with an optional provider is only
			// shown, unless its hooks could not be removed.
			if oerr := otherHooks(remove, *exe, *dry); oerr != nil {
				err = errors.Join(err, oerr)
			}
		}()
	}
	var res *install.Result
	if remove {
		res, err = target.Uninstall(path, *dry)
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
			inst, _, _, serr := target.Status(path)
			if serr != nil {
				return serr
			}
			if len(inst) == 0 {
				fmt.Println("No hay hooks de Agent Huddle registrados en", path+": no se agregan (--only-existing).")
				return nil
			}
			// Refresh only the events already registered: events the user removed, or that a
			// newer version observes, are never added by a silent update.
			res, err = target.Install(path, e, inst, *dry)
		} else if *gui && !*dry {
			if target.Provider != claudecode.ID {
				return errors.New("--gui solo configura Claude Code")
			}
			return installHooksGUI(path, e)
		} else {
			res, err = target.Install(path, e, nil, *dry)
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
	if !remove && target.Provider == install.Codex.Provider {
		if res.Unchanged {
			return nil
		}
		fmt.Println(codexApproval)
		return nil
	}
	if !remove && !res.Unchanged {
		if target.Provider != claudecode.ID {
			fmt.Printf("\nLas sesiones nuevas de %s ya enviarán eventos.\n", target.Name)
			fmt.Printf("%s espera a cada hook, así que cada herramienta puede tardar unas décimas de segundo más.\n", target.Name)
			return nil
		}
		fmt.Println("\nLas sesiones nuevas de Claude Code ya enviarán eventos. Las sesiones abiertas suelen tomar el cambio solas;")
		fmt.Println("si alguna no aparece, reiniciala. Los eventos se guardan aunque Agent Huddle esté cerrado.")
	}
	return nil
}

// codexHooksWhere says where Codex lists its hooks: /hooks only works in its terminal program, the
// desktop app sends it as a message.
const codexHooksWhere = "en la app, Ajustes → Hooks; en la terminal, /hooks"

// codexApproval is shown whenever the Codex hooks change: Codex drops the previous approval.
const codexApproval = "\nFalta un paso: aprobá los hooks de Agent Huddle en Codex (" + codexHooksWhere + "). Hasta entonces Codex no los ejecuta."

// otherHooks removes, or points to exe, the hooks of the providers other than Claude Code. It never
// adds any: those are opt-in. It fails only when hooks of ours may be left behind.
func otherHooks(remove bool, exe string, dry bool) error {
	var errs []error
	for _, t := range install.Targets {
		if t.Provider == claudecode.ID {
			continue
		}
		path, err := t.Path()
		if err != nil {
			continue
		}
		inst, _, _, err := t.Status(path)
		if err != nil {
			b, _ := os.ReadFile(path)
			if !strings.Contains(string(b), install.Marker) {
				continue // not our problem: the user never registered our hooks there
			}
			err = fmt.Errorf("hooks de %s: %w", t.Name, err)
			if remove {
				errs = append(errs, err)
			} else {
				fmt.Println("\nATENCIÓN:", err)
			}
			continue
		}
		if len(inst) == 0 {
			continue
		}
		var res *install.Result
		if remove {
			res, err = t.Uninstall(path, dry)
		} else {
			e := exe
			if e == "" {
				self, serr := selfPath()
				if serr != nil {
					return serr
				}
				e = setup.HookExe(filepath.Dir(self))
			}
			res, err = t.Install(path, e, inst, dry)
		}
		if err != nil {
			err = fmt.Errorf("hooks de %s: %w", t.Name, err)
			if remove {
				errs = append(errs, err)
			} else {
				fmt.Println("\nATENCIÓN:", err)
			}
			continue
		}
		if res.Unchanged {
			continue
		}
		fmt.Printf("\n%s\nArchivo: %s\n%s\n", t.Name, res.SettingsPath, res.DescribeChanges())
		if res.BackupPath != "" {
			fmt.Println("Backup:", res.BackupPath)
		}
		if !remove && t.Provider == install.Codex.Provider {
			fmt.Println(codexApproval)
		}
	}
	return errors.Join(errs...)
}

// installHooksGUI shows the planned changes in a dialog and applies them only on "Sí". The
// Setup.exe installer runs it as huddlew.exe, so there is no console. Errors are shown too.
func installHooksGUI(path, exe string) error {
	const title = "Agent Huddle: hooks de Claude Code"
	fail := func(err error) error {
		hookInfo(title, "No se pudieron registrar los hooks:\n\n"+err.Error()+"\n\nPodés intentarlo después con: "+cmdName+" install-hooks")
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
	b.WriteString("Guardan en esta PC un resumen de cada evento, con recortes de tus pedidos y de las respuestas: no gastan tokens ni cambian lo que hace Claude.\n\n")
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
			"Podés registrarlos después reinstalando o con: "+cmdName+" install-hooks")
		return errHooksDeclined
	}
	if _, err := install.Install(path, exe, false); err != nil {
		return fail(err)
	}
	return nil
}

// cmdName is how the messages tell the user to run this program (see setup.Command).
var cmdName = "huddle"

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

// removeGemini leaves nothing of Google's program; its session is not in the data folder.
func removeGemini() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	g := gemini.New(cfg.GeminiWorkerDir(), "")
	g.Enabled, g.Enable = cfg.GeminiWorkerEnabled, cfg.SaveGeminiWorker
	return g.Remove(context.Background())
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
