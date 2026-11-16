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

	"agenthuddle/internal/config"
	"agenthuddle/internal/hookcli"
	"agenthuddle/internal/install"
	"agenthuddle/internal/projects"
	"agenthuddle/internal/server"
	"agenthuddle/internal/store"
	"agenthuddle/web"
)

var version = "0.2.0-dev"

const usage = `Agent Huddle %s — centro de operaciones para agentes de Claude Code

Uso:
  huddle serve [--port N] [--open] [--lan]  Inicia el servidor y la interfaz (http://127.0.0.1:7357)
                                          --lan: permite verlo desde el celular en la misma red (con código)
  huddle install-hooks [--dry-run]        Registra los hooks de observación en ~/.claude/settings.json
  huddle uninstall-hooks [--dry-run]      Quita únicamente los hooks de Agent Huddle
  huddle status                           Diagnóstico: servidor, hooks, base de datos, spool
  huddle version

Opciones de install/uninstall:
  --settings RUTA   settings.json a modificar (por defecto, el de usuario de Claude Code)
  --exe RUTA        ejecutable que Claude debe invocar (por defecto, este mismo)

Uso interno (lo invoca Claude Code, no lo ejecutes a mano):
  huddle hook
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	switch cmd {
	case "hook":
		hookcli.Run(os.Stdin)
		os.Exit(0) // always: the hook must never disturb Claude
	case "serve":
		exitIf(serve(args))
	case "install-hooks":
		exitIf(installHooks(args, false))
	case "uninstall-hooks":
		exitIf(installHooks(args, true))
	case "status":
		exitIf(status())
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
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	fsg := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fsg.Int("port", 0, "puerto (por defecto 7357 o config.json)")
	open := fsg.Bool("open", false, "abrir el navegador al iniciar")
	lan := fsg.Bool("lan", false, "permitir acceso desde otros dispositivos de la red local (pide código)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *port > 0 {
		cfg.Port = *port
	}
	if cfg.Listen != "127.0.0.1" && cfg.Listen != "localhost" {
		return errors.New(`"listen" en config.json debe ser 127.0.0.1; para acceso por red local usá: huddle serve --lan`)
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	token, err := cfg.Token(true)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath(), projects.NewResolver())
	if err != nil {
		return err
	}
	defer st.Close()
	static, err := fs.Sub(web.Files, ".")
	if err != nil {
		return err
	}
	addr := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	bind := addr
	var lanAuth *server.LAN
	if *lan {
		if lanAuth, err = server.LoadLAN(cfg.DataDir); err != nil {
			return err
		}
		bind = fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	}
	ln, err := net.Listen("tcp4", bind)
	if err != nil {
		return fmt.Errorf("no se pudo escuchar en %s (¿Agent Huddle ya está abierto?): %w", bind, err)
	}
	lg := log.New(os.Stderr, "", log.LstdFlags)
	srv := server.New(cfg, st, token, static, version, lg)
	srv.LAN = lanAuth
	url := "http://" + addr
	if lanAuth != nil {
		fmt.Println()
		fmt.Println("  ACCESO DESDE EL CELULAR (misma red Wi-Fi)")
		ips := server.LANAddrs()
		if len(ips) == 0 {
			fmt.Println("  No se encontró una IP de red local. ¿La PC está conectada al Wi-Fi?")
		}
		for _, ip := range ips {
			fmt.Printf("  Abrí en el navegador del celular:  http://%s:%d\n", ip, cfg.Port)
		}
		fmt.Printf("  Código de acceso:                  %s\n", lanAuth.Code)
		fmt.Println("  Si Windows pregunta por el firewall, permití el acceso en redes PRIVADAS.")
		fmt.Println("  La conexión no está cifrada: usalo solo en una red Wi-Fi de confianza.")
		fmt.Println()
	}
	lg.Printf("Agent Huddle %s escuchando en %s (datos: %s)", version, url, cfg.DataDir)
	if *open {
		go func() { time.Sleep(300 * time.Millisecond); openBrowser(url) }()
	}
	return srv.Run(ln)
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
	if err := fsg.Parse(args); err != nil {
		return err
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
			if e, err = selfPath(); err != nil {
				return err
			}
		}
		res, err = install.Install(path, e, *dry)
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
		st, err := store.Open(cfg.DBPath(), nil)
		if err == nil {
			if s, err := st.Stats(); err == nil {
				fmt.Printf("Base de datos: %d proyectos, %d sesiones, %d agentes, %d eventos\n", s["projects"], s["sessions"], s["agents"], s["events"])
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
