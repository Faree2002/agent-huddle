package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Default limits of update-apply's steps.
const (
	DefaultSetupTimeout  = 5 * time.Minute
	DefaultHealthTimeout = 90 * time.Second
)

// SetupArgs are passed to the Setup.exe by update-apply: silent, update mode, keep the user's
// hooks choice, and do not open the app (update-apply opens it after the healthcheck).
var SetupArgs = []string{"/S", "/UPDATE", "/KEEPHOOKS", "/NORUN"}

// oldSuffix marks the previous executables kept during an update.
const oldSuffix = ".old"

// Apply is "huddle update-apply": it replaces the installed program with a verified Setup.exe and
// keeps the previous version if the new one does not work. It runs from a copy of the executable
// in the updates folder, so nothing it needs is replaced while it runs. Steps:
//
//  1. close the app cooperatively (CloseApp);
//  2. back the database up (BackupDB);
//  3. rename the installed executables to *.old (renaming works even if one is running);
//  4. run the Setup silently (Run with SetupArgs);
//  5. run the new app with --healthcheck;
//  6. on failure, put the *.old back, restore the database and the recorded version;
//  7. open the app (new, or old after a rollback) when Reopen is set.
//
// On success the *.old stay until the next start of the app (CleanOld). Every filesystem and
// process step goes through the fields below, so tests can use a fake Setup and a fake app.
type Apply struct {
	InstallDir string   // where the executables live
	Exes       []string // executables to keep; default huddle.exe and huddlew.exe
	AppExe     string   // the app to healthcheck and open; default huddlew.exe
	AppArgs    []string // arguments to open the app with (e.g. "app", "--lan")
	Setup      string   // verified installer
	Version    string   // version being replaced (for the log and RestoreVersion)
	Reopen     bool     // open the app at the end

	CloseApp       func() error
	BackupDB       func() (string, error) // returns the backup path ("" = no database yet)
	RestoreDB      func(backup string) error
	RestoreVersion func(version string) error // optional: undo the version the Setup recorded
	// Run runs a program and waits for it; a non-zero exit is an error.
	Run func(ctx context.Context, exe string, args ...string) error
	// Launch starts a program without waiting.
	Launch func(exe string, args ...string) error
	Logf   func(format string, args ...any)

	SetupTimeout, HealthTimeout time.Duration
}

func (a *Apply) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *Apply) exes() []string {
	if len(a.Exes) > 0 {
		return a.Exes
	}
	return []string{"huddle.exe", "huddlew.exe"}
}

func (a *Apply) appExe() string {
	if a.AppExe != "" {
		return filepath.Join(a.InstallDir, a.AppExe)
	}
	return filepath.Join(a.InstallDir, "huddlew.exe")
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Do runs the whole update. It returns nil only when the new version passed its healthcheck.
func (a *Apply) Do(ctx context.Context) error {
	a.logf("actualización: se reemplaza la versión %s con %s", a.Version, filepath.Base(a.Setup))
	if err := a.CloseApp(); err != nil {
		a.logf("actualización cancelada: no se pudo cerrar la app: %v", err)
		return fmt.Errorf("no se pudo cerrar Agent Huddle: %w", err)
	}
	backup, err := a.BackupDB()
	if err != nil {
		a.logf("actualización cancelada: no se pudo respaldar la base: %v", err)
		a.reopen("la versión anterior")
		return fmt.Errorf("no se pudo respaldar la base de datos: %w", err)
	}
	kept, err := a.keepOld()
	if err != nil {
		a.logf("actualización cancelada: no se pudieron apartar los ejecutables: %v", err)
		a.putBack(kept)
		a.reopen("la versión anterior")
		return err
	}
	if err := a.install(ctx); err != nil {
		return a.rollback(err, kept, backup)
	}
	a.logf("actualización correcta: la versión nueva pasó el healthcheck")
	a.reopen("la versión nueva")
	return nil
}

// install runs the Setup and the new version's healthcheck.
func (a *Apply) install(ctx context.Context) error {
	sctx, cancel := context.WithTimeout(ctx, orDefault(a.SetupTimeout, DefaultSetupTimeout))
	err := a.Run(sctx, a.Setup, SetupArgs...)
	cancel()
	if err != nil {
		return fmt.Errorf("el instalador falló: %w", err)
	}
	for _, n := range a.exes() {
		if _, err := os.Stat(filepath.Join(a.InstallDir, n)); err != nil {
			return fmt.Errorf("el instalador no dejó %s", n)
		}
	}
	hctx, cancel := context.WithTimeout(ctx, orDefault(a.HealthTimeout, DefaultHealthTimeout))
	defer cancel()
	if err := a.Run(hctx, a.appExe(), "--healthcheck"); err != nil {
		return fmt.Errorf("la versión nueva no pasó el healthcheck: %w", err)
	}
	return nil
}

// keepOld renames each installed executable to *.old and returns the ones it renamed.
func (a *Apply) keepOld() ([]string, error) {
	var kept []string
	for _, n := range a.exes() {
		cur := filepath.Join(a.InstallDir, n)
		if _, err := os.Stat(cur); errors.Is(err, os.ErrNotExist) {
			continue
		}
		old := cur + oldSuffix
		if err := moveAside(old); err != nil {
			return kept, err
		}
		if err := os.Rename(cur, old); err != nil {
			return kept, err
		}
		kept = append(kept, n)
	}
	return kept, nil
}

// moveAside makes room at path: a leftover from an earlier update is removed or, if it is still
// running (Windows cannot delete it then), renamed out of the way.
func moveAside(path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.Remove(path); err == nil {
		return nil
	}
	return os.Rename(path, fmt.Sprintf("%s.failed-%d", strings.TrimSuffix(path, oldSuffix), time.Now().UnixNano()))
}

// putBack restores the *.old of the given executables over whatever the Setup left.
func (a *Apply) putBack(kept []string) error {
	var errs []error
	for _, n := range kept {
		cur := filepath.Join(a.InstallDir, n)
		if err := moveAside(cur); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(cur+oldSuffix, cur); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (a *Apply) rollback(cause error, kept []string, backup string) error {
	a.logf("reversión: %v", cause)
	errs := []error{cause}
	if err := a.putBack(kept); err != nil {
		a.logf("reversión: no se pudieron restaurar los ejecutables: %v", err)
		errs = append(errs, err)
	} else {
		a.logf("reversión: ejecutables de la versión %s restaurados", a.Version)
	}
	if backup != "" {
		if err := a.RestoreDB(backup); err != nil {
			a.logf("reversión: no se pudo restaurar la base desde %s: %v", backup, err)
			errs = append(errs, err)
		} else {
			a.logf("reversión: base de datos restaurada desde %s", backup)
		}
	}
	if a.RestoreVersion != nil {
		if err := a.RestoreVersion(a.Version); err != nil {
			a.logf("reversión: no se pudo registrar la versión %s: %v", a.Version, err)
		}
	}
	a.reopen("la versión anterior")
	return errors.Join(errs...)
}

func (a *Apply) reopen(which string) {
	if !a.Reopen || a.Launch == nil {
		return
	}
	if err := a.Launch(a.appExe(), a.AppArgs...); err != nil {
		a.logf("no se pudo abrir %s: %v", which, err)
		return
	}
	a.logf("se abrió %s", which)
}

// CleanOld removes the executables a good update kept (*.old) and leftovers set aside
// (*.failed-*). Files still in use stay until a later start.
func CleanOld(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		n := e.Name()
		if e.IsDir() || !strings.HasPrefix(strings.ToLower(n), "huddle") {
			continue
		}
		if strings.HasSuffix(n, ".exe"+oldSuffix) || strings.Contains(n, ".exe.failed-") {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}
