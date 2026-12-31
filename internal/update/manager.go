package update

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// State of the update offered to the user.
type State string

const (
	// StateIdle: nothing to install.
	StateIdle State = "idle"
	// StateAvailable: a new version is downloaded and verified; waiting for the user.
	StateAvailable State = "available"
	// StatePostponed: the user chose "Posponer"; the notice comes back after a delay.
	StatePostponed State = "postponed"
	// StateDisabled: "No buscar actualizaciones" (auto_update:false).
	StateDisabled State = "disabled"
	// StateInstalling: the installer was started.
	StateInstalling State = "installing"
)

// DefaultPostpone is how long "Posponer" hides the notice.
const DefaultPostpone = 24 * time.Hour

// ErrNothingPending: there is no verified installer to run.
var ErrNothingPending = errors.New("no hay una actualización descargada y verificada")

// Status is what the interface and the tray show.
type Status struct {
	State      State  `json:"state"`
	Current    string `json:"current"`
	Version    string `json:"version,omitempty"`
	AutoUpdate bool   `json:"auto_update"`
}

// Manager runs the consented update flow: look for a new version in the background, download it
// and verify it (signature and SHA-256), announce it, and install it only when the user confirms
// ("Actualizar") or quits the app. "Posponer" hides it for a while; "No buscar actualizaciones"
// turns automatic checks off (auto_update:false).
type Manager struct {
	Client  *Client
	Current string // running version
	Dir     string // where the verified installer waits
	// AutoUpdate reports the auto_update setting; SetAutoUpdate persists it.
	AutoUpdate    func() bool
	SetAutoUpdate func(on bool) error
	// Start runs the installer. reopen=true when the app must come back after installing
	// (confirmed from the UI or tray); false when installing on exit.
	Start func(path string, reopen bool) error
	// OnChange is called after every state change (tray, notices). Optional.
	OnChange func(Status)
	// PostponeFor defaults to DefaultPostpone; Now to time.Now (tests).
	PostponeFor time.Duration
	Now         func() time.Time

	checkMu sync.Mutex // one check at a time (automatic and from the tray)

	mu             sync.Mutex
	version        string // pending version ("" = none)
	path           string // its verified installer
	postponedUntil time.Time
	installing     bool
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) auto() bool { return m.AutoUpdate == nil || m.AutoUpdate() }

func (m *Manager) logf(format string, args ...any) {
	if m.Client != nil {
		m.Client.logf(format, args...)
	}
}

// pendingPath is the verified installer waiting for the user ("" when none).
func (m *Manager) pendingPath() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.path
}

// Status returns the current state.
func (m *Manager) Status() Status {
	auto := m.auto()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked(auto)
}

func (m *Manager) statusLocked(auto bool) Status {
	s := Status{State: StateIdle, Current: m.Current, AutoUpdate: auto}
	switch {
	case m.installing:
		s.State, s.Version = StateInstalling, m.version
	case m.version != "" && m.now().Before(m.postponedUntil):
		s.State, s.Version = StatePostponed, m.version
	case m.version != "":
		s.State, s.Version = StateAvailable, m.version
	case !auto:
		s.State = StateDisabled
	}
	return s
}

func (m *Manager) changed() {
	if m.OnChange != nil {
		m.OnChange(m.Status())
	}
}

// Tick is one automatic check: nothing at all while auto_update is off.
func (m *Manager) Tick(ctx context.Context) error {
	if !m.auto() {
		return nil
	}
	_, err := m.Check(ctx)
	return err
}

// Check looks for a newer version and, when there is one, downloads and verifies it. It never
// installs. It works with auto_update off too ("Buscar actualizaciones" on request).
func (m *Manager) Check(ctx context.Context) (Status, error) {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	rel, err := m.Client.Latest(ctx, m.Current)
	if err != nil || rel == nil {
		return m.Status(), err
	}
	m.mu.Lock()
	have := m.version == rel.Version && m.path != ""
	m.mu.Unlock()
	if have {
		if _, err := os.Stat(m.pendingPath()); err == nil {
			return m.Status(), nil
		}
	}
	path, err := m.Client.Download(ctx, rel, m.Dir)
	if err != nil {
		return m.Status(), err
	}
	// A "Posponer" given before a restart still holds for this same version.
	until := m.savedPostpone(rel.Version)
	m.mu.Lock()
	old := m.path
	m.version, m.path, m.postponedUntil = rel.Version, path, until
	m.mu.Unlock()
	if old != "" && old != path {
		_ = os.Remove(old)
	}
	m.logf("aviso: versión %s lista para instalar; se espera la confirmación del usuario", rel.Version)
	m.changed()
	return m.Status(), nil
}

// Install runs the verified installer now and reopens the app afterwards ("Actualizar").
func (m *Manager) Install() error { return m.start(true, "confirmada por el usuario") }

// OnExit installs a waiting update when the app quits, unless it was postponed or automatic updates
// are off (then only Install does it). It reports whether the installer was started.
func (m *Manager) OnExit() bool {
	if st := m.Status(); st.State != StateAvailable || !st.AutoUpdate {
		return false
	}
	return m.start(false, "al salir de la app") == nil
}

func (m *Manager) start(reopen bool, why string) error {
	m.mu.Lock()
	if m.path == "" || m.installing {
		m.mu.Unlock()
		return ErrNothingPending
	}
	path, ver := m.path, m.version
	m.installing = true
	m.mu.Unlock()
	m.logf("instalación: versión %s (%s): se inicia %s", ver, why, filepath.Base(path))
	err := errors.New("no se puede iniciar el instalador")
	if m.Start != nil {
		err = m.Start(path, reopen)
	}
	if err != nil {
		m.logf("instalación fallida: %v", err)
		m.mu.Lock()
		m.installing = false
		m.mu.Unlock()
	}
	m.changed()
	return err
}

// Postpone hides the notice and skips the install on exit for PostponeFor.
func (m *Manager) Postpone() {
	d := m.PostponeFor
	if d <= 0 {
		d = DefaultPostpone
	}
	m.mu.Lock()
	if m.version == "" {
		m.mu.Unlock()
		return
	}
	m.postponedUntil = m.now().Add(d)
	ver, until := m.version, m.postponedUntil
	m.mu.Unlock()
	m.savePostpone(ver, until)
	m.logf("aviso: versión %s pospuesta %s", ver, d)
	m.changed()
}

// postponeFile keeps "Posponer" across restarts (the installer itself is deleted on start).
const postponeFile = "postponed.json"

type postponed struct {
	Version string    `json:"version"`
	Until   time.Time `json:"until"`
}

func (m *Manager) savePostpone(ver string, until time.Time) {
	b, _ := json.Marshal(postponed{ver, until})
	if err := os.MkdirAll(m.Dir, 0o700); err == nil {
		_ = os.WriteFile(filepath.Join(m.Dir, postponeFile), b, 0o600)
	}
}

func (m *Manager) clearPostpone() { _ = os.Remove(filepath.Join(m.Dir, postponeFile)) }

// savedPostpone returns when a saved "Posponer" for ver ends (zero when there is none). A saved
// postponement of another version no longer applies and is dropped.
func (m *Manager) savedPostpone(ver string) time.Time {
	b, err := os.ReadFile(filepath.Join(m.Dir, postponeFile))
	if err != nil {
		return time.Time{}
	}
	var p postponed
	if json.Unmarshal(b, &p) != nil || p.Version != ver {
		m.clearPostpone()
		return time.Time{}
	}
	return p.Until
}

// SetAuto turns automatic checks on or off and saves it (auto_update). Turning it off ("No
// buscar actualizaciones") also drops the downloaded installer.
func (m *Manager) SetAuto(on bool) error {
	if m.SetAutoUpdate == nil {
		return errors.New("no se puede guardar auto_update")
	}
	if err := m.SetAutoUpdate(on); err != nil {
		return err
	}
	if on {
		m.logf("actualizaciones automáticas: activadas")
	} else {
		m.mu.Lock()
		path := m.path
		if !m.installing {
			m.version, m.path, m.postponedUntil = "", "", time.Time{}
		}
		m.mu.Unlock()
		if path != "" && m.pendingPath() == "" {
			_ = os.Remove(path)
		}
		m.clearPostpone()
		m.logf("actualizaciones automáticas: desactivadas por el usuario")
	}
	m.changed()
	return nil
}

// Run checks after first and then every interval until ctx ends. It stops for good on a
// development build. Failed checks (offline, rejected release) are logged and retried later.
func (m *Manager) Run(ctx context.Context, first, every time.Duration) {
	wait := first
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = every
		if err := m.Tick(ctx); errors.Is(err, ErrDevBuild) {
			return
		}
	}
}
