package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadWith(t *testing.T, content string) *Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", dir)
	t.Setenv("AGENT_HUDDLE_PORT", "")
	if content != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// S4: update_channel is read from config.json; without it the value is empty (the updater then
// deduces the channel as before).
func TestLoadUpdateChannel(t *testing.T) {
	if c := loadWith(t, `{"update_channel":"beta"}`); c.UpdateChannel != "beta" {
		t.Errorf("beta: %q", c.UpdateChannel)
	}
	if c := loadWith(t, `{"port":7357}`); c.UpdateChannel != "" {
		t.Errorf("missing: %q", c.UpdateChannel)
	}
}

// S3: «No buscar actualizaciones» writes auto_update into config.json, keeping every other key.
func TestSaveAutoUpdateKeepsOtherKeys(t *testing.T) {
	c := loadWith(t, `{"port":7400,"update_channel":"beta","custom":{"x":1}}`)
	if err := c.SaveAutoUpdate(false); err != nil {
		t.Fatal(err)
	}
	if c.AutoUpdateEnabled() {
		t.Error("in memory: still on")
	}
	b, err := os.ReadFile(filepath.Join(c.DataDir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"auto_update": false`, `"port": 7400`, `"update_channel": "beta"`, `"custom"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config.json lacks %s:\n%s", want, b)
		}
	}
	if err := c.SaveAutoUpdate(true); err != nil || !c.AutoUpdateEnabled() {
		t.Fatalf("turn back on: %v", err)
	}
}

// auto_update keeps its meaning: missing = on, false = off.
func TestAutoUpdateDefault(t *testing.T) {
	if !loadWith(t, "").AutoUpdateEnabled() {
		t.Error("no config.json: auto update should be on")
	}
	if loadWith(t, `{"auto_update":false}`).AutoUpdateEnabled() {
		t.Error("auto_update:false should be off")
	}
}
