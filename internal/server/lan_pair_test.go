package server

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

type pairResp struct {
	ExpiresAt int64 `json:"expires_at"`
	Options   []struct {
		Addr    string   `json:"addr"`
		URL     string   `json:"url"`
		Modules []string `json:"modules"`
	} `json:"options"`
}

// pairServer is a LAN-enabled server whose PC has the given private addresses.
func pairServer(t *testing.T, addrs ...string) (*Server, http.Handler) {
	t.Helper()
	s, h := lanServer(t, true)
	s.lanAddrs = func() []string { return addrs }
	return s, h
}

// newPair asks the PC for a pairing QR and returns the response and the token it carries.
func newPair(t *testing.T, h http.Handler) (pairResp, string) {
	t.Helper()
	w := pcJSON(h, "POST", "/api/lan/pair", `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/lan/pair: %d %s", w.Code, w.Body)
	}
	var out pairResp
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Options) == 0 {
		t.Fatal("no pairing options")
	}
	u, err := url.Parse(out.Options[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	return out, u.Query().Get("t")
}

func pairGet(h http.Handler, remote, token string) *httptest.ResponseRecorder {
	return do(h, "GET", "/pair?t="+url.QueryEscape(token), remote, lanHost, "", nil)
}

func TestLANPairOnlyFromThisPC(t *testing.T) {
	s, h := pairServer(t, "192.168.1.10")
	c := login(t, s, h, phone)
	tests := []struct {
		name          string
		remote, host  string
		origin, ctype string
		cookie        *http.Cookie
		want          int
	}{
		{"linked phone", phone, lanHost, "http://" + lanHost, "application/json", c, http.StatusForbidden},
		{"PC without JSON content type", pc, pcHost, pcOrigin, "text/plain", nil, http.StatusForbidden},
		{"PC without Origin", pc, pcHost, "", "application/json", nil, http.StatusForbidden},
		{"PC same-origin JSON", pc, pcHost, pcOrigin, "application/json", nil, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/lan/pair", strings.NewReader("{}"))
			r.RemoteAddr, r.Host = tc.remote, tc.host
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			r.Header.Set("Content-Type", tc.ctype)
			if tc.cookie != nil {
				r.AddCookie(tc.cookie)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Errorf("status %d, want %d", w.Code, tc.want)
			}
		})
	}
}

func TestLANPairWhenDisabled(t *testing.T) {
	_, h := lanServer(t, false)
	if w := pcJSON(h, "POST", "/api/lan/pair", `{}`); w.Code != http.StatusConflict {
		t.Errorf("pair with LAN off: %d", w.Code)
	}
	if w := do(h, "GET", "/pair?t=x", pc, pcHost, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("/pair with LAN off: %d", w.Code)
	}
}

func TestLANPairResponseShape(t *testing.T) {
	_, h := pairServer(t, "192.168.1.10", "10.0.0.7")
	before := time.Now().Unix()
	out, tok := newPair(t, h)
	if out.ExpiresAt < before+299 || out.ExpiresAt > time.Now().Unix()+301 {
		t.Errorf("expires_at %d, want about now+300", out.ExpiresAt)
	}
	if len(out.Options) != 2 {
		t.Fatalf("options: %+v", out.Options)
	}
	if len(tok) < 40 {
		t.Errorf("token too short: %d chars", len(tok))
	}
	for i, addr := range []string{"192.168.1.10", "10.0.0.7"} {
		o := out.Options[i]
		want := "http://" + addr + ":7357/pair?t=" + tok
		if o.Addr != addr || o.URL != want {
			t.Errorf("option %d: %s %s, want %s %s", i, o.Addr, o.URL, addr, want)
		}
		n := len(o.Modules)
		if n < 21 || n%2 == 0 {
			t.Errorf("option %d: QR size %d", i, n)
		}
		for _, row := range o.Modules {
			if len(row) != n || strings.Trim(row, "01") != "" {
				t.Fatalf("option %d: bad row %q (size %d)", i, row, n)
			}
		}
		// Finder pattern in the top-left corner: the first row starts with 7 dark modules.
		if !strings.HasPrefix(o.Modules[0], "1111111") {
			t.Errorf("option %d: no finder pattern (quiet zone included?): %q", i, o.Modules[0])
		}
	}
}

func TestLANPairWithoutAddresses(t *testing.T) {
	_, h := pairServer(t)
	w := pcJSON(h, "POST", "/api/lan/pair", `{}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"options":[]`) {
		t.Errorf("no addresses: %d %s", w.Code, w.Body)
	}
}

func TestLANPairLinksDeviceOnce(t *testing.T) {
	_, h := pairServer(t, "192.168.1.10")
	_, tok := newPair(t, h)
	w := pairGet(h, phone, tok)
	cs := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(cs) != 1 {
		t.Fatalf("valid QR: %d %s %v", w.Code, w.Header().Get("Location"), cs)
	}
	c := cs[0]
	if c.Name != cookieName || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.MaxAge != int(deviceTTL/time.Second) {
		t.Errorf("cookie differs from the code login: %+v", c)
	}
	if snapshotCode(h, phone, c) != http.StatusOK {
		t.Error("paired device not authorized")
	}
	if devs := lanState(t, h).Devices; len(devs) != 1 || devs[0].IP != "192.168.1.50" {
		t.Errorf("devices: %+v", devs)
	}
	// Revocable like any device.
	if w := pcJSON(h, "POST", "/api/lan/revoke", `{"id":"`+lanState(t, h).Devices[0].ID+`"}`); w.Code != 200 {
		t.Fatalf("revoke: %d", w.Code)
	}
	if snapshotCode(h, phone, c) != http.StatusUnauthorized {
		t.Error("revoked paired device still authorized")
	}
	// Second use of the same QR fails.
	w = pairGet(h, "192.168.1.60:4000", tok)
	if w.Header().Get("Location") != "/login?e=3" || len(w.Result().Cookies()) != 0 {
		t.Errorf("reused QR: %s %v", w.Header().Get("Location"), w.Result().Cookies())
	}
}

func TestLANPairSingleUseUnderConcurrency(t *testing.T) {
	_, h := pairServer(t, "192.168.1.10")
	_, tok := newPair(t, h)
	var mu sync.Mutex
	ok := 0
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := pairGet(h, "192.168.4."+strconv.Itoa(i+1)+":4000", tok)
			if w.Header().Get("Location") == "/" {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if ok != 1 {
		t.Errorf("QR used %d times", ok)
	}
}

func TestLANPairInvalidTokens(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, s *Server, h http.Handler, tok string) string
	}{
		{"unknown token", func(t *testing.T, s *Server, h http.Handler, tok string) string { return "nope" }},
		{"empty token", func(t *testing.T, s *Server, h http.Handler, tok string) string { return "" }},
		{"expired", func(t *testing.T, s *Server, h http.Handler, tok string) string {
			s.LAN.mu.Lock()
			s.LAN.pairExp = time.Now().Add(-time.Second)
			s.LAN.mu.Unlock()
			return tok
		}},
		{"replaced by a new QR", func(t *testing.T, s *Server, h http.Handler, tok string) string {
			newPair(t, h)
			return tok
		}},
		{"code rotated", func(t *testing.T, s *Server, h http.Handler, tok string) string {
			if w := pcJSON(h, "POST", "/api/lan/rotate", `{}`); w.Code != 200 {
				t.Fatalf("rotate: %d", w.Code)
			}
			return tok
		}},
		{"device revoked", func(t *testing.T, s *Server, h http.Handler, tok string) string {
			login(t, s, h, "192.168.1.99:4000")
			id := lanState(t, h).Devices[0].ID
			if w := pcJSON(h, "POST", "/api/lan/revoke", `{"id":"`+id+`"}`); w.Code != 200 {
				t.Fatalf("revoke: %d", w.Code)
			}
			return tok
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, h := pairServer(t, "192.168.1.10")
			_, tok := newPair(t, h)
			use := tc.setup(t, s, h, tok)
			w := pairGet(h, phone, use)
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login?e=3" || len(w.Result().Cookies()) != 0 {
				t.Errorf("got %d %s %v", w.Code, w.Header().Get("Location"), w.Result().Cookies())
			}
		})
	}
}

func TestLANPairFailuresCountTowardLockout(t *testing.T) {
	s, h := pairServer(t, "192.168.1.10")
	for i := 0; i < maxFailures; i++ {
		pairGet(h, phone, "nope")
	}
	_, tok := newPair(t, h)
	if w := pairGet(h, phone, tok); w.Header().Get("Location") != "/login?e=2" || len(w.Result().Cookies()) != 0 {
		t.Errorf("locked IP: %s", w.Header().Get("Location"))
	}
	// The code login is locked too: same counter.
	if w := do(h, "POST", "/api/login", phone, lanHost, "code="+s.LAN.CurrentCode(), nil); w.Header().Get("Location") != "/login?e=2" {
		t.Errorf("code login after QR failures: %s", w.Header().Get("Location"))
	}
	// The lock did not burn the QR: another device can still use it.
	if w := pairGet(h, "192.168.1.77:4000", tok); w.Header().Get("Location") != "/" {
		t.Errorf("other device: %s", w.Header().Get("Location"))
	}
}

func TestLANPairHeaders(t *testing.T) {
	_, h := pairServer(t, "192.168.1.10")
	_, tok := newPair(t, h)
	for _, tc := range []struct{ name, remote, token string }{
		{"valid", "192.168.1.51:4000", tok}, {"invalid", "192.168.1.52:4000", "nope"},
	} {
		name := tc.name
		w := pairGet(h, tc.remote, tc.token)
		if w.Code != http.StatusSeeOther {
			t.Errorf("%s: status %d", name, w.Code)
		}
		if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy %q", name, got)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control %q", name, got)
		}
	}
	if w := pcJSON(h, "POST", "/api/lan/pair", `{}`); w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("pair response cacheable: %q", w.Header().Get("Cache-Control"))
	}
}

func TestLANPairTokenNeverLogged(t *testing.T) {
	s, h := pairServer(t, "192.168.1.10")
	var buf bytes.Buffer
	s.Log = log.New(&buf, "", 0)
	_, tok := newPair(t, h)
	pairGet(h, phone, tok)
	pairGet(h, "192.168.1.61:4000", tok)
	pairGet(h, "192.168.1.62:4000", "nope-"+tok[:10])
	if buf.Len() == 0 {
		t.Fatal("nothing logged")
	}
	if strings.Contains(buf.String(), tok) || strings.Contains(buf.String(), tok[:10]) || strings.Contains(buf.String(), "/pair?") {
		t.Errorf("token in log:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "emparejado por QR") {
		t.Errorf("pairing not logged:\n%s", buf.String())
	}
}

func TestLANPairTokenStoredOnlyAsHash(t *testing.T) {
	s, h := pairServer(t, "192.168.1.10")
	_, tok := newPair(t, h)
	s.LAN.mu.Lock()
	defer s.LAN.mu.Unlock()
	if bytes.Contains(s.LAN.pairHash, []byte(tok)) || len(s.LAN.pairHash) != 32 {
		t.Errorf("pair token not stored as a SHA-256 hash: %d bytes", len(s.LAN.pairHash))
	}
}

func TestLoginPageQRError(t *testing.T) {
	s, _ := lanServer(t, true)
	s.Static = fstest.MapFS{"i18n/es.json": {Data: []byte(`{"login.err_qr":"El QR venció o ya se usó."}`)}}
	h := s.Handler()
	w := do(h, "GET", "/login?e=3", phone, lanHost, "", nil)
	if !strings.Contains(w.Body.String(), "El QR venció o ya se usó.") {
		t.Errorf("login page without the QR error:\n%s", w.Body)
	}
}

// A QR scanner app may prefetch the link with HEAD: that must not use up the token.
func TestLANPairHeadDoesNotConsume(t *testing.T) {
	_, h := pairServer(t, "192.168.1.10")
	_, tok := newPair(t, h)
	w := do(h, http.MethodHead, "/pair?t="+url.QueryEscape(tok), phone, lanHost, "", nil)
	if w.Code != http.StatusOK || len(w.Result().Cookies()) != 0 {
		t.Fatalf("HEAD: %d %v", w.Code, w.Result().Cookies())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("HEAD Cache-Control %q", got)
	}
	if devs := lanState(t, h).Devices; len(devs) != 0 {
		t.Errorf("HEAD linked a device: %+v", devs)
	}
	if w := pairGet(h, phone, tok); w.Header().Get("Location") != "/" {
		t.Errorf("GET after HEAD: %s", w.Header().Get("Location"))
	}
}
