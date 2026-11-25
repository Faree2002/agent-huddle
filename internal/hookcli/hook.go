// Package hookcli implements `huddle hook`: the tiny forwarder Claude Code runs for every hook event.
//
// Contract with Claude Code (observation mode):
//   - never writes to stdout/stderr, always exits 0 → Claude's behaviour is not modified;
//   - runs as an async hook, so it never delays the agent;
//   - if the Huddle server is not reachable, the event is written to the spool directory and
//     ingested later, so nothing is lost while Huddle is closed.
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
	"time"
	"unicode/utf8"

	"agenthuddle/internal/config"
	"agenthuddle/internal/ingest"
)

const (
	maxStdin        = 16 << 20 // hard cap on what we read from Claude
	maxInputString  = 4000     // long strings inside tool_input are cut before leaving the hook
	maxMessageChars = 2000
	maxSpoolFiles   = 50000
	postTimeout     = 1500 * time.Millisecond
)

// Envelope is what travels from the hook to the server (and what is stored in the spool).
type Envelope struct {
	V       int             `json:"v"`
	HookTS  int64           `json:"hook_ts"` // unix nanoseconds, taken when the hook process starts
	PPID    int             `json:"ppid"`    // parent process = Claude Code (exec form, no shell)
	Payload json.RawMessage `json:"payload"`
}

// Run executes the forwarder. It returns nothing on purpose: every failure path ends in exit 0.
func Run(stdin io.Reader) {
	start := time.Now().UnixNano()
	defer func() { _ = recover() }() // a panic must never surface in Claude's transcript

	raw, err := io.ReadAll(io.LimitReader(stdin, maxStdin))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return
	}
	payload := Slim(raw)
	env := Envelope{V: 1, HookTS: start, PPID: os.Getppid(), Payload: payload}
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
	if post(cfg, body) {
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
	// Cheap, occasional guard so a never-started server cannot fill the disk.
	if rand.Intn(50) == 0 {
		if ents, err := os.ReadDir(dir); err == nil && len(ents) > maxSpoolFiles {
			return
		}
	}
	name := fmt.Sprintf("%020d-%d-%04d.json", ts, os.Getpid(), rand.Intn(10000))
	tmp := filepath.Join(dir, name+".tmp")
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, filepath.Join(dir, name))
}

// Slim drops bulky and sensitive content before the event leaves the hook process:
// tool_response keeps only short scalar fields (status, agentId, interrupted…); long strings in
// tool_input and assistant messages are cut. File contents and command outputs never reach Huddle.
func Slim(raw []byte) json.RawMessage {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		// Not JSON: forward a marker so the server can count it, never the raw bytes.
		b, _ := json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
		return b
	}
	if tr, ok := m["tool_response"]; ok {
		m["tool_response"] = slimResponse(tr)
	}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		dropContent(ti, 0)
		cutStrings(ti, maxInputString, 0)
	}
	for _, k := range []string{"last_assistant_message", "prompt", "message", "error", "error_details", "reason", "title"} {
		if s, ok := m[k].(string); ok {
			m[k] = Trunc(ingest.Redact(s), maxMessageChars)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
	}
	return b
}

// contentKeys hold file contents or edit text. They are replaced by their length before the
// event leaves the hook, so they never travel to the server nor land in the spool on disk.
var contentKeys = map[string]bool{
	"content": true, "old_string": true, "new_string": true, "new_source": true,
	"old_str": true, "new_str": true, "file_text": true, "patch": true, "diff": true,
}

func dropContent(m map[string]any, depth int) {
	if depth > 4 {
		return
	}
	for k, v := range m {
		if contentKeys[k] {
			if s, ok := v.(string); ok {
				delete(m, k)
				m[k+"_len"] = len(s)
				continue
			}
		}
		switch t := v.(type) {
		case map[string]any:
			dropContent(t, depth+1)
		case []any:
			for _, e := range t {
				if mm, ok := e.(map[string]any); ok {
					dropContent(mm, depth+1)
				}
			}
		}
	}
}

// responseKeys are the only tool_response fields Huddle uses (subagent linking, async status).
// Everything else (stdout, file contents, results) is dropped inside the hook.
var responseKeys = map[string]bool{"agentId": true, "status": true, "isAsync": true, "interrupted": true}

func slimResponse(v any) any {
	out := map[string]any{"_slim": true}
	if t, ok := v.(map[string]any); ok {
		for k, val := range t {
			if !responseKeys[k] {
				continue
			}
			switch x := val.(type) {
			case bool, float64:
				out[k] = x
			case string:
				out[k] = Trunc(x, 200)
			}
		}
	}
	return out
}

func cutStrings(m map[string]any, max, depth int) {
	if depth > 4 {
		return
	}
	for k, v := range m {
		switch t := v.(type) {
		case string:
			m[k] = Trunc(ingest.Redact(t), max)
		case map[string]any:
			cutStrings(t, max, depth+1)
		case []any:
			for i, e := range t {
				if s, ok := e.(string); ok {
					t[i] = Trunc(ingest.Redact(s), max)
				} else if mm, ok := e.(map[string]any); ok {
					cutStrings(mm, max, depth+1)
				}
			}
		}
	}
}

// Trunc cuts s to at most max bytes without splitting a UTF-8 sequence and appends an ellipsis.
func Trunc(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
