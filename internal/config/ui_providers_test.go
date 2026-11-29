package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestUINormalizeHiddenProviders(t *testing.T) {
	got := UIPrefs{HiddenProviders: []string{"claude-code", "Bad ID", "claude-code", "codex"}}.Normalize()
	if want := []string{"claude-code", "codex"}; !reflect.DeepEqual(got.HiddenProviders, want) {
		t.Fatalf("got %v want %v", got.HiddenProviders, want)
	}
	if d := DefaultUI(); d.HiddenProviders == nil || len(d.HiddenProviders) != 0 {
		t.Fatalf("default must be an empty list, got %#v", d.HiddenProviders)
	}
}

func TestUIValidateHiddenProviders(t *testing.T) {
	if err := (UIPrefs{HiddenProviders: []string{"claude-code"}}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{{"claude-code", "claude-code"}, {"Not Valid"}, make([]string, 65)} {
		if (UIPrefs{HiddenProviders: bad}).Validate() == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}
}

// A config.json written before hidden_providers existed means "every provider shown".
func TestOldUIConfigShowsAllProviders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", dir)
	old := `{"ui": {"order": ["agents", "attention", "alerts"], "hidden": ["activity"]}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	u := c.UIPrefs()
	if u.HiddenProviders == nil || len(u.HiddenProviders) != 0 {
		t.Fatalf("hidden providers: %#v", u.HiddenProviders)
	}
	if !reflect.DeepEqual(u.Hidden, []string{"activity"}) {
		t.Fatalf("old fields lost: %+v", u)
	}
}

func TestSaveUIHiddenProvidersRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", dir)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveUI(UIPrefs{HiddenProviders: []string{"claude-code"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	var m struct {
		UI map[string]any `json:"ui"`
	}
	if err := json.Unmarshal(b, &m); err != nil || m.UI["hidden_providers"] == nil {
		t.Fatalf("not saved: %s %v", b, err)
	}
	c2, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := c2.UIPrefs().HiddenProviders; !reflect.DeepEqual(got, []string{"claude-code"}) {
		t.Fatalf("reload: %v", got)
	}
}
