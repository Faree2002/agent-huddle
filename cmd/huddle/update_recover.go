package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/update"
)

var (
	// errUpdatePending: an update was cut in the middle and has to be undone before anything opens
	// the database.
	errUpdatePending = errors.New("una actualización quedó a medias: abrí Agent Huddle para volver a la versión anterior")
	// errUpdateRunning: update-apply or update-recover is working right now.
	errUpdateRunning = errors.New("se está actualizando: esperá un momento y volvé a intentarlo")
)

const incompleteMessage = "La actualización falló y no se pudo terminar de volver a la versión anterior. " +
	"Tus datos están a salvo.\n\nCerrá las consolas que tengan «huddle serve» abierto y volvé a abrir Agent Huddle: lo intenta de nuevo."

// checkUpdateState is what every command that opens the database for writing asks first (except
// --healthcheck, which update-apply runs in the middle of an update).
func checkUpdateState(cfg *config.Config) error {
	// A short wait: another program (an antivirus) may hold the lock file for an instant.
	unlock, err := update.Lock(cfg.UpdatesDir(), time.Second)
	if errors.Is(err, update.ErrLocked) {
		return errUpdateRunning
	}
	if err == nil {
		defer unlock()
	}
	if update.Pending(cfg.UpdatesDir()) {
		return errUpdatePending
	}
	return nil
}

// startRecoverFor starts the rescue and returns then, what the caller has to report (nil = nothing).
func startRecoverFor(reopen bool, then error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := startRecover(cfg, reopen); err != nil {
		return err
	}
	return then
}

// startRecover launches "huddle update-recover" from the copy update-apply ran from. If that copy
// is gone or damaged, a new one is made from this program.
func startRecover(cfg *config.Config, reopen bool) error {
	src, err := helperSource()
	if err != nil {
		return err
	}
	dst := helperPath(cfg, src)
	dir := update.PendingInstallDir(cfg.UpdatesDir())
	if dir == "" {
		dir = installDir()
	}
	args := []string{"update-recover", "--install-dir", dir}
	if reopen {
		args = append(args, "--reopen")
	}
	if pathExists(dst) && launchFn(dst, args...) == nil {
		return nil
	}
	if err := os.MkdirAll(cfg.UpdatesDir(), 0o700); err != nil {
		return err
	}
	if err := copyExe(src, dst); err != nil {
		return fmt.Errorf("no se pudo preparar el rescate: %w", err)
	}
	return launchFn(dst, args...)
}

// runUpdateRecover is "huddle update-recover --install-dir D [--reopen]", started by the app when
// it finds an interrupted update, or by Windows at sign-in. See update.Apply.Recover.
func runUpdateRecover(args []string) error {
	fsg := flag.NewFlagSet("update-recover", flag.ContinueOnError)
	dir := fsg.String("install-dir", "", "carpeta de la instalación")
	reopen := fsg.Bool("reopen", false, "abrir la app al terminar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return errors.New("update-recover necesita --install-dir")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	lg, closeLog := openUpdateLog(cfg)
	defer closeLog()
	res, err := newApply(cfg, "", *dir, *reopen, lg.Printf).Recover(context.Background())
	switch {
	case errors.Is(err, update.ErrLocked):
		return nil // someone else is already on it
	case err != nil:
		lg.Printf("rescate: %v", err)
		guiInfo("Agent Huddle", incompleteMessage+"\n\nEl detalle está en:\n   "+filepath.Join(cfg.LogDir(), updateLogName))
	case res.RolledBack:
		guiInfo("Agent Huddle", "Una actualización se cortó antes de terminar. Se volvió a la versión anterior y tu historial está como estaba.\n\n"+
			"Podés actualizar de nuevo desde «Buscar actualizaciones», en el ícono de la bandeja.")
	}
	return err
}

// runUpdateDiscard is "huddle update-discard": what an installer started by the user runs before it
// copies files (see update.Discard).
func runUpdateDiscard(args []string) error {
	fsg := flag.NewFlagSet("update-discard", flag.ContinueOnError)
	timeout := fsg.Duration("timeout", closeTimeout, "espera a que termine una actualización en curso")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	found, err := update.Discard(cfg.UpdatesDir(), *timeout)
	if err != nil || !found {
		return err
	}
	lg, closeLog := openUpdateLog(cfg)
	defer closeLog()
	lg.Printf("había una actualización a medias: se descarta porque se instala otra versión por encima")
	if err := setRecoverAtSignIn(cfg, "", false); err != nil {
		lg.Printf("no se pudo quitar el rescate del inicio de sesión: %v", err)
	}
	return nil
}
