package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// runUpdate is "huddle update [--check]": looks for a newer release and, on Windows, installs it
// with the Setup.exe in update mode (silent, reopens the app).
func runUpdate(args []string) error {
	fsg := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fsg.Bool("check", false, "solo informar si hay una versión nueva")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := &update.Client{}
	rel, err := c.Latest(ctx, version)
	if err != nil {
		return err
	}
	if rel == nil {
		fmt.Printf("Agent Huddle %s es la última versión.\n", version)
		return nil
	}
	fmt.Printf("Hay una versión nueva: %s (tenés %s).\n", rel.Version, version)
	if *check {
		return nil
	}
	if runtime.GOOS != "windows" {
		fmt.Println("Descargala desde https://github.com/" + update.Repo + "/releases")
		return nil
	}
	fmt.Println("Descargando y verificando el instalador…")
	path, err := c.Download(ctx, rel, cfg.UpdatesDir())
	if err != nil {
		return err
	}
	fmt.Println("Instalando. Agent Huddle se cierra y se vuelve a abrir solo.")
	return startInstaller(path)
}

// cleanUpdates deletes installers left from earlier updates (keeps nothing: once a version runs,
// its installer is no longer needed).
func cleanUpdates(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".exe") || strings.HasPrefix(e.Name(), ".download-") {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// errUpToDate is returned by checkAndInstall when there is nothing to do.
var errUpToDate = errors.New("ya tenés la última versión")
