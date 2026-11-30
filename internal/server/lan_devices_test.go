package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const pc, pcHost, pcOrigin = "127.0.0.1:5000", "127.0.0.1:7357", "http://127.0.0.1:7357"

// login signs a LAN device in and returns its session cookie.
func login(t *testing.T, s *Server, h http.Handler, remote string) *http.Cookie {
	t.Helper()
	w := do(h, "POST", "/api/login", remote, lanHost, "code="+s.LAN.CurrentCode(), nil)
	cs := w.Result().Cookies()
	if w.Header().Get("Location") != "/" || len(cs) != 1 {
		t.Fatalf("login from %s: %s %v", remote, w.Header().Get("Location"), cs)
	}
	return cs[0]
}

// pcJSON is a same-origin JSON request from the desktop app (loopback).
func pcJSON(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = pc, pcHost
	r.Header.Set("Origin", pcOrigin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type lanInfo struct {
	Enabled bool   `json:"enabled"`
	Code    string `json:"code"`
	Devices []struct {
		ID      string `json:"id"`
		IP      string `json:"ip"`
		Created int64  `json:"created"`
	} `json:"devices"`
}

func lanState(t *testing.T, h http.Handler) lanInfo {
	t.Helper()
	w := pcJSON(h, "GET", "/api/lan", "")
	if w.Code != 200 {
		t.Fatalf("GET /api/lan: %d", w.Code)
	}
	var in lanInfo
	if err := json.Unmarshal(w.Body.Bytes(), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func snapshotCode(h http.Handler, remote string, c *http.Cookie) int {
	return do(h, "GET", "/api/snapshot", remote, lanHost, "", c).Code
}

func TestLANTwoDevicesHaveDistinctCookiesAndRevokingOneKeepsTheOther(t *testing.T) {
	s, h := lanServer(t, true)
	const a, b = "192.168.1.50:51000", "192.168.1.51:52000"
	ca, cb := login(t, s, h, a), login(t, s, h, b)
	if ca.Value == cb.Value {
		t.Fatalf("both devices got the same cookie %q", ca.Value)
	}
	if snapshotCode(h, a, ca) != 200 || snapshotCode(h, b, cb) != 200 {
		t.Fatal("devices not authorized after login")
	}
	st := lanState(t, h)
	if len(st.Devices) != 2 {
		t.Fatalf("devices: %+v", st.Devices)
	}
	var idA string
	for _, d := range st.Devices {
		if d.IP == "192.168.1.50" {
			idA = d.ID
		}
	}
	if idA == "" || strings.Contains(idA, ca.Value) {
		t.Fatalf("device id %q missing or derived from the cookie", idA)
	}
	if w := pcJSON(h, "POST", "/api/lan/revoke", `{"id":"`+idA+`"}`); w.Code != 200 {
		t.Fatalf("revoke: %d %s", w.Code, w.Body)
	}
	if got := snapshotCode(h, a, ca); got != http.StatusUnauthorized {
		t.Errorf("revoked device still authorized: %d", got)
	}
	if got := snapshotCode(h, b, cb); got != 200 {
		t.Errorf("revoking A logged B out: %d", got)
	}
	if w := pcJSON(h, "POST", "/api/lan/revoke", `{"id":"`+idA+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("revoking twice: %d", w.Code)
	}

	// Persisted: after a restart A stays out and B stays in.
	s2, err := LoadLAN(s.Cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	s.LAN = s2
	if snapshotCode(h, a, ca) != http.StatusUnauthorized || snapshotCode(h, b, cb) != 200 {
		t.Error("revocation not persisted across restarts")
	}
	// The devices file never stores the cookie itself.
	raw, err := os.ReadFile(filepath.Join(s.Cfg.DataDir, "lan-devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), cb.Value) {
		t.Error("lan-devices.json contains a raw session cookie")
	}
}

func TestLAN30FailuresFromOneIPDoNotBlockAnotherIP(t *testing.T) {
	s, h := lanServer(t, true)
	for i := 0; i < 30; i++ {
		do(h, "POST", "/api/login", "192.168.1.66:4000", lanHost, "code=NOPE", nil)
	}
	if w := do(h, "POST", "/api/login", "192.168.1.66:4000", lanHost, "code="+s.LAN.CurrentCode(), nil); w.Header().Get("Location") != "/login?e=2" {
		t.Errorf("attacking IP not locked: %s", w.Header().Get("Location"))
	}
	if w := do(h, "POST", "/api/login", "192.168.1.67:4000", lanHost, "code="+s.LAN.CurrentCode(), nil); w.Header().Get("Location") != "/" {
		t.Errorf("another IP was blocked: %s", w.Header().Get("Location"))
	}
}

func TestLANRotateCode(t *testing.T) {
	s, h := lanServer(t, true)
	old := s.LAN.CurrentCode()
	c := login(t, s, h, phone)
	w := pcJSON(h, "POST", "/api/lan/rotate", `{}`)
	if w.Code != 200 {
		t.Fatalf("rotate: %d", w.Code)
	}
	var out struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	nu := s.LAN.CurrentCode()
	if nu == old || out.Code != nu || len(nu) != codeLen {
		t.Fatalf("rotate: old %q new %q response %q", old, nu, out.Code)
	}
	if b, _ := os.ReadFile(filepath.Join(s.Cfg.DataDir, "lan-code")); strings.TrimSpace(string(b)) != nu {
		t.Errorf("new code not persisted: %q", b)
	}
	if w := do(h, "POST", "/api/login", "192.168.1.90:4000", lanHost, "code="+old, nil); w.Header().Get("Location") != "/login?e=1" {
		t.Errorf("old code still accepted: %s", w.Header().Get("Location"))
	}
	login(t, s, h, "192.168.1.91:4000")
	if snapshotCode(h, phone, c) != 200 {
		t.Error("rotating the code logged out an already linked device")
	}
}

func TestLANManagementOnlyFromThisPC(t *testing.T) {
	s, h := lanServer(t, true)
	c := login(t, s, h, phone)
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/lan", ""}, {"POST", "/api/lan/rotate", "{}"}, {"POST", "/api/lan/revoke", `{"id":"x"}`},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.RemoteAddr, r.Host = phone, lanHost
		r.Header.Set("Origin", "http://"+lanHost)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s from a linked phone: %d", tc.method, tc.path, w.Code)
		}
	}
	// From the PC, POSTs still need a same-origin JSON request (no CSRF from other sites).
	r := httptest.NewRequest("POST", "/api/lan/rotate", strings.NewReader("{}"))
	r.RemoteAddr, r.Host = pc, pcHost
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("rotate without Origin: %d", w.Code)
	}
	// The code is shown on the PC.
	if st := lanState(t, h); !st.Enabled || st.Code != s.LAN.CurrentCode() {
		t.Errorf("lan state: %+v", st)
	}
}

func TestLANStateWhenDisabled(t *testing.T) {
	_, h := lanServer(t, false)
	if st := lanState(t, h); st.Enabled || st.Code != "" || len(st.Devices) != 0 {
		t.Errorf("disabled LAN state: %+v", st)
	}
}

func TestLANRevokeEndsOpenStream(t *testing.T) {
	s, h := lanServer(t, true)
	c := login(t, s, h, phone)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("GET", "/api/stream", nil).WithContext(ctx)
	r.RemoteAddr, r.Host = phone, lanHost
	r.AddCookie(c)
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), r)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("stream ended before revocation")
	case <-time.After(100 * time.Millisecond):
	}
	id := lanState(t, h).Devices[0].ID
	if w := pcJSON(h, "POST", "/api/lan/revoke", `{"id":"`+id+`"}`); w.Code != 200 {
		t.Fatalf("revoke: %d", w.Code)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("revoked device kept its live stream")
	}
}
