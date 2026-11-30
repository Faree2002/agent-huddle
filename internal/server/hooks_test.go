package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
)

type hooksResp struct {
	State     string   `json:"state"`
	Installed int      `json:"installed"`
	Missing   []string `json:"missing"`
	Disabled  bool     `json:"disabled"`
}

func getHooks(t *testing.T) (hooksResp, string) {
	t.Helper()
	_, h := lanServer(t, false)
	w := do(h, "GET", "/api/hooks", "127.0.0.1:5000", "127.0.0.1:7357", "", nil)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	var r hooksResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r, w.Body.String()
}

func TestHooksStatus(t *testing.T) {
	t.Run("no settings file", func(t *testing.T) {
		t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
		r, _ := getHooks(t)
		if r.State != "missing" || r.Installed != 0 || len(r.Missing) != len(install.ObservedEvents) || r.Disabled {
			t.Errorf("got %+v", r)
		}
	})
	t.Run("installed", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		if _, err := install.Install(filepath.Join(dir, "settings.json"), `C:\x\huddle.exe`, false); err != nil {
			t.Fatal(err)
		}
		r, body := getHooks(t)
		if r.State != "ok" || r.Installed != len(install.ObservedEvents) || len(r.Missing) != 0 || r.Disabled {
			t.Errorf("got %+v", r)
		}
		// Only counts and event names: never the settings path (it contains the user name).
		if strings.Contains(body, dir) || strings.Contains(body, "settings.json") || strings.Contains(body, "huddle.exe") {
			t.Errorf("response leaks paths: %s", body)
		}
	})
	t.Run("partial and disabled", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		sp := filepath.Join(dir, "settings.json")
		if _, err := install.Install(sp, `C:\x\huddle.exe`, false); err != nil {
			t.Fatal(err)
		}
		var root map[string]any
		b, _ := os.ReadFile(sp)
		_ = json.Unmarshal(b, &root)
		delete(root["hooks"].(map[string]any), install.ObservedEvents[0])
		root["disableAllHooks"] = true
		b, _ = json.Marshal(root)
		if err := os.WriteFile(sp, b, 0o600); err != nil {
			t.Fatal(err)
		}
		r, _ := getHooks(t)
		if r.State != "partial" || !r.Disabled || len(r.Missing) != 1 || r.Missing[0] != install.ObservedEvents[0] {
			t.Errorf("got %+v", r)
		}
	})
	t.Run("unreadable settings", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		r, body := getHooks(t)
		if r.State != "unknown" || strings.Contains(body, dir) {
			t.Errorf("got %s", body)
		}
	})
}

// do2 asks for path from a phone on the LAN with the given Accept-Language header.
func do2(h http.Handler, path, lang string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr, r.Host = phone, lanHost
	if lang != "" {
		r.Header.Set("Accept-Language", lang)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLoginPageLanguage(t *testing.T) {
	_, h := lanServer(t, true)
	get := func(lang, query string) string {
		r := do2(h, "/login"+query, lang)
		if r.Code != 200 {
			t.Fatalf("status %d", r.Code)
		}
		return r.Body.String()
	}
	en := get("en-US,en;q=0.9", "?e=1")
	for _, want := range []string{`lang="en"`, "Enter the access code", "Sign in", "Wrong code."} {
		if !strings.Contains(en, want) {
			t.Errorf("English login page lacks %q", want)
		}
	}
	for _, es := range []string{"Ingresá", "Entrar", "Código"} {
		if strings.Contains(en, es) {
			t.Errorf("English login page still has Spanish %q", es)
		}
	}
	// Spanish stays the default (no header, or any non-English language).
	for _, lang := range []string{"", "es-AR,es;q=0.9", "de-DE"} {
		es := get(lang, "?e=2")
		for _, want := range []string{`lang="es"`, "Ingresá el código", "Entrar", "Demasiados intentos"} {
			if !strings.Contains(es, want) {
				t.Errorf("Accept-Language %q: login page lacks %q", lang, want)
			}
		}
	}
}
