package update

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type started struct {
	path   string
	reopen bool
}

// managerEnv is a Manager against a fake GitHub with a signed v9.0.0 release, recording every
// installer start and every auto_update write instead of running or saving anything.
type managerEnv struct {
	m       *Manager
	f       *fake
	logPath string
	mu      sync.Mutex
	starts  []started
	auto    bool
	saved   []bool
	now     time.Time
}

func newManagerEnv(t *testing.T, signed bool) *managerEnv {
	t.Helper()
	k := newTestKey(t)
	payload := []byte("MZ v9")
	e := &managerEnv{auto: true, now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	e.f = &fake{installer: payload, sum: hexSum(payload), releases: []map[string]any{{"tag_name": "v9.0.0"}}}
	if signed {
		e.f.sign = func(b []byte) []byte { return k.sign(b, "ED") }
	}
	srv := e.f.start(t)
	lg, logPath := testLog(t)
	e.logPath = logPath
	e.m = &Manager{
		Client:  &Client{API: srv.URL, PublicKey: k.pub, Log: lg},
		Current: "0.5.0",
		Dir:     t.TempDir(),
		AutoUpdate: func() bool {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.auto
		},
		SetAutoUpdate: func(on bool) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.auto = on
			e.saved = append(e.saved, on)
			return nil
		},
		Start: func(path string, reopen bool) error {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.starts = append(e.starts, started{path, reopen})
			return nil
		},
		Now: func() time.Time {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.now
		},
	}
	return e
}

func (e *managerEnv) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func (e *managerEnv) startsCopy() []started {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]started(nil), e.starts...)
}

// S3: the automatic check downloads and verifies in the background, then waits: it announces the
// new version and installs nothing by itself.
func TestManagerDownloadsAndWaitsForTheUser(t *testing.T) {
	e := newManagerEnv(t, true)
	var notified []Status
	e.m.OnChange = func(s Status) { notified = append(notified, s) }
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := e.m.Status()
	if st.State != StateAvailable || st.Version != "9.0.0" || st.Current != "0.5.0" || !st.AutoUpdate {
		t.Fatalf("status %+v", st)
	}
	if len(notified) == 0 || notified[len(notified)-1].State != StateAvailable {
		t.Errorf("no notice: %+v", notified)
	}
	if s := e.startsCopy(); len(s) != 0 {
		t.Fatalf("installed without asking: %+v", s)
	}
	if _, err := os.Stat(e.m.pendingPath()); err != nil {
		t.Fatalf("verified installer not kept: %v", err)
	}
	// A second check for the same version does not download it again.
	if err := e.m.Tick(context.Background()); err != nil || e.f.hits["setup.exe"] != 1 {
		t.Fatalf("downloaded %d times, %v", e.f.hits["setup.exe"], err)
	}
}

// S3: "Actualizar" installs the verified installer and reopens the app.
func TestManagerInstallOnConfirm(t *testing.T) {
	e := newManagerEnv(t, true)
	if err := e.m.Install(); !errors.Is(err, ErrNothingPending) {
		t.Fatalf("nothing pending: %v", err)
	}
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Install(); err != nil {
		t.Fatal(err)
	}
	s := e.startsCopy()
	if len(s) != 1 || !s[0].reopen || !strings.HasSuffix(s[0].path, "AgentHuddle-Setup-9.0.0.exe") {
		t.Fatalf("starts %+v", s)
	}
	if st := e.m.Status(); st.State != StateInstalling {
		t.Errorf("status %+v", st)
	}
	if l := readLog(t, e.logPath); !strings.Contains(l, "instalación") {
		t.Errorf("update.log:\n%s", l)
	}
}

// S3: with an update waiting, quitting the app installs it, without reopening the app.
func TestManagerInstallsOnExit(t *testing.T) {
	e := newManagerEnv(t, true)
	if e.m.OnExit() {
		t.Fatal("installed on exit with nothing pending")
	}
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !e.m.OnExit() {
		t.Fatal("did not install on exit")
	}
	if s := e.startsCopy(); len(s) != 1 || s[0].reopen {
		t.Fatalf("starts %+v", s)
	}
}

// With automatic updates off, a version found with "Buscar actualizaciones" and answered "No" is not
// installed on exit; asking for it still works.
func TestManagerOnExitRespectsAutoOff(t *testing.T) {
	e := newManagerEnv(t, true)
	e.auto = false
	if st, err := e.m.Check(context.Background()); err != nil || st.State != StateAvailable {
		t.Fatalf("%+v %v", st, err)
	}
	if e.m.OnExit() || len(e.startsCopy()) != 0 {
		t.Fatal("installed on exit with automatic updates off")
	}
	if err := e.m.Install(); err != nil {
		t.Fatal(err)
	}
}

// S3: "Posponer" hides the notice and does not install, not even on exit, until the delay passes.
func TestManagerPostpone(t *testing.T) {
	e := newManagerEnv(t, true)
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.m.Postpone()
	if st := e.m.Status(); st.State != StatePostponed || st.Version != "9.0.0" {
		t.Fatalf("status %+v", st)
	}
	if e.m.OnExit() {
		t.Fatal("a postponed update was installed on exit")
	}
	if s := e.startsCopy(); len(s) != 0 {
		t.Fatalf("starts %+v", s)
	}
	e.advance(DefaultPostpone + time.Minute)
	if st := e.m.Status(); st.State != StateAvailable {
		t.Fatalf("after the delay: %+v", st)
	}
	// Explicitly asking to install still works while postponed.
	e.m.Postpone()
	if err := e.m.Install(); err != nil {
		t.Fatal(err)
	}
}

// "Posponer" survives a restart of the app: the version downloaded again after reopening stays
// postponed and is not installed on exit.
func TestManagerPostponeSurvivesRestart(t *testing.T) {
	e := newManagerEnv(t, true)
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.m.Postpone()
	os.Remove(e.m.pendingPath()) // the app deletes old installers when it starts

	again := &Manager{Client: e.m.Client, Current: e.m.Current, Dir: e.m.Dir, AutoUpdate: e.m.AutoUpdate,
		SetAutoUpdate: e.m.SetAutoUpdate, Start: e.m.Start, Now: e.m.Now}
	if err := again.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := again.Status(); st.State != StatePostponed {
		t.Fatalf("after restart: %+v", st)
	}
	if again.OnExit() || len(e.startsCopy()) != 0 {
		t.Fatal("a postponed update was installed on exit after a restart")
	}
	e.advance(DefaultPostpone + time.Minute)
	if st := again.Status(); st.State != StateAvailable {
		t.Fatalf("after the delay: %+v", st)
	}
}

// S3: "No buscar actualizaciones" saves auto_update:false, drops the downloaded installer and
// stops the automatic checks; turning it back on resumes them.
func TestManagerDisable(t *testing.T) {
	e := newManagerEnv(t, true)
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := e.m.pendingPath()
	if err := e.m.SetAuto(false); err != nil {
		t.Fatal(err)
	}
	if len(e.saved) != 1 || e.saved[0] {
		t.Fatalf("saved %v", e.saved)
	}
	if st := e.m.Status(); st.State != StateDisabled || st.AutoUpdate {
		t.Fatalf("status %+v", st)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("downloaded installer kept: %v", err)
	}
	before := e.f.hits["releases"]
	if err := e.m.Tick(context.Background()); err != nil || e.f.hits["releases"] != before {
		t.Fatalf("checked while disabled: %v (%d → %d)", err, before, e.f.hits["releases"])
	}
	if e.m.OnExit() {
		t.Fatal("installed on exit while disabled")
	}
	if err := e.m.SetAuto(true); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Tick(context.Background()); err != nil || e.m.Status().State != StateAvailable {
		t.Fatalf("re-enabled: %v %+v", err, e.m.Status())
	}
}

// Regression: with auto_update:false in config.json the app never looks for updates by itself
// (as before), but "Buscar actualizaciones" still works on request.
func TestManagerAutoUpdateOffNeverChecks(t *testing.T) {
	e := newManagerEnv(t, true)
	e.auto = false
	if err := e.m.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.f.hits["releases"] != 0 || e.m.Status().State != StateDisabled {
		t.Fatalf("checked with auto_update:false: %d, %+v", e.f.hits["releases"], e.m.Status())
	}
	st, err := e.m.Check(context.Background())
	if err != nil || st.State != StateAvailable {
		t.Fatalf("manual check: %+v %v", st, err)
	}
	if s := e.startsCopy(); len(s) != 0 {
		t.Fatalf("manual check installed without asking: %+v", s)
	}
}

// S1 through the manager: an unsigned release is never offered nor installed.
func TestManagerRejectsUnsignedRelease(t *testing.T) {
	e := newManagerEnv(t, false)
	if err := e.m.Tick(context.Background()); !errors.Is(err, ErrNoSignature) {
		t.Fatalf("got %v", err)
	}
	if st := e.m.Status(); st.State != StateIdle {
		t.Fatalf("status %+v", st)
	}
	if e.m.OnExit() || len(e.startsCopy()) != 0 {
		t.Fatal("unsigned release installed")
	}
	if ents, _ := os.ReadDir(e.m.Dir); len(ents) != 0 {
		t.Fatalf("left files: %v", ents)
	}
}

// Up to date: nothing to announce.
func TestManagerUpToDate(t *testing.T) {
	e := newManagerEnv(t, true)
	e.m.Current = "9.0.0"
	st, err := e.m.Check(context.Background())
	if err != nil || st.State != StateIdle || st.Version != "" {
		t.Fatalf("%+v %v", st, err)
	}
}

// Run stops by itself on a development build and when its context ends.
func TestManagerRunStops(t *testing.T) {
	e := newManagerEnv(t, true)
	e.m.Current = "0.5.0-dev"
	done := make(chan struct{})
	go func() { e.m.Run(context.Background(), time.Millisecond, time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run kept going on a dev build")
	}
	e.m.Current = "0.5.0"
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { e.m.Run(ctx, time.Hour, time.Hour); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run ignored its context")
	}
}
