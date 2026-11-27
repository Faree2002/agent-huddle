package setup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallCopiesAndIsIdempotent(t *testing.T) {
	src := t.TempDir()
	exe := filepath.Join(src, "huddle")
	os.WriteFile(exe, []byte("bin-v1"), 0o755)
	dst := filepath.Join(t.TempDir(), "AgentHuddle")
	wrote, err := Install(exe, dst)
	if err != nil || len(wrote) != 1 {
		t.Fatalf("wrote %v err %v", wrote, err)
	}
	b, _ := os.ReadFile(MainExe(dst))
	if string(b) != "bin-v1" {
		t.Fatalf("content %q", b)
	}
	// upgrade in place
	os.WriteFile(exe, []byte("bin-v2"), 0o755)
	if _, err := Install(exe, dst); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(MainExe(dst))
	if string(b) != "bin-v2" {
		t.Fatalf("not upgraded: %q", b)
	}
	// running from the install dir copies nothing
	if wrote, err := Install(MainExe(dst), dst); err != nil || wrote != nil {
		t.Fatalf("self-install: %v %v", wrote, err)
	}
	if HookExe(dst) != MainExe(dst) {
		t.Fatalf("hook exe %s", HookExe(dst))
	}
	if ents, _ := os.ReadDir(dst); len(ents) != 1 {
		t.Fatalf("temp files left behind: %v", ents)
	}
}

func TestServeArgs(t *testing.T) {
	if ServeArgs(false) != "serve --open" || ServeArgs(true) != "serve --lan --open" {
		t.Fatal(ServeArgs(true))
	}
}
