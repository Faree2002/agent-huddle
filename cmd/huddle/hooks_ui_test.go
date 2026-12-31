package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
)

func TestHooksFromUI(t *testing.T) {
	for _, tgt := range install.Targets {
		t.Run(tgt.Provider, func(t *testing.T) {
			sb := newSandbox(t)
			t.Setenv("GEMINI_CLI_HOME", "")
			t.Setenv("COPILOT_HOME", "")
			env := sb.env(nil)
			path, err := tgt.Path()
			if err != nil || !strings.HasPrefix(path, sb.home) {
				t.Fatalf("path %q outside the sandbox: %v", path, err)
			}
			count := func() int {
				inst, _, _, err := tgt.Status(path)
				if err != nil {
					t.Fatal(err)
				}
				return len(inst)
			}
			out, err := hooksFromUI(env, tgt.Provider, false, false)
			if err != nil || !strings.Contains(out, path) || count() != 0 {
				t.Fatalf("preview: %q, %v, %d hooks", out, err, count())
			}
			if _, err := os.Stat(path); err == nil {
				t.Fatal("the preview wrote the file")
			}
			if _, err := hooksFromUI(env, tgt.Provider, false, true); err != nil || count() != len(tgt.Events) {
				t.Fatalf("connect: %v, %d hooks", err, count())
			}
			if !tgt.Detected() {
				t.Error("not detected although its folder is there")
			}
			if _, err := hooksFromUI(env, tgt.Provider, true, false); err != nil || count() == 0 {
				t.Fatalf("preview of disconnecting: %v, %d hooks", err, count())
			}
			if _, err := hooksFromUI(env, tgt.Provider, true, true); err != nil || count() != 0 {
				t.Fatalf("disconnect: %v, %d hooks", err, count())
			}
		})
	}
}

func TestHooksFromUIRefuses(t *testing.T) {
	sb := newSandbox(t)
	if _, err := hooksFromUI(sb.env(nil), "other", false, true); err == nil {
		t.Error("unknown provider accepted")
	}
	if err := os.Remove(sb.hookExe); err != nil {
		t.Fatal(err)
	}
	if _, err := hooksFromUI(sb.env(nil), "codex", false, true); err == nil {
		t.Error("registered hooks that run a missing program")
	}
	if _, err := os.Stat(filepath.Join(sb.home, ".codex")); err == nil {
		t.Error("created the folder of a tool that is not here")
	}
}
