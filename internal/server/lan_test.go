package server

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/web"
)

func lanServer(t *testing.T, enable bool) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(":memory:", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(&config.Config{DataDir: dir, Port: 7357}, st, "tok", nil, "test", log.New(io.Discard, "", 0))
	if enable {
		if s.LAN, err = LoadLAN(dir); err != nil {
			t.Fatal(err)
		}
	}
	return s, s.Handler()
}

func do(h http.Handler, method, path, remote, host string, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = remote
	r.Host = host
	if body != "" {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const phone, lanHost = "192.168.1.50:51000", "192.168.1.10:7357"

func TestLANDisabledRejectsNetwork(t *testing.T) {
	_, h := lanServer(t, false)
	if w := do(h, "GET", "/api/snapshot", phone, lanHost, "", nil); w.Code != http.StatusForbidden {
		t.Errorf("status %d", w.Code)
	}
	if w := do(h, "GET", "/api/snapshot", "127.0.0.1:5000", "127.0.0.1:7357", "", nil); w.Code != http.StatusOK {
		t.Errorf("loopback status %d", w.Code)
	}
}

func TestLANLoginFlow(t *testing.T) {
	s, h := lanServer(t, true)
	if w := do(h, "GET", "/api/snapshot", phone, lanHost, "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated api: %d", w.Code)
	}
	if w := do(h, "GET", "/", phone, lanHost, "", nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Errorf("unauthenticated page: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := do(h, "GET", "/login", phone, lanHost, "", nil); w.Code != http.StatusOK {
		t.Errorf("login page: %d", w.Code)
	}
	// ingest is never reachable from the network, even with the right token
	r := httptest.NewRequest("POST", "/api/ingest", strings.NewReader(`{}`))
	r.RemoteAddr, r.Host = phone, lanHost
	r.Header.Set("X-Huddle-Token", "tok")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("ingest from LAN: %d", w.Code)
	}
	// public internet address and domain-name Host are refused
	if w := do(h, "GET", "/login", "8.8.8.8:1234", lanHost, "", nil); w.Code != http.StatusForbidden {
		t.Errorf("public ip: %d", w.Code)
	}
	if w := do(h, "GET", "/login", phone, "evil.example.com:7357", "", nil); w.Code != http.StatusForbidden {
		t.Errorf("rebinding host: %d", w.Code)
	}
	// wrong code, then right code (lowercase with separator is accepted)
	if w := do(h, "POST", "/api/login", phone, lanHost, "code=WRONG123", nil); w.Header().Get("Location") != "/login?e=1" {
		t.Errorf("wrong code → %s", w.Header().Get("Location"))
	}
	code := strings.ToLower(s.LAN.Code[:4] + "-" + s.LAN.Code[4:])
	w2 := do(h, "POST", "/api/login", phone, lanHost, "code="+url.QueryEscape(code), nil)
	cs := w2.Result().Cookies()
	if w2.Header().Get("Location") != "/" || len(cs) != 1 || !cs[0].HttpOnly {
		t.Fatalf("login: %s %v", w2.Header().Get("Location"), cs)
	}
	if w := do(h, "GET", "/api/snapshot", phone, lanHost, "", cs[0]); w.Code != http.StatusOK {
		t.Errorf("authenticated api: %d", w.Code)
	}
	if w := do(h, "GET", "/api/snapshot", phone, lanHost, "", &http.Cookie{Name: cookieName, Value: "forged"}); w.Code != http.StatusUnauthorized {
		t.Errorf("forged cookie: %d", w.Code)
	}
}

func TestLANLockout(t *testing.T) {
	s, h := lanServer(t, true)
	for i := 0; i < maxFailures; i++ {
		do(h, "POST", "/api/login", phone, lanHost, "code=NOPE", nil)
	}
	// even the right code is refused while locked
	w := do(h, "POST", "/api/login", phone, lanHost, "code="+s.LAN.Code, nil)
	if w.Header().Get("Location") != "/login?e=2" || len(w.Result().Cookies()) != 0 {
		t.Errorf("locked device got in: %s", w.Header().Get("Location"))
	}
	// another device is not affected
	w = do(h, "POST", "/api/login", "192.168.1.77:4000", lanHost, "code="+s.LAN.Code, nil)
	if w.Header().Get("Location") != "/" {
		t.Errorf("other device blocked: %s", w.Header().Get("Location"))
	}
}

func TestLANGlobalLockout(t *testing.T) {
	s, h := lanServer(t, true)
	// an attacker rotating addresses never trips the per-device limit…
	for i := 0; i < maxGlobalFailures; i++ {
		do(h, "POST", "/api/login", "192.168.2."+strconv.Itoa(i+1)+":4000", lanHost, "code=NOPE", nil)
	}
	// …but the global ceiling stops further attempts, even with the right code
	w := do(h, "POST", "/api/login", "192.168.3.3:4000", lanHost, "code="+s.LAN.Code, nil)
	if w.Header().Get("Location") != "/login?e=2" {
		t.Errorf("global lockout not applied: %s", w.Header().Get("Location"))
	}
	// loopback access is unaffected by LAN lockouts
	if w := do(h, "GET", "/api/snapshot", "127.0.0.1:5000", "127.0.0.1:7357", "", nil); w.Code != 200 {
		t.Errorf("loopback blocked: %d", w.Code)
	}
}

func TestLANPublicAssetsOnlyIcons(t *testing.T) {
	s, _ := lanServer(t, true)
	s.Static = web.Files
	h := s.Handler()
	for _, p := range []string{"/icon.svg", "/icon-192.png", "/apple-touch-icon.png", "/manifest.webmanifest"} {
		if w := do(h, "GET", p, phone, lanHost, "", nil); w.Code != http.StatusOK {
			t.Errorf("%s before login: %d", p, w.Code)
		}
	}
	if w := do(h, "GET", "/manifest.webmanifest", phone, lanHost, "", nil); !strings.HasPrefix(w.Header().Get("Content-Type"), "application/manifest+json") {
		t.Errorf("manifest content-type %q", w.Header().Get("Content-Type"))
	}
	// Everything else still requires the access code.
	for _, p := range []string{"/", "/app.js", "/api/snapshot", "/api/providers", "/i18n/es.json"} {
		if w := do(h, "GET", p, phone, lanHost, "", nil); w.Code == http.StatusOK {
			t.Errorf("%s served without login", p)
		}
	}
}
