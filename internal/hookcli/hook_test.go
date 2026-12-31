package hookcli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
)

// offline points the hook at a data dir with a token but no server, so events go to the spool.
func offline(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("AGENT_HUDDLE_HOME", t.TempDir())
	t.Setenv("AGENT_HUDDLE_PORT", "1") // nothing listens there
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Token(true); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func spooled(t *testing.T, cfg *config.Config) int {
	t.Helper()
	ents, _ := os.ReadDir(cfg.SpoolDir())
	n := 0
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			n++
		}
	}
	return n
}

const event = `{"session_id":"s1","hook_event_name":"SessionStart","cwd":"/w","source":"startup"}`

// S5: with the spool at its limit the hook writes nothing more, every time (no randomness).
func TestSpoolLimitIsAlwaysEnforced(t *testing.T) {
	cfg := offline(t)
	old := maxSpoolFiles
	maxSpoolFiles = 3
	t.Cleanup(func() { maxSpoolFiles = old })
	for i := 0; i < 10; i++ {
		Run(strings.NewReader(event), []string{"--provider", "claude-code"})
	}
	if n := spooled(t, cfg); n != 3 {
		t.Fatalf("spool has %d files, limit is 3", n)
	}
}

func TestSpoolsWhenServerIsDown(t *testing.T) {
	cfg := offline(t)
	Run(strings.NewReader(event), []string{"--provider", "claude-code"})
	if n := spooled(t, cfg); n != 1 {
		t.Fatalf("spooled %d, want 1", n)
	}
	if ents, _ := os.ReadDir(cfg.SpoolDir()); len(ents) != 1 {
		t.Errorf("temporary files left behind: %v", ents)
	}
}

// captureOutput runs f with stdout and stderr redirected and returns what was written.
func captureOutput(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	done := make(chan []byte)
	go func() { b, _ := io.ReadAll(r); done <- b }()
	f()
	w.Close()
	return string(<-done)
}

// panicReader makes the forwarder panic while reading stdin.
type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("boom") }

// S6: whatever the input, the forwarder returns normally and prints nothing.
func TestRunNeverWritesOutputOrPanics(t *testing.T) {
	cfg := offline(t)
	huge := bytes.Repeat([]byte("x"), maxStdin+1024)
	cases := map[string]io.Reader{
		"empty":         strings.NewReader(""),
		"not json":      strings.NewReader("this is not json"),
		"json array":    strings.NewReader(`[1,2,3]`),
		"oversized":     bytes.NewReader(huge),
		"panic":         panicReader{},
		"valid":         strings.NewReader(event),
		"unicode noise": strings.NewReader("\x00\xff{\"session_id\":"),
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out := captureOutput(t, func() {
				Run(in, []string{"--provider", "claude-code"})
			})
			if out != "" {
				t.Errorf("wrote %q", out)
			}
		})
	}
	// Unknown provider: nothing is stored (its payload cannot be sanitized).
	before := spooled(t, cfg)
	out := captureOutput(t, func() { Run(strings.NewReader(event), []string{"--provider", "nope"}) })
	if out != "" || spooled(t, cfg) != before {
		t.Errorf("unknown provider: out=%q spooled %d→%d", out, before, spooled(t, cfg))
	}
}

// S6: a payload never reaches the spool unsanitized: file contents are dropped.
func TestSpooledPayloadIsSlimmed(t *testing.T) {
	cfg := offline(t)
	secret := "CONTENIDO-PRIVADO-DEL-ARCHIVO"
	in := fmt.Sprintf(`{"session_id":"s1","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Write","tool_use_id":"t1","tool_input":{"file_path":"/w/a.txt","content":%q},"tool_response":{"stdout":%q}}`, secret, secret)
	Run(strings.NewReader(in), []string{"--provider", "claude-code"})
	ents, _ := os.ReadDir(cfg.SpoolDir())
	if len(ents) != 1 {
		t.Fatalf("spooled %d", len(ents))
	}
	b, _ := os.ReadFile(filepath.Join(cfg.SpoolDir(), ents[0].Name()))
	if bytes.Contains(b, []byte(secret)) {
		t.Errorf("file contents reached the spool: %s", b)
	}
}

// Codex runs hooks through a shell: the session's process is Codex, never that shell, and an
// ancestor that cannot be found is reported as unknown.
func TestCodexHookReportsTheCodexProcess(t *testing.T) {
	old := findAncestor
	t.Cleanup(func() { findAncestor = old })
	for _, pid := range []int{4321, 0} {
		cfg := offline(t)
		findAncestor = func(name string) int {
			if name != "codex" {
				t.Errorf("busca %q", name)
			}
			return pid
		}
		Run(strings.NewReader(`{"session_id":"s1","hook_event_name":"SessionEnd","reason":"other"}`), []string{"--provider", "codex", SpoolFirst})
		files, _ := filepath.Glob(filepath.Join(cfg.SpoolDir(), "*.json"))
		if len(files) != 1 {
			t.Fatalf("spool = %v", files)
		}
		b, _ := os.ReadFile(files[0])
		if !strings.Contains(string(b), fmt.Sprintf(`"ppid":%d,`, pid)) {
			t.Errorf("sobre = %s, want ppid %d", b, pid)
		}
	}
}
