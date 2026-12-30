// Package hookcli implements `huddle hook`: the tiny forwarder an AI coding tool runs for every
// hook event.
//
// Contract (observation mode), for every provider:
//   - never writes to stdout/stderr, always exits 0 → the AI tool's behaviour is not modified;
//   - the provider's adapter slims the payload (drops contents, redacts) before anything is
//     written to disk or sent anywhere;
//   - DeliveryPost (async hooks): POST to the local server, spool on failure;
//     DeliverySpoolFirst (sync hooks): write to the spool and exit, no network wait;
//   - an unknown --provider stores nothing: without its adapter the payload cannot be sanitized.
package hookcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/proc"
	"github.com/Faree2002/agent-huddle/internal/providers"
)

const (
	maxStdin    = 16 << 20 // hard cap on what we read from the AI tool
	postTimeout = 1500 * time.Millisecond
)

// maxSpoolFiles caps the spool so a server that never starts cannot fill the disk (a var for tests).
var maxSpoolFiles = 50000

// SpoolLimit is how many events the spool holds before the hook stops writing (huddle doctor).
func SpoolLimit() int { return maxSpoolFiles }

// Envelope is kept as an alias for callers that predate the core package.
type Envelope = core.Envelope

// ParseProvider extracts --provider from the hook arguments ("" when absent: legacy install).
func ParseProvider(args []string) string {
	for i, a := range args {
		if a == "--provider" && i+1 < len(args) {
			return args[i+1]
		}
		if len(a) > 11 && a[:11] == "--provider=" {
			return a[11:]
		}
	}
	return ""
}

// SpoolFirst is the hook argument for a single event the provider always runs synchronously: the
// event goes to the spool, so the AI tool never waits for the network.
const SpoolFirst = "--spool-first"

// agentProcess is implemented by adapters whose provider runs hooks through a shell: the hook's
// parent is then that shell, so the session's process is looked up by name among the ancestors.
type agentProcess interface{ AgentProcess() string }

// findAncestor is replaced in tests.
var findAncestor = proc.Ancestor

// Run executes the forwarder. It returns nothing on purpose: every failure path ends in exit 0.
func Run(stdin io.Reader, args []string) {
	start := time.Now().UnixNano()
	defer func() { _ = recover() }() // a panic must never surface in the AI tool's transcript

	declared := ParseProvider(args)
	env := core.Envelope{V: core.EnvelopeVersion, Provider: declared, HookTS: start, PPID: os.Getppid()}
	if declared == "" {
		// Installed by Agent Huddle ≤ 0.3: keep producing v1 envelopes (attributed to the legacy
		// provider by the server, after a shape check).
		env = core.Envelope{V: 1, HookTS: start, PPID: os.Getppid()}
		declared = core.LegacyProvider
	}
	ad, ok := providers.Get(declared)
	if !ok {
		return
	}
	// Before reading stdin: the shell that started this hook may exit at any moment.
	if ap, ok := ad.(agentProcess); ok {
		env.PPID = findAncestor(ap.AgentProcess())
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, maxStdin))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	payload, err := ad.Slim(raw)
	if err != nil || len(payload) == 0 {
		return
	}
	env.Payload = payload
	body, err := json.Marshal(env)
	if err != nil {
		return
	}
	cfg, err := config.Load()
	if err != nil {
		// Broken config.json: still keep the event (spool in the default data dir) instead of losing it.
		dir, derr := config.DataDir()
		if derr != nil {
			return
		}
		cfg = &config.Config{DataDir: dir, Port: config.DefaultPort, Listen: "127.0.0.1"}
	}
	if ad.Delivery() == core.DeliveryPost && !slices.Contains(args, SpoolFirst) && post(cfg, body) {
		return
	}
	spool(cfg, body, start)
}

func post(cfg *config.Config, body []byte) bool {
	tok, err := cfg.Token(false)
	if err != nil {
		return false // server never started: spool
	}
	req, err := http.NewRequest(http.MethodPost, cfg.IngestURL(), bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Huddle-Token", tok)
	client := &http.Client{Timeout: postTimeout, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func spool(cfg *config.Config, body []byte, ts int64) {
	if err := cfg.EnsureDirs(); err != nil {
		return
	}
	dir := cfg.SpoolDir()
	if spoolFull(dir) {
		return
	}
	name := fmt.Sprintf("%020d-%d-%04d.json", ts, os.Getpid(), rand.Intn(10000))
	tmp := filepath.Join(dir, name+".tmp")
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(dir, name))
}

// spoolFull reports whether the spool already holds maxSpoolFiles events. It stops reading the
// directory at the limit, so the check stays cheap when the spool is empty (the normal case).
func spoolFull(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	n := 0
	for {
		names, err := f.Readdirnames(1024)
		for _, name := range names {
			if strings.HasSuffix(name, ".json") {
				if n++; n >= maxSpoolFiles {
					return true
				}
			}
		}
		if err != nil || len(names) == 0 {
			return false
		}
	}
}
