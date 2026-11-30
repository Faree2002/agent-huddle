package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Linked LAN devices. Each successful login gets a random session token (the cookie); only its
// SHA-256 is saved, in lan-devices.json, so the file alone does not let anyone in. Revoking a device
// deletes its entry; the other devices keep working.

const (
	devicesFile = "lan-devices.json"
	deviceTTL   = 30 * 24 * time.Hour // same as the cookie
	maxDevices  = 50                  // the oldest is dropped beyond this
)

type device struct {
	ID      string `json:"id"`      // public identifier, shown on the PC to revoke the device
	Hash    string `json:"hash"`    // hex SHA-256 of the session token
	Created int64  `json:"created"` // unix seconds
	IP      string `json:"ip"`      // address at login
	Agent   string `json:"agent"`   // short browser label (from User-Agent)
}

// DeviceInfo is what the PC sees about a linked device.
type DeviceInfo struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	IP      string `json:"ip"`
	Agent   string `json:"agent"`
}

func (d *device) expired(now time.Time) bool { return now.Sub(time.Unix(d.Created, 0)) > deviceTTL }

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func loadDevices(path string) ([]*device, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var devs []*device
	if err := json.Unmarshal(b, &devs); err != nil {
		// A broken file only means every device has to enter the code again.
		return nil, nil
	}
	now := time.Now()
	out := devs[:0]
	for _, d := range devs {
		if d != nil && d.ID != "" && len(d.Hash) == 64 && !d.expired(now) {
			out = append(out, d)
		}
	}
	return out, nil
}

// saveDevices writes the list. Caller holds mu.
func (l *LAN) saveDevices() error {
	b, err := json.MarshalIndent(l.devices, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(l.dir, devicesFile), b)
}

// writeFileAtomic replaces path with data (0600) through a temporary file and a rename.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// addDevice links a new device and returns its session token (the cookie value).
func (l *LAN) addDevice(ip, userAgent string) (string, error) {
	token, err := randHex(32)
	if err != nil {
		return "", err
	}
	id, err := randHex(8)
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	prev := l.devices
	var kept []*device
	for _, d := range prev {
		if !d.expired(now) {
			kept = append(kept, d)
		}
	}
	kept = append(kept, &device{ID: id, Hash: tokenHash(token), Created: now.Unix(), IP: ip, Agent: agentLabel(userAgent)})
	if n := len(kept); n > maxDevices {
		kept = kept[n-maxDevices:]
	}
	l.devices = kept
	if err := l.saveDevices(); err != nil {
		l.devices = prev
		return "", err
	}
	return token, nil
}

// deviceFor returns the linked, unexpired device whose token is token, or nil.
func (l *LAN) deviceFor(token string) *device {
	if token == "" {
		return nil
	}
	h := tokenHash(token)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, d := range l.devices {
		if d.Hash == h && !d.expired(now) {
			return d
		}
	}
	return nil
}

// Devices lists the linked devices, oldest first.
func (l *LAN) Devices() []DeviceInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []DeviceInfo{}
	now := time.Now()
	for _, d := range l.devices {
		if !d.expired(now) {
			out = append(out, DeviceInfo{ID: d.ID, Created: d.Created, IP: d.IP, Agent: d.Agent})
		}
	}
	return out
}

// Revoke unlinks one device. It reports false when id is unknown.
func (l *LAN) Revoke(id string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, d := range l.devices {
		if d.ID != id {
			continue
		}
		prev := l.devices
		l.devices = append(append([]*device(nil), prev[:i]...), prev[i+1:]...)
		if err := l.saveDevices(); err != nil {
			l.devices = prev
			return false, err
		}
		close(l.changed) // wake open streams so they re-check their cookie
		l.changed = make(chan struct{})
		l.clearPairLocked()
		return true, nil
	}
	return false, nil
}

// revoked returns a channel that is closed at the next revocation.
func (l *LAN) revoked() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.changed
}

// agentLabel keeps a short, printable browser label ("Android · Chrome") so the user can tell
// devices apart; the full User-Agent is not stored.
func agentLabel(ua string) string {
	var sys, br string
	switch {
	case strings.Contains(ua, "iPhone"):
		sys = "iPhone"
	case strings.Contains(ua, "iPad"):
		sys = "iPad"
	case strings.Contains(ua, "Android"):
		sys = "Android"
	case strings.Contains(ua, "Windows"):
		sys = "Windows"
	case strings.Contains(ua, "Mac OS"):
		sys = "Mac"
	case strings.Contains(ua, "Linux"):
		sys = "Linux"
	}
	switch {
	case strings.Contains(ua, "Edg/"):
		br = "Edge"
	case strings.Contains(ua, "Firefox/"):
		br = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		br = "Chrome"
	case strings.Contains(ua, "Safari/"):
		br = "Safari"
	}
	label := strings.Trim(sys+" · "+br, " ·")
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, label)
}

// ---- management from this PC ----

// pcOnly lets through requests from this PC; POSTs must also be same-origin JSON (no CSRF).
func (s *Server) pcOnly(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopback(r) || (r.Method != http.MethodGet && (!s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"))) {
		http.Error(w, "solo desde esta PC", http.StatusForbidden)
		return false
	}
	return true
}

// handleLANState shows the access code and the linked devices (only on this PC).
func (s *Server) handleLANState(w http.ResponseWriter, r *http.Request) {
	if !s.pcOnly(w, r) {
		return
	}
	if s.LAN == nil {
		writeJSON(w, r, map[string]any{"enabled": false, "code": "", "devices": []DeviceInfo{}})
		return
	}
	writeJSON(w, r, map[string]any{"enabled": true, "code": s.LAN.CurrentCode(), "devices": s.LAN.Devices()})
}

func (s *Server) handleLANRotate(w http.ResponseWriter, r *http.Request) {
	if !s.pcOnly(w, r) {
		return
	}
	if s.LAN == nil {
		http.Error(w, "acceso por red deshabilitado", http.StatusConflict)
		return
	}
	code, err := s.LAN.RotateCode()
	if err != nil {
		s.Log.Printf("acceso por red: no se pudo cambiar el código: %v", err)
		http.Error(w, "no se pudo guardar el código", http.StatusInternalServerError)
		return
	}
	s.Log.Printf("acceso por red: código de acceso cambiado")
	writeJSON(w, r, map[string]any{"code": code})
}

func (s *Server) handleLANRevoke(w http.ResponseWriter, r *http.Request) {
	if !s.pcOnly(w, r) {
		return
	}
	if s.LAN == nil {
		http.Error(w, "acceso por red deshabilitado", http.StatusConflict)
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil || in.ID == "" {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	ok, err := s.LAN.Revoke(in.ID)
	switch {
	case err != nil:
		s.Log.Printf("acceso por red: no se pudo revocar el dispositivo: %v", err)
		http.Error(w, "no se pudo guardar", http.StatusInternalServerError)
	case !ok:
		http.Error(w, "dispositivo no encontrado", http.StatusNotFound)
	default:
		s.Log.Printf("acceso por red: dispositivo %s desconectado", in.ID)
		writeJSON(w, r, map[string]any{"ok": true})
	}
}
