package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func postBackup(t *testing.T, e *env, origin string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+"/api/backup", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// S3: the UI button backs the database up into backups\ and says where.
func TestBackupEndpoint(t *testing.T) {
	e := start(t)
	resp := postBackup(t, e, e.base)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var got struct{ Path, Name string }
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(got.Path) != e.cfg.BackupDir() || got.Name != filepath.Base(got.Path) ||
		!strings.HasPrefix(got.Name, "huddle-backup-") {
		t.Errorf("reply = %+v", got)
	}
	if _, err := os.Stat(got.Path); err != nil {
		t.Errorf("backup file: %v", err)
	}
}

// The UI shows the backup button only on this PC: /api/health says whether the request is local.
func TestHealthSaysLocal(t *testing.T) {
	e := start(t)
	resp, err := http.Get(e.base + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var h map[string]any
	json.NewDecoder(resp.Body).Decode(&h)
	if h["local"] != true {
		t.Errorf("health from loopback: local = %v", h["local"])
	}
}

func TestBackupEndpointGuards(t *testing.T) {
	e := start(t)
	for _, origin := range []string{"", "http://evil.example.com"} {
		resp := postBackup(t, e, origin)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: status %d, want 403", origin, resp.StatusCode)
		}
	}
	// A phone on the LAN (even logged in) cannot write files on the PC.
	s, h := lanServer(t, true)
	login := do(h, "POST", "/api/login", phone, lanHost, "code="+url.QueryEscape(s.LAN.Code), nil)
	cs := login.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("login failed: %v", cs)
	}
	r := httptest.NewRequest("POST", "/api/backup", strings.NewReader("{}"))
	r.RemoteAddr, r.Host = phone, lanHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+lanHost)
	r.AddCookie(cs[0])
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("LAN request: status %d, want 403", w.Code)
	}
	if ents, _ := os.ReadDir(filepath.Join(s.Cfg.DataDir, "backups")); len(ents) > 0 {
		t.Errorf("a LAN request must not create a backup, found %d", len(ents))
	}
	if ents, _ := os.ReadDir(e.cfg.BackupDir()); len(ents) > 0 {
		t.Errorf("no backup expected, found %d", len(ents))
	}
}
