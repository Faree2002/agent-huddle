package main

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
)

// sandbox isolates a test from the real machine: every directory Agent Huddle or Claude Code
// could read or write points inside t.TempDir(), and the port is one nothing listens on.
type sandbox struct {
	root      string
	home      string
	data      string
	claude    string
	settings  string
	port      int
	localApp  string
	programs  string
	hookExe   string
	shortcuts []string
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	root := t.TempDir()
	sb := &sandbox{root: root, home: filepath.Join(root, "home"), localApp: filepath.Join(root, "local")}
	sb.data = filepath.Join(sb.localApp, "AgentHuddle")
	sb.claude = filepath.Join(sb.home, ".claude")
	sb.settings = filepath.Join(sb.claude, "settings.json")
	sb.programs = filepath.Join(sb.localApp, "Programs", "AgentHuddle")
	for _, d := range []string{sb.home, sb.data, sb.claude, sb.programs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sb.hookExe = filepath.Join(sb.programs, "huddlew.exe")
	if err := os.WriteFile(sb.hookExe, []byte("exe"), 0o700); err != nil {
		t.Fatal(err)
	}
	sb.port = freePort(t)
	t.Setenv("HOME", sb.home)
	t.Setenv("USERPROFILE", sb.home)
	t.Setenv("LOCALAPPDATA", sb.localApp)
	t.Setenv("AGENT_HUDDLE_HOME", sb.data)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("AGENT_HUDDLE_PORT", strconv.Itoa(sb.port))

	// Never touch the real Desktop / Start menu or the real console.
	oldRemove, oldStdin := removeShortcuts, stdin
	removeShortcuts = func() ([]string, error) { return sb.shortcuts, nil }
	t.Cleanup(func() { removeShortcuts, stdin = oldRemove, oldStdin })
	stdin = bufio.NewReader(strings.NewReader(""))
	return sb
}

func (sb *sandbox) cfg(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// answer makes the next ask() calls read these lines.
func answer(lines ...string) {
	stdin = bufio.NewReader(strings.NewReader(strings.Join(lines, "\n") + "\n"))
}

// freePort returns a loopback port that nothing listens on (it was free a moment ago).
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return p
}

// capturePrint runs f and returns what it printed on os.Stdout.
func capturePrint(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	defer func() { os.Stdout = old }()
	f()
	w.Close()
	os.Stdout = old
	return <-done
}
