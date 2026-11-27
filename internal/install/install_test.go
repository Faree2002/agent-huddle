package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const existing = `{
  "model": "opus",
  "permissions": {"allow": ["Bash(npm *)"]},
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "/usr/local/bin/guard.sh"}]}
    ]
  },
  "env": {"FOO": "1"}
}
`

func TestInstallIdempotentAndUninstall(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(p, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	exe := `C:\Program Files\AgentHuddle\huddle.exe`
	r, err := Install(p, exe, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Added) != len(ObservedEvents) || r.BackupPath == "" {
		t.Fatalf("added=%d backup=%q", len(r.Added), r.BackupPath)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	// key order preserved, other settings intact
	if !(strings.Index(s, `"model"`) < strings.Index(s, `"permissions"`) && strings.Index(s, `"hooks"`) < strings.Index(s, `"env"`)) {
		t.Errorf("key order changed:\n%s", s)
	}
	if !strings.Contains(s, "guard.sh") || !strings.Contains(s, `"Bash(npm *)"`) {
		t.Error("existing settings lost")
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	pre := root["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 2 {
		t.Fatalf("PreToolUse groups=%d", len(pre))
	}
	ours := pre[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	if ours["command"] != exe || ours["async"] != true || ours["args"].([]any)[0] != "hook" {
		t.Errorf("entry=%v", ours)
	}

	// idempotent
	r2, err := Install(p, exe, false)
	if err != nil || !r2.Unchanged {
		t.Fatalf("second install changed: %+v %v", r2, err)
	}
	// new exe path → update, no duplicate
	r3, err := Install(p, `D:\huddle.exe`, false)
	if err != nil || len(r3.Updated) != len(ObservedEvents) || len(r3.Added) != 0 {
		t.Fatalf("update: %+v %v", r3, err)
	}

	inst, missing, _, err := Status(p)
	if err != nil || len(missing) != 0 || len(inst) != len(ObservedEvents) {
		t.Fatalf("status inst=%d missing=%v err=%v", len(inst), missing, err)
	}

	if _, err := Uninstall(p, false); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	var after, before map[string]any
	_ = json.Unmarshal(b, &after)
	_ = json.Unmarshal([]byte(existing), &before)
	ja, _ := json.Marshal(after)
	jb, _ := json.Marshal(before)
	if string(ja) != string(jb) {
		t.Errorf("uninstall did not restore:\n%s\nvs\n%s", ja, jb)
	}
}

func TestInvalidJSONIsNotTouched(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	bad := []byte(`{"model": "opus",,}`)
	_ = os.WriteFile(p, bad, 0o600)
	if _, err := Install(p, "/x/huddle", false); err == nil {
		t.Fatal("expected error")
	}
	got, _ := os.ReadFile(p)
	if string(got) != string(bad) {
		t.Error("file modified")
	}
}

func TestDryRunAndMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "settings.json")
	r, err := Install(p, "/x/huddle", true)
	if err != nil || len(r.Added) == 0 {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Error("dry-run wrote the file")
	}
	if _, err := Install(p, "/x/huddle", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Error("file not created")
	}
}

func TestSymlinkedSettingsSurvive(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles-settings.json")
	link := filepath.Join(dir, "settings.json")
	_ = os.WriteFile(real, []byte(`{"model":"opus"}`), 0o600)
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if _, err := Install(link, "/x/huddle", false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced by a regular file")
	}
	b, _ := os.ReadFile(real)
	if !strings.Contains(string(b), Marker) {
		t.Error("hooks not written to the real file")
	}
}

func TestLegacyEntryIsUpgradedInPlace(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	legacy := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/x/huddle","args":["hook","--agent-huddle"],"async":true,"timeout":15}]}]}}`
	_ = os.WriteFile(p, []byte(legacy), 0o600)
	r, err := Install(p, "/x/huddle", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Updated) != 1 || r.Updated[0] != "Stop" {
		t.Errorf("updated=%v", r.Updated)
	}
	b, _ := os.ReadFile(p)
	var root map[string]any
	_ = json.Unmarshal(b, &root)
	stop := root["hooks"].(map[string]any)["Stop"].([]any)
	hs := stop[0].(map[string]any)["hooks"].([]any)
	if len(stop) != 1 || len(hs) != 1 {
		t.Fatalf("duplicated: %s", b)
	}
	args := hs[0].(map[string]any)["args"].([]any)
	if len(args) != 4 || args[1] != "--provider" || args[2] != "claude-code" {
		t.Errorf("args=%v", args)
	}
}

func TestForeignHooksListsOthersOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	os.WriteFile(p, []byte(existing), 0o600)
	if _, err := Install(p, `C:\x\huddlew.exe`, false); err != nil {
		t.Fatal(err)
	}
	got, err := ForeignHooks(p)
	if err != nil || len(got) != 1 || got[0] != "/usr/local/bin/guard.sh" {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := ForeignHooks(filepath.Join(dir, "nope.json")); err != nil || got != nil {
		t.Fatalf("missing file: %v %v", got, err)
	}
}

// A different tool with a similar name (e.g. huddle-hook.exe) must never be treated as ours.
func TestSimilarlyNamedToolIsPreserved(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	other := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"C:\\Tools\\huddle-hook.exe","args":["stop"]}]}]}}`
	os.WriteFile(p, []byte(other), 0o600)
	if _, err := Install(p, `C:\x\huddlew.exe`, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(p, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `huddle-hook.exe`) || strings.Contains(string(b), "huddlew.exe") {
		t.Fatalf("after install+uninstall: %s", b)
	}
}

func TestBackupsNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	os.WriteFile(p, []byte(existing), 0o600)
	r1, err := Install(p, "/x/huddle", false)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := Uninstall(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if r1.BackupPath == r2.BackupPath {
		t.Fatalf("same backup path %s", r1.BackupPath)
	}
	b, _ := os.ReadFile(r1.BackupPath)
	if string(b) != existing {
		t.Fatal("first backup was overwritten")
	}
}
