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
	DefaultLockWait      = 5 * time.Second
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
//  3. write the journal (JournalName) and rename the installed executables to *.old (renaming works
//     even if one is running);
//  4. run the Setup silently (Run with SetupArgs);
//  5. run the new app with --healthcheck;
//  6. on failure, put the *.old back, restore the database and the recorded version;
//  7. remove the journal and open the app (new, or old after a rollback) when Reopen is set.
//
// If the process is cut between 3 and 7, Recover goes back to the old version. On success the *.old
// stay until the next start of the app (CleanOld). Every filesystem and process step goes through
// the fields below, so tests can use a fake Setup and a fake app.
type Apply struct {
	InstallDir string   // where the executables live
	Exes       []string // executables to keep; default huddle.exe and huddlew.exe
	AppExe     string   // the app to healthcheck and open; default huddlew.exe
	AppArgs    []string // arguments to open the app with (e.g. "app", "--lan")
	Setup      string   // verified installer
	Version    string   // version being replaced (for the log and RestoreVersion)
	Reopen     bool     // open the app at the end
	JournalDir string   // the updates folder: journal and lock

	CloseApp       func() error
	BackupDB       func() (string, error) // returns the backup path ("" = no database yet)
	RestoreDB      func(backup string) error
	RestoreVersion func(version string) error // optional: undo the version the Setup recorded
	// Run runs a program and waits for it; a non-zero exit is an error.
	Run func(ctx context.Context, exe string, args ...string) error
	// Launch starts a program without waiting.
	Launch func(exe string, args ...string) error
	// SetResume registers (or removes) the rescue to run at the next sign-in; optional.
	SetResume func(on bool) error
	// Step is called around every step (tests cut the update there); optional.
	Step func(name string)
	Logf func(format string, args ...any)

	SetupTimeout, HealthTimeout, LockWait time.Duration
}

func (a *Apply) logf(format string, args ...any) {
	if a.Logf != nil {
		a.Logf(format, args...)
	}
}

func (a *Apply) step(name string) {
	if a.Step != nil {
		a.Step(name)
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
	if a.JournalDir == "" {
		return errors.New("falta la carpeta del diario de la actualización")
	}
	unlock, err := Lock(a.JournalDir, orDefault(a.LockWait, DefaultLockWait))
	if err != nil {
		return err
	}
	open, err := func() (string, error) {
		defer unlock() // before opening the app, which checks it
		return a.doLocked(ctx)
	}()
	if open != "" {
		a.reopen(open)
	}
	return err
}

// doLocked returns which version to open ("" = none).
func (a *Apply) doLocked(ctx context.Context) (open string, err error) {
	const oldVersion = "la versión anterior"
	if Pending(a.JournalDir) {
		if _, err := a.recoverLocked(ctx); err != nil {
			return "", err
		}
		return oldVersion, errors.New("había una actualización a medias: se volvió a la versión anterior")
	}
	a.logf("actualización: se reemplaza la versión %s con %s", a.Version, filepath.Base(a.Setup))
	a.step("close app")
	if err := a.CloseApp(); err != nil {
		a.logf("actualización cancelada: no se pudo cerrar la app: %v", err)
		return "", fmt.Errorf("no se pudo cerrar Agent Huddle: %w", err)
	}
	a.step("backup")
	backup, err := a.BackupDB()
	if err != nil {
		a.logf("actualización cancelada: no se pudo respaldar la base: %v", err)
		return oldVersion, fmt.Errorf("no se pudo respaldar la base de datos: %w", err)
	}
	a.step("clear old")
	// From the journal on, any *.old is the version being replaced: leftovers must go first.
	for _, n := range a.exes() {
		if err := moveAside(filepath.Join(a.InstallDir, n+oldSuffix)); err != nil {
			a.logf("actualización cancelada: no se pudieron apartar los ejecutables: %v", err)
			return oldVersion, err
		}
	}
	a.step("journal")
	a.setResume(true)
	j := journal{Stage: stageKeeping, Version: a.Version, Setup: a.Setup, Backup: backup, Reopen: a.Reopen, Dir: a.InstallDir}
	if err := a.writeJournal(j); err != nil {
		a.logf("actualización cancelada: %v", err)
		a.setResume(false)
		return oldVersion, err
	}
	a.step("journal written")
	if err := a.keepOld(); err != nil {
		return a.rollback(fmt.Errorf("no se pudieron apartar los ejecutables: %w", err), j)
	}
	j.Stage, j.Installed = stageInstalling, true
	if err := a.writeJournal(j); err != nil {
		j.Installed = false
		return a.rollback(err, j)
	}
	if err := a.install(ctx); err != nil {
		return a.rollback(err, j)
	}
	a.step("confirm")
	done := j
	done.Stage = stageConfirmed
	if err := a.writeJournal(done); err != nil {
		return a.rollback(err, j)
	}
	a.step("confirmed")
	if err := a.closeJournal(); err != nil {
		a.logf("no se pudo borrar el diario de la actualización (no afecta a la versión nueva): %v", err)
	}
	a.logf("actualización correcta: la versión nueva pasó el healthcheck")
	return "la versión nueva", nil
}

// install runs the Setup and the new version's healthcheck.
func (a *Apply) install(ctx context.Context) error {
	sctx, cancel := context.WithTimeout(ctx, orDefault(a.SetupTimeout, DefaultSetupTimeout))
	a.step("setup")
	err := a.Run(sctx, a.Setup, SetupArgs...)
	cancel()
	a.step("setup done")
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
	a.step("healthcheck")
	if err := a.Run(hctx, a.appExe(), "--healthcheck"); err != nil {
		return fmt.Errorf("la versión nueva no pasó el healthcheck: %w", err)
	}
	a.step("healthcheck done")
	for _, n := range a.exes() {
		if err := syncFile(filepath.Join(a.InstallDir, n)); err != nil {
			a.logf("no se pudo forzar la escritura de %s: %v", n, err)
		}
	}
	return nil
}

// keepOld renames each installed executable to *.old.
func (a *Apply) keepOld() error {
	for _, n := range a.exes() {
		cur := filepath.Join(a.InstallDir, n)
		if _, err := os.Stat(cur); errors.Is(err, os.ErrNotExist) {
			continue
		}
		a.step("rename " + n)
		if err := os.Rename(cur, cur+oldSuffix); err != nil {
			return err
		}
		a.step("renamed " + n)
	}
	return nil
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

// putBack restores every *.old on disk over whatever the Setup left. An executable that is still
// closing cannot be replaced for a moment, so each one is tried for a few seconds.
func (a *Apply) putBack() error {
	var errs []error
	for _, n := range a.oldOnDisk() {
		cur := filepath.Join(a.InstallDir, n)
		a.step("put back " + n)
		var err error
		for try := 0; try < 10; try++ {
			if try > 0 {
				time.Sleep(300 * time.Millisecond)
			}
			// Straight over the new one when possible, so the program is never missing.
			if err = os.Rename(cur+oldSuffix, cur); err == nil {
				break
			}
			if merr := moveAside(cur); merr != nil {
				err = merr
				continue
			}
			if err = os.Rename(cur+oldSuffix, cur); err == nil {
				break
			}
		}
		if err != nil {
			errs = append(errs, err)
		}
		a.step("put back done " + n)
	}
	return errors.Join(errs...)
}

// rollback undoes a failed update. If it cannot finish, the journal stays and nothing is opened: the
// next start of the app (or sign-in) tries again.
func (a *Apply) rollback(cause error, j journal) (open string, err error) {
	a.logf("reversión: %v", cause)
	if err := a.restore(j); err != nil {
		return "", errors.Join(cause, err)
	}
	if err := a.closeJournal(); err != nil {
		return "", errors.Join(cause, fmt.Errorf("%w: %w", ErrIncomplete, err))
	}
	return "la versión anterior", cause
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
