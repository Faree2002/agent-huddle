package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

var stdin = bufio.NewReader(os.Stdin)

// removeShortcuts is a variable so tests never touch the real Desktop and Start menu.
var removeShortcuts = setup.RemoveShortcuts

// ask prints a yes/no question. Without an answer (EOF, no console) it returns def.
func ask(q string, def bool) bool {
	hint := "[s/N]"
	if def {
		hint = "[S/n]"
	}
	fmt.Printf("%s %s ", q, hint)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		fmt.Println()
		return def
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "s", "si", "sí", "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

func pause() {
	fmt.Print("\nPresioná Enter para cerrar esta ventana.")
	_, _ = stdin.ReadString('\n')
}

func claudeSettingsPath() (string, error) {
	dir, err := config.ClaudeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// runSetup is the console installer (huddle.exe from the zip). The Setup.exe installer (NSIS,
// installer/agent-huddle.nsi) does the same with dialogs. Every change to the user's
// configuration is shown first and needs a "sí" (or --yes).
func runSetup(args []string) error {
	fsg := flag.NewFlagSet("setup", flag.ContinueOnError)
	yes := fsg.Bool("yes", false, "no preguntar: aceptar todo")
	lanFlag := fsg.Bool("lan", false, "el acceso directo habilita el acceso desde el celular (serve --lan)")
	noShortcut := fsg.Bool("no-shortcut", false, "no crear accesos directos")
	dirFlag := fsg.String("dir", "", "carpeta de instalación")
	settings := fsg.String("settings", "", "settings.json de Claude Code a modificar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	lanSet := false
	fsg.Visit(func(f *flag.Flag) {
		if f.Name == "lan" {
			lanSet = true
		}
	})
	confirm := func(q string, def bool) bool {
		if *yes {
			return true
		}
		return ask(q, def)
	}

	fmt.Printf("Agent Huddle %s — instalación\n\n", version)
	dir := *dirFlag
	if dir == "" {
		d, err := setup.DefaultDir()
		if err != nil {
			return err
		}
		dir = d
	}
	self, err := selfPath()
	if err != nil {
		return err
	}

	// 1. Program files.
	fmt.Println("1) Programa")
	fmt.Println("   Carpeta:", dir)
	if !setup.SameDir(filepath.Dir(self), dir) {
		if err := runUpdateDiscard(nil); err != nil {
			return err
		}
	}
	wrote, err := setup.Install(self, dir)
	if err != nil {
		return err
	}
	if len(wrote) == 0 {
		fmt.Println("   Ya se está ejecutando desde esa carpeta: no hace falta copiar nada.")
	}
	for _, w := range wrote {
		fmt.Println("   Copiado:", w)
	}
	exe := setup.MainExe(dir)
	hookExe := setup.HookExe(dir)

	// 2. Hooks: dry-run first, then confirmation.
	fmt.Println("\n2) Hooks de Claude Code")
	path := *settings
	if path == "" {
		if path, err = claudeSettingsPath(); err != nil {
			return err
		}
	}
	preview, err := install.Install(path, hookExe, true)
	if err != nil {
		return err
	}
	fmt.Println("   Archivo:", path)
	fmt.Println("   Programa que ejecutará Claude:", hookExe)
	if preview.Unchanged {
		fmt.Println("   " + preview.DescribeChanges())
	} else {
		for _, l := range strings.Split(preview.DescribeChanges(), "\n") {
			fmt.Println("   " + l)
		}
		if others, err := install.ForeignHooks(path); err == nil && len(others) > 0 {
			fmt.Printf("   Se conservan sin cambios %d hook(s) de otros programas:\n", len(others))
			for _, o := range others {
				fmt.Println("     -", o)
			}
		}
		fmt.Println("   Antes de escribir se guarda una copia de seguridad del archivo.")
		if confirm("   ¿Registrar los hooks?", false) {
			res, err := install.Install(path, hookExe, false)
			if err != nil {
				return err
			}
			if res.BackupPath != "" {
				fmt.Println("   Listo. Copia de seguridad:", res.BackupPath)
			} else {
				fmt.Println("   Listo.")
			}
		} else {
			fmt.Println("   No se modificó nada. Podés hacerlo después con: " + setup.Command(exe) + " install-hooks")
		}
	}

	// 3. Shortcuts.
	if setup.ShortcutsSupported && !*noShortcut {
		fmt.Println("\n3) Acceso directo")
		lan := *lanFlag
		if !lanSet && !*yes {
			lan = ask("   ¿Querés ver Huddle también desde el celular (misma red Wi-Fi, con código)?", false)
		}
		where := "en el Escritorio y en el menú Inicio"
		if runtime.GOOS == "darwin" {
			where = "en Aplicaciones, en tu carpeta de usuario"
		}
		if confirm(fmt.Sprintf("   ¿Crear el acceso directo %q %s?", setup.ShortcutName, where), true) {
			paths, err := setup.CreateShortcuts(hookExe, setup.AppArgs(lan), dir)
			if err != nil {
				fmt.Println("   No se pudo crear el acceso directo:", err)
			}
			for _, p := range paths {
				fmt.Println("   Creado:", p)
			}
		}
	}

	fmt.Println("\nInstalación terminada.")
	if setup.ShortcutsSupported {
		fmt.Printf("Abrí Huddle con el acceso directo %q (o: %s app).\n", setup.ShortcutName, hookExe)
	} else {
		fmt.Printf("Abrí Huddle con: %s serve --open\n", exe)
	}
	return nil
}

func runUninstall(args []string) error {
	fsg := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	yes := fsg.Bool("yes", false, "no preguntar")
	settings := fsg.String("settings", "", "settings.json de Claude Code a modificar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	path := *settings
	if path == "" {
		var err error
		if path, err = claudeSettingsPath(); err != nil {
			return err
		}
	}
	preview, err := install.Uninstall(path, true)
	if err != nil {
		return err
	}
	fmt.Println("Archivo:", path)
	fmt.Println(preview.DescribeChanges())
	if !preview.Unchanged && (*yes || ask("¿Quitar los hooks de Agent Huddle? (los de otros programas no se tocan)", false)) {
		res, err := install.Uninstall(path, false)
		if err != nil {
			return err
		}
		if res.BackupPath != "" {
			fmt.Println("Copia de seguridad:", res.BackupPath)
		}
	}
	if *settings == "" {
		for _, t := range install.Targets {
			if t.Provider == install.Claude.Provider {
				continue
			}
			p, err := t.Path()
			if err != nil {
				continue
			}
			inst, _, _, err := t.Status(p)
			if err != nil || len(inst) == 0 {
				continue
			}
			fmt.Printf("\nHooks de %s: %s\n", t.Name, p)
			if *yes || ask("¿Quitarlos también? (los de otros programas no se tocan)", false) {
				res, err := t.Uninstall(p, false)
				if err != nil {
					return err
				}
				fmt.Println(res.DescribeChanges())
			}
		}
	}
	if setup.ShortcutsSupported {
		removed, err := removeShortcuts()
		if err != nil {
			fmt.Println("No se pudieron quitar los accesos directos:", err)
		}
		for _, p := range removed {
			fmt.Println("Acceso directo eliminado:", p)
		}
	}
	dir, _ := setup.DefaultDir()
	data, _ := config.DataDir()
	fmt.Println("\nNo se borraron archivos del programa ni datos. Si querés eliminarlos por completo, cerrá Huddle y borrá:")
	fmt.Println("  ", dir)
	fmt.Println("  ", data, "(historial y configuración)")
	return nil
}
