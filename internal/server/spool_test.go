package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/store"
)

func spoolEnv(t *testing.T) (*Server, *config.Config, *store.Store) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	cfg, _ := config.Load()
	_ = cfg.EnsureDirs()
	st, err := store.Open(filepath.Join(home, "h.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(cfg, st, "x", nil, "test", log.New(io.Discard, "", 0)), cfg, st
}

func writeSpool(t *testing.T, cfg *config.Config, name, session string) {
	t.Helper()
	body := envelope(fmt.Sprintf(`{"session_id":%q,"hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`, session))
	if err := os.WriteFile(filepath.Join(cfg.SpoolDir(), name), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func spoolNames(t *testing.T, dir string) []string {
	t.Helper()
	ents, _ := os.ReadDir(dir)
	var out []string
	for _, e := range ents {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

type transientErr struct{}

func (transientErr) Error() string { return "disk full" }
func (transientErr) Code() int     { return 13 } // SQLITE_FULL

// S5: a file that always fails goes to quarantine after a few attempts and does not block the rest.
func TestPoisonSpoolFileIsQuarantined(t *testing.T) {
	s, cfg, st := spoolEnv(t)
	writeSpool(t, cfg, "001.json", "poison")
	writeSpool(t, cfg, "002.json", "ok-b")
	writeSpool(t, cfg, "003.json", "ok-c")
	real := s.ingestFn
	s.ingestFn = func(env core.Envelope, origin string) error {
		if bytes.Contains(env.Payload, []byte("poison")) {
			return errors.New("aplicando: dato inválido")
		}
		return real(env, origin)
	}
	s.drainSpool()
	if got := spoolNames(t, cfg.SpoolDir()); len(got) != 1 || got[0] != "001.json" {
		t.Fatalf("after 1st cycle the good files must be ingested, left: %v", got)
	}
	for _, id := range []string{"ok-b", "ok-c"} {
		if ev, _ := st.Events(store.EventFilter{SessionID: id}); len(ev) != 1 {
			t.Errorf("%s not ingested", id)
		}
	}
	for i := 1; i < maxSpoolAttempts; i++ {
		s.drainSpool()
	}
	if got := spoolNames(t, cfg.SpoolDir()); len(got) != 0 {
		t.Errorf("poison file still in the spool: %v", got)
	}
	if got := spoolNames(t, filepath.Join(cfg.SpoolDir(), "bad")); len(got) != 1 || got[0] != "001.json" {
		t.Errorf("poison file not quarantined: %v", got)
	}
}

// S5: a storage outage (disk full) keeps every file for later and quarantines nothing.
func TestTransientErrorKeepsSpool(t *testing.T) {
	s, cfg, _ := spoolEnv(t)
	writeSpool(t, cfg, "001.json", "a")
	writeSpool(t, cfg, "002.json", "b")
	var calls int
	s.ingestFn = func(core.Envelope, string) error { calls++; return fmt.Errorf("aplicando: %w", transientErr{}) }
	for i := 0; i < maxSpoolAttempts+2; i++ {
		s.drainSpool()
	}
	if got := spoolNames(t, cfg.SpoolDir()); len(got) != 2 {
		t.Errorf("spool should keep both files, has %v", got)
	}
	if got := spoolNames(t, filepath.Join(cfg.SpoolDir(), "bad")); len(got) != 0 {
		t.Errorf("nothing should be quarantined during an outage: %v", got)
	}
	if calls != maxSpoolAttempts+2 {
		t.Errorf("each cycle should stop at the first outage error: %d calls", calls)
	}
}

// S5: two drains never run at the same time.
func TestDrainsDoNotOverlap(t *testing.T) {
	s, cfg, _ := spoolEnv(t)
	writeSpool(t, cfg, "001.json", "a")
	release := make(chan struct{})
	var calls atomic.Int32
	s.ingestFn = func(core.Envelope, string) error { calls.Add(1); <-release; return nil }
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.drainSpool() }()
	for calls.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	done := make(chan struct{})
	go func() { s.drainSpool(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("second drain waited for the first one")
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("file ingested %d times", calls.Load())
	}
}

// S5: HTTP is served while a big spool is still being drained.
func TestServesBeforeSpoolIsDrained(t *testing.T) {
	s, cfg, _ := spoolEnv(t)
	writeSpool(t, cfg, "001.json", "slow")
	release := make(chan struct{})
	defer close(release)
	s.ingestFn = func(core.Envelope, string) error { <-release; return nil }
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Cfg.Port = ln.Addr().(*net.TCPAddr).Port
	go s.Run(ln)
	t.Cleanup(func() { s.Stop(); ln.Close() })
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", s.Cfg.Port))
	if err != nil {
		t.Fatalf("server not answering while the spool drains: %v", err)
	}
	resp.Body.Close()
}

// Doctor reuses the drain's quarantine: the file moves to spool/bad intact, never deleted.
func TestQuarantineSpoolMovesToBad(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.json")
	if err := os.WriteFile(p, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if SpoolEntryValid([]byte("{broken")) {
		t.Error("invalid JSON must not be a valid spool entry")
	}
	if !SpoolEntryValid(envelope(`{"session_id":"s"}`)) {
		t.Error("an envelope must be a valid spool entry")
	}
	if err := QuarantineSpool(dir, "x.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("file still in the spool: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "bad", "x.json")); err != nil || string(b) != "{broken" {
		t.Errorf("quarantined file = %q, %v", b, err)
	}
}
