package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// JournalName is the file in the updates folder that says an update is half done. It is written
// before the first executable is moved and removed once the new version passed its healthcheck, or
// once the old one is back. While it exists the app must not open the database or clean up: it
// hands over to "huddle update-recover" (see Apply.Recover), which always goes back.
const JournalName = "apply.json"

const lockName = "apply.lock"

var (
	// ErrLocked: another process is updating or recovering right now.
	ErrLocked = errors.New("hay una actualización en curso")
	// ErrIncomplete: going back could not be finished. The journal stays, so it is tried again.
	ErrIncomplete = errors.New("no se pudo terminar de volver a la versión anterior")
)

// Stages of the journal, each written before the step it names.
const (
	stageKeeping    = "keeping"    // renaming the executables to *.old; the database is untouched
	stageInstalling = "installing" // Setup and healthcheck; the new version may migrate the database
	stageRestoring  = "restoring"  // going back
	stageConfirmed  = "confirmed"  // the new version stays; only the journal is left to remove
)

type journal struct {
	Stage     string `json:"stage"`
	Version   string `json:"version"` // version being replaced
	Setup     string `json:"setup"`
	Backup    string `json:"backup"` // "" = there was no database
	Installed bool   `json:"installed"`
	Reopen    bool   `json:"reopen"`
	Dir       string `json:"dir"` // install folder
}

// Recovered is the outcome of Recover.
type Recovered struct {
	RolledBack bool   // an interrupted update was undone
	Version    string // version that is back ("" if the journal could not be read)
}

// Pending reports whether an interrupted (or running) update still has to be undone in the updates
// folder dir. A journal that only missed its removal after the confirmation does not count.
func Pending(dir string) bool {
	j, err := readJournal(dir)
	return !errors.Is(err, os.ErrNotExist) && (err != nil || j.Stage != stageConfirmed)
}

// PendingInstallDir is the install folder of the interrupted update ("" if it is not known).
func PendingInstallDir(dir string) string {
	j, _ := readJournal(dir)
	return j.Dir
}

// Discard forgets an interrupted update, for an installer that is about to replace the program
// anyway: going back afterwards would undo it or mix two versions. It reports whether there was one,
// and returns ErrLocked if an update or a rescue is still working after wait.
func Discard(dir string, wait time.Duration) (bool, error) {
	unlock, err := Lock(dir, wait)
	if err != nil {
		return false, err
	}
	defer unlock()
	err = os.Remove(filepath.Join(dir, JournalName))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Lock keeps other updates and rescues out of dir until the returned func is called or the process
// ends. It waits up to wait for the current holder and then returns ErrLocked.
func Lock(dir string, wait time.Duration) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		unlock, err := lockFile(filepath.Join(dir, lockName))
		if !errors.Is(err, ErrLocked) || !time.Now().Before(deadline) {
			return unlock, err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func readJournal(dir string) (journal, error) {
	var j journal
	b, err := os.ReadFile(filepath.Join(dir, JournalName))
	if err != nil {
		return j, err
	}
	if err := json.Unmarshal(b, &j); err != nil {
		return journal{}, err
	}
	return j, nil
}

// writeJournal replaces the journal atomically and flushes it to disk, so after a power cut it is
// either the previous one or this one.
func (a *Apply) writeJournal(j journal) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := filepath.Join(a.JournalDir, JournalName+".tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, filepath.Join(a.JournalDir, JournalName))
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("no se pudo anotar la actualización: %w", err)
	}
	return nil
}

// closeJournal ends the update: nothing is left to undo.
func (a *Apply) closeJournal() error {
	if err := os.Remove(filepath.Join(a.JournalDir, JournalName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	a.setResume(false)
	return nil
}

func (a *Apply) setResume(on bool) {
	if a.SetResume == nil {
		return
	}
	if err := a.SetResume(on); err != nil {
		a.logf("no se pudo cambiar la reanudación al iniciar sesión (%v): %v", on, err)
	}
}

// Recover undoes an update that was cut in the middle (power cut, process killed): it puts the
// *.old executables back, restores the database if the new version may have touched it, checks that
// the old version works and only then removes the journal. What is on disk decides, so it can be cut
// and run again. With no journal it changes nothing. At the end the app is opened if Reopen is set
// or the update it undid was going to open it.
func (a *Apply) Recover(ctx context.Context) (Recovered, error) {
	var res Recovered
	unlock, err := Lock(a.JournalDir, orDefault(a.LockWait, DefaultLockWait))
	if err != nil {
		return res, err
	}
	res, err = func() (Recovered, error) {
		defer unlock() // before opening the app, which checks it
		return a.recoverLocked(ctx)
	}()
	if err == nil {
		a.reopen("Agent Huddle")
	}
	return res, err
}

func (a *Apply) recoverLocked(ctx context.Context) (Recovered, error) {
	var res Recovered
	j, err := readJournal(a.JournalDir)
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		a.logf("rescate: no se pudo leer el diario de la actualización: %v", err)
	}
	if j.Stage == stageConfirmed {
		return res, a.closeJournal()
	}
	a.logf("rescate: la actualización de la versión %s quedó a medias (etapa %q)", j.Version, j.Stage)
	if j.Stage == stageInstalling && len(a.oldOnDisk()) == 0 {
		// Another installation replaced the program since then and its database is the good one.
		a.logf("rescate: otra instalación reemplazó el programa; no se cambia nada")
		return res, a.closeJournal()
	}
	if err := a.CloseApp(); err != nil {
		return res, fmt.Errorf("%w: no se pudo cerrar Agent Huddle: %w", ErrIncomplete, err)
	}
	a.Reopen = a.Reopen || j.Reopen
	if err := a.restore(j); err != nil {
		return res, err
	}
	res = Recovered{RolledBack: true, Version: j.Version}
	a.step("check old")
	hctx, cancel := context.WithTimeout(ctx, orDefault(a.HealthTimeout, DefaultHealthTimeout))
	defer cancel()
	if err := a.Run(hctx, a.appExe(), "--healthcheck"); err != nil {
		// Everything is back in place already: trying again would not change it, and the app shows
		// its own error when it is opened.
		a.logf("rescate: la versión anterior no pasó el healthcheck: %v", err)
	}
	a.step("close journal")
	return res, a.closeJournal()
}

// restore puts the old version back and leaves the journal in stageRestoring; the caller removes
// it. Every step can be repeated.
func (a *Apply) restore(j journal) error {
	j.Stage = stageRestoring
	a.step("restore")
	if err := a.writeJournal(j); err != nil {
		return fmt.Errorf("%w: %w", ErrIncomplete, err)
	}
	if err := a.putBack(); err != nil {
		a.logf("reversión: no se pudieron restaurar los ejecutables: %v", err)
		return fmt.Errorf("%w: %w", ErrIncomplete, err)
	}
	a.logf("reversión: ejecutables de la versión %s restaurados", j.Version)
	if !j.Installed {
		return nil // the Setup never ran: the database and the recorded version did not change
	}
	if j.Backup != "" {
		a.step("restore database")
		err := a.RestoreDB(j.Backup)
		switch {
		case errors.Is(err, os.ErrNotExist):
			a.logf("reversión: no está la copia de la base %s; se sigue con la base actual", j.Backup)
		case err != nil:
			a.logf("reversión: no se pudo restaurar la base desde %s: %v", j.Backup, err)
			return fmt.Errorf("%w: base de datos: %w", ErrIncomplete, err)
		default:
			a.logf("reversión: base de datos restaurada desde %s", j.Backup)
		}
		a.step("database restored")
	}
	if a.RestoreVersion != nil && j.Version != "" {
		if err := a.RestoreVersion(j.Version); err != nil {
			a.logf("reversión: no se pudo registrar la versión %s: %v", j.Version, err)
		}
	}
	return nil
}

// oldOnDisk lists the executables that have a *.old.
func (a *Apply) oldOnDisk() []string {
	var out []string
	for _, n := range a.exes() {
		if _, err := os.Stat(filepath.Join(a.InstallDir, n+oldSuffix)); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// syncFile flushes a file another program wrote, so a power cut right after the confirmation
// cannot leave it empty.
func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Sync()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
