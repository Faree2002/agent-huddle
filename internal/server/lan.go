package server

import (
	"crypto/rand"
	"crypto/subtle"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// LAN access (opt-in with `huddle serve --lan`).
//
// Rules:
//   - requests from this PC (loopback) work as before, no login;
//   - requests from other devices need a session cookie obtained with the access code; each
//     device gets its own cookie, which can be revoked from this PC without touching the others;
//   - the access code can be rotated from this PC; linked devices stay linked;
//   - the ingest endpoint is never reachable from the network;
//   - repeated wrong codes lock that IP out for a while. There is no global ceiling: it would let
//     anyone on the network lock the real phone out. The code has ~40 bits, so 5 tries per IP
//     every 5 minutes does not make guessing practical even with many addresses.

const (
	cookieName   = "huddle_session"
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O/1/I
	codeLen      = 8
	maxFailures  = 5
	lockout      = 5 * time.Minute
	maxFailIPs   = 10000 // bounded memory for the per-IP counters
)

// LAN holds the access code, the linked devices and login throttling.
type LAN struct {
	// Code is the access code when LAN access started. It can be rotated later: read the current
	// one with CurrentCode.
	Code string

	dir     string
	mu      sync.Mutex
	code    string
	devices []*device
	changed chan struct{} // closed and replaced whenever a device is revoked
	fails   map[string]*failRec

	// One-time pairing QR (lan_pair.go): SHA-256 of the current token and when it expires. Only in
	// memory; nil when there is no usable QR.
	pairHash []byte
	pairExp  time.Time
}

type failRec struct {
	n     int
	until time.Time
}

// LoadLAN reads (or creates) the access code and the linked devices in dataDir.
func LoadLAN(dataDir string) (*LAN, error) {
	code, err := loadOrCreate(filepath.Join(dataDir, "lan-code"), newCode)
	if err != nil {
		return nil, err
	}
	devs, err := loadDevices(filepath.Join(dataDir, devicesFile))
	if err != nil {
		return nil, err
	}
	code = normCode(code)
	return &LAN{Code: code, dir: dataDir, code: code, devices: devs, changed: make(chan struct{}),
		fails: map[string]*failRec{}}, nil
}

func newCode() (string, error) {
	b := make([]byte, codeLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, codeLen)
	for i, v := range b {
		out[i] = codeAlphabet[int(v)%len(codeAlphabet)]
	}
	return string(out), nil
}

// CurrentCode is the access code a new device must enter.
func (l *LAN) CurrentCode() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.code
}

// RotateCode replaces the access code (and saves it). Linked devices keep their cookies.
func (l *LAN) RotateCode() (string, error) {
	c, err := newCode()
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := writeFileAtomic(filepath.Join(l.dir, "lan-code"), []byte(c)); err != nil {
		return "", err
	}
	l.code = c // Code keeps the starting value: it is read without the lock
	l.clearPairLocked()
	return c, nil
}

func (l *LAN) codeOK(code string) bool {
	return subtle.ConstantTimeCompare([]byte(code), []byte(l.CurrentCode())) == 1
}

func loadOrCreate(path string, gen func() (string, error)) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(b)); len(v) >= codeLen {
			return v, nil
		}
	}
	v, err := gen()
	if err != nil {
		return "", err
	}
	return v, os.WriteFile(path, []byte(v), 0o600)
}

func normCode(s string) string {
	s = strings.ToUpper(s)
	s = strings.NewReplacer(" ", "", "-", "", "\t", "", "\n", "", "\r", "").Replace(s)
	return s
}

func (l *LAN) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	return l.deviceFor(c.Value) != nil
}

// locked reports whether ip is locked out after too many wrong codes.
func (l *LAN) locked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[ip]
	return f != nil && f.n >= maxFailures && time.Now().Before(f.until)
}

func (l *LAN) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.fails[ip]
	if f == nil || time.Now().After(f.until) {
		f = &failRec{}
		l.fails[ip] = f
	}
	f.n++
	f.until = time.Now().Add(lockout)
	if len(l.fails) > 1000 { // bounded memory
		now := time.Now()
		for k, v := range l.fails {
			if k != ip && (now.After(v.until) || len(l.fails) > maxFailIPs) {
				delete(l.fails, k)
			}
		}
	}
}

func (l *LAN) ok(ip string) {
	l.mu.Lock()
	delete(l.fails, ip)
	l.mu.Unlock()
}

func remoteIP(r *http.Request) net.IP {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	return net.ParseIP(h)
}

func isLoopback(r *http.Request) bool {
	ip := remoteIP(r)
	return ip != nil && ip.IsLoopback()
}

// publicAsset are static files served to LAN devices before login: the login page's icon and the
// files a phone reads when adding Huddle to its home screen. They contain no data.
var publicAsset = map[string]bool{
	"/icon.svg": true, "/icon-alert.svg": true, "/icon-192.png": true, "/icon-512.png": true,
	"/apple-touch-icon.png": true, "/manifest.webmanifest": true,
	"/fonts/bricolage-grotesque.woff2": true, "/fonts/instrument-sans.woff2": true,
}

// lanGate decides whether a non-loopback request may continue. It writes the response itself
// when it returns false.
func (s *Server) lanGate(w http.ResponseWriter, r *http.Request) bool {
	if s.LAN == nil {
		http.Error(w, "acceso por red deshabilitado", http.StatusForbidden)
		return false
	}
	ip := remoteIP(r)
	if ip == nil || !(ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		http.Error(w, "solo red local", http.StatusForbidden)
		return false
	}
	p := r.URL.Path
	switch {
	case p == "/api/ingest":
		http.Error(w, "no disponible por red", http.StatusForbidden)
		return false
	case p == "/login" || p == "/api/login" || p == "/pair" || p == "/style.css" || publicAsset[p]:
		return true
	case s.LAN.authed(r):
		return true
	case strings.HasPrefix(p, "/api/"):
		http.Error(w, "sesión requerida", http.StatusUnauthorized)
		return false
	default:
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return false
	}
}

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	d := s.dict(lang)
	tr := func(k string) string { return html.EscapeString(d[k]) }
	msg := ""
	switch r.URL.Query().Get("e") {
	case "1":
		msg = tr("login.err_code")
	case "2":
		msg = tr("login.err_locked")
	case "3":
		msg = tr("login.err_qr")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Accept-Language")
	_, _ = w.Write([]byte(`<!doctype html><html lang="` + lang + `" data-theme="auto"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1"><title>Agent Huddle</title>
<link rel="stylesheet" href="style.css"><link rel="icon" type="image/svg+xml" href="icon.svg"><link rel="apple-touch-icon" href="apple-touch-icon.png"><meta name="robots" content="noindex, nofollow"></head><body><main class="login">
<img class="login-logo" src="icon.svg" alt="" width="56" height="56">
<h1>Agent Huddle</h1>
<p>` + tr("login.intro") + `</p>
<form method="post" action="api/login">
<input type="text" name="code" autocomplete="off" autocapitalize="characters" spellcheck="false" maxlength="16" required autofocus aria-label="` + tr("login.code_label") + `">
<button class="btn primary" type="submit">` + tr("login.submit") + `</button>
</form><p class="login-err" role="alert">` + msg + `</p></main></body></html>`))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.LAN == nil {
		http.NotFound(w, r)
		return
	}
	ip := "?"
	if p := remoteIP(r); p != nil {
		ip = p.String()
	}
	if s.LAN.locked(ip) {
		http.Redirect(w, r, "/login?e=2", http.StatusSeeOther)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	code := normCode(r.PostFormValue("code"))
	if !s.LAN.codeOK(code) {
		s.LAN.fail(ip)
		s.Log.Printf("acceso por red: código incorrecto desde %s", ip)
		http.Redirect(w, r, "/login?e=1", http.StatusSeeOther)
		return
	}
	s.LAN.ok(ip)
	token, err := s.LAN.addDevice(ip, r.UserAgent())
	if err != nil {
		s.Log.Printf("acceso por red: no se pudo guardar el dispositivo %s: %v", ip, err)
		http.Error(w, "no se pudo guardar el dispositivo", http.StatusInternalServerError)
		return
	}
	s.Log.Printf("acceso por red: dispositivo %s autorizado", ip)
	setDeviceCookie(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// setDeviceCookie gives a newly linked device its session cookie (code login and QR pairing).
func setDeviceCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(deviceTTL / time.Second)})
}

// LANAddrs lists this machine's private IPv4 addresses (what to type on the phone).
func LANAddrs() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip := n.IP.To4(); ip != nil && ip.IsPrivate() {
				out = append(out, ip.String())
			}
		}
	}
	return out
}
