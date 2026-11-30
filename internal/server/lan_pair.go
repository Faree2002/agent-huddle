package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"
)

// Pairing a phone with a QR. The PC asks for a one-time token (POST /api/lan/pair) and shows it as
// a QR with the URL /pair?t=<token>; the phone opens it and is linked exactly as if it had typed
// the access code (same cookie, same device list, revocable).
//
// Rules:
//   - one token at a time; a new one replaces the previous one; rotating the code or revoking a
//     device also clears it;
//   - it expires after pairTTL and works once (consumed under the LAN mutex);
//   - only its SHA-256 is kept, only in memory, and neither the token nor the URL is ever logged;
//   - a wrong, used or expired token counts as a failed attempt for the per-IP lockout.

const pairTTL = 5 * time.Minute

// newPair creates a pairing token valid until now+pairTTL and forgets the previous one.
func (l *LAN) newPair(now time.Time) (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	h := sha256.Sum256([]byte(token))
	exp := now.Add(pairTTL)
	l.mu.Lock()
	l.pairHash, l.pairExp = h[:], exp
	l.mu.Unlock()
	return token, exp, nil
}

// consumePair reports whether token is the current, unexpired pairing token and, if so, uses it
// up. A wrong token leaves the current one valid (otherwise anyone could cancel the QR).
func (l *LAN) consumePair(token string, now time.Time) bool {
	if token == "" {
		return false
	}
	h := sha256.Sum256([]byte(token))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pairHash == nil || !now.Before(l.pairExp) {
		return false
	}
	if subtle.ConstantTimeCompare(h[:], l.pairHash) != 1 {
		return false
	}
	l.clearPairLocked()
	return true
}

// clearPairLocked forgets the pairing token. Caller holds mu.
func (l *LAN) clearPairLocked() {
	l.pairHash, l.pairExp = nil, time.Time{}
}

type pairOption struct {
	Addr    string   `json:"addr"`
	URL     string   `json:"url"`
	Modules []string `json:"modules"`
}

// handleLANPair creates a pairing QR (only from this PC). One option per private address of the
// PC, all with the same token; modules are the QR rows ('1' = dark), without the quiet zone.
func (s *Server) handleLANPair(w http.ResponseWriter, r *http.Request) {
	if !s.pcOnly(w, r) {
		return
	}
	if s.LAN == nil {
		http.Error(w, "acceso por red deshabilitado", http.StatusConflict)
		return
	}
	token, exp, err := s.LAN.newPair(time.Now())
	if err != nil {
		s.Log.Printf("acceso por red: no se pudo crear el QR: %v", err)
		http.Error(w, "no se pudo crear el QR", http.StatusInternalServerError)
		return
	}
	port := strconv.Itoa(s.Cfg.Port) // the port the server listens on, never the request's Host
	opts := []pairOption{}
	for _, a := range s.lanAddrs() {
		u := "http://" + net.JoinHostPort(a, port) + "/pair?t=" + token
		mods, err := qrModules(u)
		if err != nil {
			s.Log.Printf("acceso por red: no se pudo dibujar el QR para %s: %v", a, err)
			http.Error(w, "no se pudo crear el QR", http.StatusInternalServerError)
			return
		}
		opts = append(opts, pairOption{Addr: a, URL: u, Modules: mods})
	}
	s.Log.Printf("acceso por red: QR para el celular generado")
	writeJSON(w, r, map[string]any{"expires_at": exp.Unix(), "options": opts})
}

// qrModules encodes text as a QR (error correction M) and returns its rows as '0'/'1' strings.
func qrModules(text string) ([]string, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	rows := make([]string, c.Size)
	var b strings.Builder
	for y := 0; y < c.Size; y++ {
		b.Reset()
		for x := 0; x < c.Size; x++ {
			if c.Black(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[y] = b.String()
	}
	return rows, nil
}

// handlePair is the URL inside the QR: a valid token links the device and opens the panel; any
// other goes back to the login page with a clear message.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if s.LAN == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	// GET patterns also match HEAD. Link previews and QR scanner apps prefetch with HEAD, so it
	// must not use up the one-time token.
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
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
	if !s.LAN.consumePair(r.URL.Query().Get("t"), time.Now()) {
		s.LAN.fail(ip)
		s.Log.Printf("acceso por red: QR vencido, usado o inválido desde %s", ip)
		http.Redirect(w, r, "/login?e=3", http.StatusSeeOther)
		return
	}
	s.LAN.ok(ip)
	token, err := s.LAN.addDevice(ip, r.UserAgent())
	if err != nil {
		s.Log.Printf("acceso por red: no se pudo guardar el dispositivo %s: %v", ip, err)
		http.Error(w, "no se pudo guardar el dispositivo", http.StatusInternalServerError)
		return
	}
	s.Log.Printf("acceso por red: dispositivo %s emparejado por QR", ip)
	setDeviceCookie(w, token)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
