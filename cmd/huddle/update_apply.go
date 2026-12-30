package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// closeTimeout is how long the app gets to quit on its own before update-apply or the installer
// terminates it (by full path) as a last resort.
const closeTimeout = 30 * time.Second

// Replaced in tests.
var (
	startApplyFn = startApply
	launchFn     = launchDetached
)

// startApply hands a verified Setup.exe to "huddle update-apply". update-apply runs from a copy of
// this program in the updates folder, so it can replace the installed files and put them back if
// the new version fails. The copy is huddlew.exe when there is one (no console window).
func startApply(cfg *config.Config, setup string, reopen bool) error {
	src, err := helperSource()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.UpdatesDir(), 0o700); err != nil {
		return err
	}
	dst := helperPath(cfg, src)
	if err := copyExe(src, dst); err != nil {
		return fmt.Errorf("no se pudo preparar la actualización: %w", err)
	}
	args := []string{"update-apply", "--setup", setup, "--install-dir", installDir()}
	if reopen {
		args = append(args, "--reopen")
	}
	return launchFn(dst, args...)
}

// helperSource is the program copied to the updates folder to run update-apply and update-recover:
// huddlew.exe when there is one (no console window), else this one.
func helperSource() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		if w := filepath.Join(filepath.Dir(self), "huddlew.exe"); pathExists(w) {
			return w, nil
		}
	}
	return self, nil
}

func helperPath(cfg *config.Config, src string) string {
	return filepath.Join(cfg.UpdatesDir(), "huddle-update"+filepath.Ext(src))
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func copyExe(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	// The rescue after a power cut runs from this copy.
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// runUpdateApply is "huddle update-apply --setup S --install-dir D [--reopen]" (started by the app
// or by "huddle update", not by hand). See update.Apply for the steps. Everything goes to
// logs\update.log; after a rollback the user is told, since the app looks the same as before.
func runUpdateApply(args []string) error {
	fsg := flag.NewFlagSet("update-apply", flag.ContinueOnError)
	setup := fsg.String("setup", "", "instalador verificado")
	dir := fsg.String("install-dir", "", "carpeta de la instalación")
	reopen := fsg.Bool("reopen", false, "abrir la app al terminar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *setup == "" || *dir == "" {
		return errors.New("update-apply necesita --setup y --install-dir")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	lg, closeLog := openUpdateLog(cfg)
	defer closeLog()
	err = newApply(cfg, *setup, *dir, *reopen, lg.Printf).Do(context.Background())
	if err != nil && *reopen {
		msg := "No se pudo instalar la actualización y se volvió a la versión " + version + ". La base de datos quedó como estaba."
		switch {
		case errors.Is(err, update.ErrLocked):
			msg = "Ya hay una actualización de Agent Huddle en curso."
		case errors.Is(err, update.ErrIncomplete):
			msg = incompleteMessage
		}
		guiInfo("Agent Huddle", msg+"\n\nEl detalle está en:\n   "+filepath.Join(cfg.LogDir(), updateLogName))
	}
	return err
}

// newApply wires update.Apply to the real system: the cooperative close, the database backup in
// backups\huddle-<version>.db, the version recorded by Setup.exe and the processes.
func newApply(cfg *config.Config, setup, dir string, reopen bool, logf func(string, ...any)) *update.Apply {
	return &update.Apply{
		InstallDir: dir,
		AppArgs:    installedAppArgs(),
		Setup:      setup,
		Version:    version,
		Reopen:     reopen,
		CloseApp:   func() error { return closeApp(dir, closeTimeout, logf) },
		BackupDB: func() (string, error) {
			return store.BackupForUpdate(cfg.DBPath(), cfg.BackupDir(), version, logf)
		},
		RestoreDB: func(backup string) error {
			_, err := store.RestoreBackup(cfg.DBPath(), backup, logf)
			return err
		},
		RestoreVersion: func(v string) error { return restoreInstalledVersion(dir, v) },
		Run:            runWait,
		Launch:         launchFn,
		Logf:           logf,
		JournalDir:     cfg.UpdatesDir(),
		SetResume:      func(on bool) error { return setRecoverAtSignIn(cfg, dir, on) },
	}
}

// runCloseApp is "huddle close-app --dir D": what the installer runs instead of taskkill. It
// closes only the app installed in D (see closeApp).
func runCloseApp(args []string) error {
	fsg := flag.NewFlagSet("close-app", flag.ContinueOnError)
	dir := fsg.String("dir", "", "carpeta de la instalación")
	timeout := fsg.Duration("timeout", closeTimeout, "espera antes de terminarla")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("close-app necesita --dir")
	}
	return closeApp(*dir, *timeout, func(f string, a ...any) { fmt.Printf(f+"\n", a...) })
}
