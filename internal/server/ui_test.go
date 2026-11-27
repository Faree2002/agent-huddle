package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func postUI(t *testing.T, e *env, origin, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+"/api/ui", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestUIPrefsRoundTrip(t *testing.T) {
	e := start(t)
	resp, err := http.Get(e.base + "/api/ui")
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Order, Hidden []string }
	json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if strings.Join(got.Order, ",") != "attention,agents,alerts" || len(got.Hidden) != 0 {
		t.Fatalf("default: %+v", got)
	}

	if r := postUI(t, e, "http://evil.example.com", `{"order":["agents"],"hidden":[]}`); r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin allowed: %d", r.StatusCode)
	}
	if r := postUI(t, e, e.base, `{"order":["agents","agents"],"hidden":[]}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid accepted: %d", r.StatusCode)
	}
	if r := postUI(t, e, e.base, `{"order":["alerts","agents","attention"],"hidden":["activity"]}`); r.StatusCode != http.StatusOK {
		t.Fatalf("save: %d", r.StatusCode)
	}
	b, err := os.ReadFile(filepath.Join(e.cfg.DataDir, "config.json"))
	if err != nil || !strings.Contains(string(b), `"activity"`) {
		t.Fatalf("config.json: %s %v", b, err)
	}
}
