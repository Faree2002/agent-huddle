package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/logfile"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// runUpdate is "huddle update [--check]": looks for a newer release and, on Windows, installs it
// through update-apply (which keeps the old version if the new one fails, and reopens the app).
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
	// Each request has its own limit (update.Client); no overall cap on a slow download.
	ctx := context.Background()
	c, closeLog := newUpdateClient(cfg)
	defer closeLog()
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
	c.Log.Printf("instalación: se inicia %s (pedida con huddle update)", filepath.Base(path))
	return startApplyFn(cfg, path, true)
}

// updateLogName is the updater's own log in logs\, rotated like huddle.log.
const updateLogName = "update.log"

// updateAPI overrides the GitHub API URL (tests only).
var updateAPI = ""

// newUpdateClient returns a GitHub client that writes every step to logs\update.log. If the log
// cannot be opened the updater still works, without a log.
func newUpdateClient(cfg *config.Config) (*update.Client, func()) {
	lg, closeLog := openUpdateLog(cfg)
	return &update.Client{API: updateAPI, Log: lg, Channel: update.Channel(cfg.UpdateChannel)}, closeLog
}

// openUpdateLog opens logs\update.log (a discarding logger if it cannot be opened).
func openUpdateLog(cfg *config.Config) (*log.Logger, func()) {
	w, err := logfile.OpenNamed(cfg.LogDir(), updateLogName, logfile.DefaultMaxSize, logfile.DefaultKeep)
	if err != nil {
		return log.New(io.Discard, "", 0), func() {}
	}
	return log.New(w, "", log.LstdFlags), func() { w.Close() }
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

// cleanAfterUpdate runs at the app's start: it removes the installers of earlier updates and the
// executables a good update kept in installDir (*.old).
func cleanAfterUpdate(cfg *config.Config, installDir string) {
	if update.Pending(cfg.UpdatesDir()) {
		return // the rescue needs both
	}
	cleanUpdates(cfg.UpdatesDir())
	update.CleanOld(installDir)
}

// exitInstall installs a waiting update when the app exits (onExit), except when the installer or
// update-apply asked the app to quit: they are already replacing it.
func exitInstall(quitRequested bool, onExit func() bool) bool {
	if quitRequested {
		return false
	}
	return onExit()
}

// newUpdateManager builds the consented update flow of the Windows app: it checks, downloads and
// verifies in the background, and installs only when the user confirms (then quit is called so
// update-apply can replace the files) or when the app exits. The returned func closes update.log.
func newUpdateManager(cfg *config.Config, quit func()) (*update.Manager, func()) {
	c, closeLog := newUpdateClient(cfg)
	m := &update.Manager{
		Client:        c,
		Current:       version,
		Dir:           cfg.UpdatesDir(),
		AutoUpdate:    cfg.AutoUpdateEnabled,
		SetAutoUpdate: cfg.SaveAutoUpdate,
		Start: func(path string, reopen bool) error {
			if err := startApplyFn(cfg, path, reopen); err != nil {
				return err
			}
			if reopen {
				go quit()
			}
			return nil
		},
	}
	return m, closeLog
}
