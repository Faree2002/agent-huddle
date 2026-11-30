package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestUINormalize(t *testing.T) {
	got := UIPrefs{Order: []string{"alerts", "bogus", "alerts"}, Hidden: []string{"activity", "x", "activity"}}.Normalize()
	want := UIPrefs{Order: []string{"alerts", "attention", "agents"}, Hidden: []string{"activity"}, HiddenProviders: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestUIValidate(t *testing.T) {
	ok := UIPrefs{Order: []string{"agents", "attention", "alerts"}, Hidden: []string{"projects"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []UIPrefs{
		{Order: []string{"agents", "agents"}},
		{Order: []string{"nope"}},
		{Hidden: []string{"nope"}},
		{Hidden: []string{"projects", "projects"}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
}

func TestSaveUIKeepsOtherKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", dir)
	orig := `{"port": 7400, "custom_thing": {"a": 1}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.UIPrefs(), DefaultUI()) {
		t.Fatalf("default expected, got %+v", c.UIPrefs())
	}
	if err := c.SaveUI(UIPrefs{Order: []string{"agents"}, Hidden: []string{"activity"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["port"].(float64) != 7400 || m["custom_thing"] == nil {
		t.Fatalf("lost keys: %s", b)
	}
	c2, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := UIPrefs{Order: []string{"agents", "attention", "alerts"}, Hidden: []string{"activity"}, HiddenProviders: []string{}}
	if !reflect.DeepEqual(c2.UIPrefs(), want) || c2.Port != 7400 {
		t.Fatalf("reload: %+v port %d", c2.UIPrefs(), c2.Port)
	}
}

func TestSaveUIRefusesBrokenConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_HUDDLE_HOME", dir)
	c := &Config{DataDir: dir}
	os.WriteFile(filepath.Join(dir, "config.json"), []byte("{roto"), 0o600)
	if c.SaveUI(DefaultUI()) == nil {
		t.Fatal("expected error")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if string(b) != "{roto" {
		t.Fatal("broken config was overwritten")
	}
}
