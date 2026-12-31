package main

import (
	"errors"
	"flag"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

// inInstallerApp reports whether this program is the one inside the downloaded installer
// (scripts/build-macos-app.sh), which macOS starts without arguments.
func inInstallerApp() bool {
	self, err := selfPath()
	return err == nil && strings.Contains(self, ".app/Contents/MacOS/")
}

// runInstallerApp installs Agent Huddle with dialogs instead of a terminal and opens it. It does
// not touch the AI tools: the user connects them in Ajustes → Proveedores.
func runInstallerApp(args []string) error {
	fsg := flag.NewFlagSet("install-app", flag.ContinueOnError)
	yes := fsg.Bool("yes", false, "no preguntar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if !*yes && !macDialog("Agent Huddle "+version+"\n\nSe instala solo para tu usuario, en tu carpeta Aplicaciones. No cambia la configuración de tus IAs: después las conectás con un botón.", "Cancelar", "Instalar") {
		return nil
	}
	err := installApp()
	if err != nil && !*yes {
		macDialog("No se pudo instalar Agent Huddle:\n\n"+err.Error(), "Cerrar")
	}
	return err
}

func installApp() error {
	self, err := selfPath()
	if err != nil {
		return err
	}
	dir, err := setup.DefaultDir()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// An open Agent Huddle would keep running the previous version.
	if err := setup.QuitApp(); err != nil {
		return err
	}
	for i := 0; healthy(cfg.Port); i++ {
		if i == 40 {
			return errors.New("Agent Huddle sigue abierto: cerralo y volvé a abrir el instalador")
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := runUpdateDiscard(nil); err != nil {
		return err
	}
	if _, err := setup.Install(self, dir); err != nil {
		return err
	}
	paths, err := setup.CreateShortcuts(setup.HookExe(dir), setup.AppArgs(false), dir)
	if err != nil {
		return err
	}
	for _, p := range paths {
		if err := openInstalled(p, cfg.Port); err != nil {
			return fmt.Errorf("se instaló, pero no se pudo abrir: %w. Abrilo desde tu carpeta Aplicaciones", err)
		}
	}
	return nil
}

// openInstalled opens the app and waits until it answers. It tries twice: macOS may still be
// closing the previous one, and then "open" starts nothing, with or without an error.
func openInstalled(app string, port int) error {
	var last error
	for range 2 {
		out, err := exec.Command("open", app).CombinedOutput()
		if last = errors.New("no respondió"); err != nil {
			last = errors.New(strings.TrimSpace(string(out)))
		}
		for range 40 {
			if healthy(port) {
				return nil
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	return last
}

// macDialog shows a dialog and reports whether the last button was pressed. The text goes as an
// argument, never inside the script.
func macDialog(text string, buttons ...string) bool {
	last := buttons[len(buttons)-1]
	script := `on run argv
	activate
	set r to display dialog (item 1 of argv) with title "Agent Huddle" buttons (items 2 thru -1 of argv) default button (item -1 of argv)
	return button returned of r
end run`
	out, err := exec.Command("osascript", append([]string{"-e", script, text}, buttons...)...).Output()
	return err == nil && strings.TrimSpace(string(out)) == last
}
