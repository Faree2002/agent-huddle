package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestoreEndpoint(t *testing.T) {
	e := start(t)
	good, err := e.srv.Store.BackupTo(e.cfg.BackupDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(good)
	body := func(n string) string { b, _ := json.Marshal(map[string]string{"name": n}); return string(b) }

	// Without the app (huddle serve) there is no restore.
	if code, _ := postJSON(t, e, "/api/restore", e.base, body(name)); code != http.StatusNotImplemented {
		t.Errorf("without the app: %d", code)
	}
	var asked []string
	var fail error
	e.srv.RestoreBackup = func(p string) error { asked = append(asked, p); return fail }

	broken := "huddle-backup-20260101-000000.db"
	if err := os.WriteFile(filepath.Join(e.cfg.BackupDir(), broken), []byte("no"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(e.cfg.DataDir, "outside.db")
	if err := os.WriteFile(outside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]int{
		"../outside.db": http.StatusNotFound, outside: http.StatusNotFound, "": http.StatusNotFound,
		"../backups/" + name: http.StatusNotFound, broken: http.StatusUnprocessableEntity,
	} {
		if code, _ := postJSON(t, e, "/api/restore", e.base, body(n)); code != want {
			t.Errorf("%q: %d, want %d", n, code, want)
		}
	}
	if code, _ := postJSON(t, e, "/api/restore", "http://evil.example.com", body(name)); code != http.StatusForbidden {
		t.Errorf("foreign origin: %d", code)
	}
	if len(asked) != 0 {
		t.Fatalf("a refused request reached the app: %v", asked)
	}
	if code, _ := postJSON(t, e, "/api/restore", e.base, body(name)); code != http.StatusAccepted {
		t.Errorf("good copy: %d", code)
	}
	if len(asked) != 1 || asked[0] != good {
		t.Errorf("asked = %v", asked)
	}
	fail = errors.New("busy")
	if code, _ := postJSON(t, e, "/api/restore", e.base, body(name)); code != http.StatusConflict {
		t.Errorf("app refused: %d", code)
	}
}

func TestDoctorEndpoints(t *testing.T) {
	e := start(t)
	var ran []string
	e.srv.Doctor = func() []DoctorItem { return []DoctorItem{{Level: "fail", Area: "Hooks", Repair: "hooks"}} }
	e.srv.Repair = func(k string) string { ran = append(ran, k); return "done " + k }

	if code, b := postJSON(t, e, "/api/doctor", e.base, "{}"); code != 200 || !strings.Contains(b, `"repair":"hooks"`) {
		t.Errorf("review: %d %s", code, b)
	}
	for _, body := range []string{`{}`, `{"repair":"webview2"}`, `{"repair":"all"}`, `x`} {
		if code, _ := postJSON(t, e, "/api/doctor/fix", e.base, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := postJSON(t, e, "/api/doctor/fix", "", `{"repair":"hooks"}`); code != http.StatusForbidden {
		t.Errorf("without origin: %d", code)
	}
	if len(ran) != 0 {
		t.Fatalf("a refused request ran a repair: %v", ran)
	}
	if code, b := postJSON(t, e, "/api/doctor/fix", e.base, `{"repair":"hooks"}`); code != 200 || !strings.Contains(b, "done hooks") {
		t.Errorf("repair: %d %s", code, b)
	}
	if len(ran) != 1 {
		t.Errorf("ran = %v", ran)
	}
}

func TestChangeHooksEndpoint(t *testing.T) {
	e := start(t)
	var got []string
	e.srv.ChangeHooks = func(p string, remove, apply bool) (string, error) {
		if p == "copilot-cli" {
			return "", errors.New("no program")
		}
		got = append(got, fmt.Sprintf("%s %t %t", p, remove, apply))
		return "changes", nil
	}
	for _, body := range []string{`{}`, `{"provider":"other","apply":true}`, `x`} {
		if code, _ := postJSON(t, e, "/api/hooks", e.base, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	if code, _ := postJSON(t, e, "/api/hooks", "", `{"provider":"codex","apply":true}`); code != http.StatusForbidden {
		t.Errorf("without origin: %d", code)
	}
	if len(got) != 0 {
		t.Fatalf("a refused request changed hooks: %v", got)
	}
	if code, b := postJSON(t, e, "/api/hooks", e.base, `{"provider":"codex"}`); code != 200 || !strings.Contains(b, "changes") {
		t.Errorf("preview: %d %s", code, b)
	}
	if code, _ := postJSON(t, e, "/api/hooks", e.base, `{"provider":"codex","remove":true,"apply":true}`); code != 200 {
		t.Errorf("remove: %d", code)
	}
	if code, b := postJSON(t, e, "/api/hooks", e.base, `{"provider":"copilot-cli","apply":true}`); code != http.StatusConflict || !strings.Contains(b, "no program") {
		t.Errorf("failure: %d %s", code, b)
	}
	if want := "[codex false false codex true true]"; fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

// A paired phone can neither see the copies nor repair or restore.
func TestMaintenanceIsLocalOnly(t *testing.T) {
	s, h := lanServer(t, true)
	touched := false
	s.Doctor = func() []DoctorItem { touched = true; return nil }
	s.Repair = func(string) string { touched = true; return "" }
	s.RestoreBackup = func(string) error { touched = true; return nil }
	s.ChangeHooks = func(string, bool, bool) (string, error) { touched = true; return "", nil }
	cs := do(h, "POST", "/api/login", phone, lanHost, "code="+url.QueryEscape(s.LAN.Code), nil).Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("login failed: %v", cs)
	}
	for path, method := range map[string]string{"/api/backups": "GET", "/api/restore": "POST", "/api/doctor": "POST", "/api/doctor/fix": "POST", "/api/hooks": "POST"} {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"repair":"hooks","name":"x","provider":"codex","apply":true}`))
		r.RemoteAddr, r.Host = phone, lanHost
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+lanHost)
		r.AddCookie(cs[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s from a phone: %d, want 403", path, w.Code)
		}
	}
	if touched {
		t.Error("a phone reached the maintenance functions")
	}
}
