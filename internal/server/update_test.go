package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/update"
)

type fakeUpdates struct {
	mu      sync.Mutex
	st      update.Status
	actions []string
}

func (f *fakeUpdates) Status() update.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}
func (f *fakeUpdates) Install() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, "install")
	f.st.State = update.StateInstalling
	return nil
}
func (f *fakeUpdates) Postpone() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, "postpone")
	f.st.State = update.StatePostponed
}
func (f *fakeUpdates) SetAuto(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, "auto="+map[bool]string{true: "on", false: "off"}[on])
	f.st.AutoUpdate = on
	f.st.State = update.StateDisabled
	return nil
}

func postUpdate(t *testing.T, e *env, origin, body string) (*http.Response, update.Status) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+"/api/update", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st update.Status
	json.NewDecoder(resp.Body).Decode(&st)
	return resp, st
}

func getUpdate(t *testing.T, e *env) update.Status {
	t.Helper()
	resp, err := http.Get(e.base + "/api/update")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st update.Status
	json.NewDecoder(resp.Body).Decode(&st)
	return st
}

// A phone on the LAN, even logged in, neither sees the notice nor can install, postpone or
// disable updates on the PC.
func TestUpdateAPINotFromLAN(t *testing.T) {
	s, h := lanServer(t, true)
	f := &fakeUpdates{st: update.Status{State: update.StateAvailable, Version: "9.0.0"}}
	s.Updates = f
	code := s.LAN.Code
	w := do(h, "POST", "/api/login", phone, lanHost, "code="+code, nil)
	cs := w.Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("login: %v", cs)
	}
	g := do(h, "GET", "/api/update", phone, lanHost, "", cs[0])
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), `"unsupported"`) {
		t.Fatalf("GET from LAN: %d %s", g.Code, g.Body.String())
	}
	r := httptest.NewRequest("POST", "/api/update", strings.NewReader(`{"action":"install"}`))
	r.RemoteAddr, r.Host = phone, lanHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+lanHost)
	r.AddCookie(cs[0])
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden || len(f.actions) != 0 {
		t.Fatalf("POST from LAN: %d, actions %v", rec.Code, f.actions)
	}
}

// Without an updater (huddle serve, other systems) the API says so and the UI shows nothing.
func TestUpdateAPIWithoutUpdater(t *testing.T) {
	e := start(t)
	if st := getUpdate(t, e); st.State != "unsupported" {
		t.Fatalf("status %+v", st)
	}
	if r, _ := postUpdate(t, e, e.base, `{"action":"install"}`); r.StatusCode != http.StatusNotFound {
		t.Fatalf("install without updater: %d", r.StatusCode)
	}
}

// S3: the UI reads the notice and sends "Actualizar", "Posponer" and "No buscar actualizaciones".
func TestUpdateAPIActions(t *testing.T) {
	e := start(t)
	f := &fakeUpdates{st: update.Status{State: update.StateAvailable, Current: "0.5.0", Version: "9.0.0", AutoUpdate: true}}
	e.srv.Updates = f
	if st := getUpdate(t, e); st.State != update.StateAvailable || st.Version != "9.0.0" {
		t.Fatalf("status %+v", st)
	}
	if r, _ := postUpdate(t, e, "http://evil.example.com", `{"action":"install"}`); r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin: %d", r.StatusCode)
	}
	if r, _ := postUpdate(t, e, e.base, `{"action":"reboot"}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown action: %d", r.StatusCode)
	}
	for _, c := range []struct {
		body  string
		state update.State
	}{
		{`{"action":"postpone"}`, update.StatePostponed},
		{`{"action":"disable"}`, update.StateDisabled},
		{`{"action":"enable"}`, update.StateDisabled},
		{`{"action":"install"}`, update.StateInstalling},
	} {
		r, st := postUpdate(t, e, e.base, c.body)
		if r.StatusCode != http.StatusOK || st.State != c.state {
			t.Fatalf("%s: %d %+v", c.body, r.StatusCode, st)
		}
	}
	if got := strings.Join(f.actions, ","); got != "postpone,auto=off,auto=on,install" {
		t.Fatalf("actions %s", got)
	}
}
