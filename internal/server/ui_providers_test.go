package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
)

func getUI(t *testing.T, e *env) map[string][]string {
	t.Helper()
	resp, err := http.Get(e.base + "/api/ui")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got map[string][]string
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestUIHiddenProviders(t *testing.T) {
	e := start(t)
	if got, ok := getUI(t, e)["hidden_providers"]; !ok || got == nil || len(got) != 0 {
		t.Fatalf("default hidden_providers: %#v (present %v)", got, ok)
	}
	if r := postUI(t, e, e.base, `{"order":[],"hidden":[],"hidden_providers":["not-registered"]}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown provider accepted: %d", r.StatusCode)
	}
	if r := postUI(t, e, e.base, `{"order":[],"hidden":["activity"],"hidden_providers":["`+claudecode.ID+`"]}`); r.StatusCode != http.StatusOK {
		t.Fatalf("save: %d", r.StatusCode)
	}
	if got := getUI(t, e); !reflect.DeepEqual(got["hidden_providers"], []string{claudecode.ID}) || !reflect.DeepEqual(got["hidden"], []string{"activity"}) {
		t.Fatalf("after save: %+v", got)
	}
	// A client that predates hidden_providers posts only order and hidden: the saved providers stay.
	if r := postUI(t, e, e.base, `{"order":["agents"],"hidden":[]}`); r.StatusCode != http.StatusOK {
		t.Fatalf("old body: %d", r.StatusCode)
	}
	if got := getUI(t, e); !reflect.DeepEqual(got["hidden_providers"], []string{claudecode.ID}) || len(got["hidden"]) != 0 {
		t.Fatalf("old body changed providers: %+v", got)
	}
	// An explicit empty list shows every provider again.
	if r := postUI(t, e, e.base, `{"order":[],"hidden":[],"hidden_providers":[]}`); r.StatusCode != http.StatusOK {
		t.Fatalf("clear: %d", r.StatusCode)
	}
	if got := getUI(t, e)["hidden_providers"]; len(got) != 0 {
		t.Fatalf("not cleared: %v", got)
	}
}

// An old config.json with a "ui" section but no hidden_providers shows every provider.
func TestUIOldConfigShowsAllProviders(t *testing.T) {
	e := start(t)
	old := `{"ui": {"order": ["alerts", "agents", "attention"], "hidden": ["projects"]}}`
	if err := os.WriteFile(filepath.Join(e.cfg.DataDir, "config.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	var parsed config.Config
	if err := json.Unmarshal([]byte(old), &parsed); err != nil {
		t.Fatal(err)
	}
	e.srv.uiMu.Lock()
	e.cfg.UI = parsed.UI
	e.srv.uiMu.Unlock()
	got := getUI(t, e)
	if p, ok := got["hidden_providers"]; !ok || len(p) != 0 || !reflect.DeepEqual(got["hidden"], []string{"projects"}) {
		t.Fatalf("old config: %+v", got)
	}
}
