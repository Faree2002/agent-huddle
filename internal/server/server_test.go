package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agenthuddle/internal/config"
	"agenthuddle/internal/hookcli"
	"agenthuddle/internal/projects"
	"agenthuddle/internal/store"
)

type env struct {
	srv  *Server
	base string
	cfg  *config.Config
}

func start(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	t.Setenv("AGENT_HUDDLE_PORT", itoa(port))
	cfg, _ := config.Load()
	_ = cfg.EnsureDirs()
	tok, _ := cfg.Token(true)
	r := projects.NewResolver()
	r.Git = func(ctx context.Context, dir string, args ...string) (string, error) { return "", errors.New("no git") }
	st, err := store.Open(filepath.Join(home, "h.db"), r)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, st, tok, nil, "test", log.New(io.Discard, "", 0))
	go s.Run(ln)
	t.Cleanup(func() { s.Stop(); ln.Close(); st.Close() })
	return &env{srv: s, base: "http://127.0.0.1:" + itoa(port), cfg: cfg}
}

func itoa(i int) string { return strconv.Itoa(i) }

func envelope(payload string) []byte {
	b, _ := json.Marshal(hookcli.Envelope{V: 1, HookTS: time.Now().UnixNano(), Payload: json.RawMessage(payload)})
	return b
}

func TestIngestRequiresToken(t *testing.T) {
	e := start(t)
	resp, err := http.Post(e.base+"/api/ingest", "application/json", bytes.NewReader(envelope(`{"session_id":"a","hook_event_name":"Stop"}`)))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d", resp.StatusCode)
	}
}

func TestHostHeaderBlocked(t *testing.T) {
	e := start(t)
	req, _ := http.NewRequest("GET", e.base+"/api/snapshot", nil)
	req.Host = "evil.example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("DNS-rebinding host allowed: %d", resp.StatusCode)
	}
}

func TestLabelRequiresSameOrigin(t *testing.T) {
	e := start(t)
	body := `{"session_id":"x","agent_id":"main","alias":"a"}`
	req, _ := http.NewRequest("POST", e.base+"/api/agents/label", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://evil.example.com")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin label allowed: %d", resp.StatusCode)
	}
}

// End to end: the real hook forwarder → server → SSE stream.
func TestHookForwarderToSSE(t *testing.T) {
	e := start(t)
	req, _ := http.NewRequest("GET", e.base+"/api/stream", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rd := bufio.NewReader(resp.Body)
	waitFor(t, rd, "event: hello")

	hookcli.Run(strings.NewReader(`{"session_id":"sse1","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Bash","tool_use_id":"t","tool_input":{"command":"go test ./..."},"tool_response":{"stdout":"HUGE"}}`), nil)
	if ents, _ := os.ReadDir(e.cfg.SpoolDir()); len(ents) != 0 {
		b, _ := os.ReadFile(filepath.Join(e.cfg.SpoolDir(), ents[0].Name()))
		t.Fatalf("event was spooled instead of delivered: %s", b)
	}
	line := waitFor(t, rd, `data: {"agents"`)
	var msg map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &msg); err != nil {
		t.Fatal(err)
	}
	agents := msg["agents"].([]any)
	if agents[0].(map[string]any)["state"] != "tool" {
		t.Errorf("state %v", agents[0])
	}
	// nothing spooled: it was delivered live
	if ents, _ := os.ReadDir(e.cfg.SpoolDir()); len(ents) != 0 {
		t.Errorf("spool not empty: %d", len(ents))
	}
}

func TestSpoolWhenServerDown(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", home)
	t.Setenv("AGENT_HUDDLE_PORT", "1") // nothing listens there
	cfg, _ := config.Load()
	_, _ = cfg.Token(true)
	hookcli.Run(strings.NewReader(`{"session_id":"off","hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`), nil)
	ents, _ := os.ReadDir(cfg.SpoolDir())
	if len(ents) != 1 {
		t.Fatalf("spooled %d", len(ents))
	}
	// Server comes up: spool is drained and marked as deferred.
	st, _ := store.Open(filepath.Join(home, "h.db"), nil)
	defer st.Close()
	s := New(cfg, st, "x", nil, "test", log.New(io.Discard, "", 0))
	s.drainSpool()
	ev, err := st.Events(store.EventFilter{SessionID: "off"})
	if err != nil || len(ev) != 1 || ev[0].Origin != "deferred" {
		t.Fatalf("events=%+v err=%v", ev, err)
	}
	if ents, _ := os.ReadDir(cfg.SpoolDir()); len(ents) != 0 {
		t.Errorf("spool not drained")
	}
}

func waitFor(t *testing.T, rd *bufio.Reader, prefix string) string {
	t.Helper()
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("waiting for %q: %v", prefix, err)
		}
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(line)
		}
	}
}
