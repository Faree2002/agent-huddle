package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func postJSON(t *testing.T, e *env, path, origin, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.base+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestFeedbackEndpoint(t *testing.T) {
	e := start(t)
	var opened []string
	e.srv.OpenFeedback = func(kind string) error { opened = append(opened, kind); return nil }
	e.srv.ExportDiagnostics = func() (string, error) { return "/data/diagnostics/a.zip", nil }

	for _, kind := range []string{"bug", "idea", "security", "gemini-terms"} {
		if code, _ := postJSON(t, e, "/api/feedback", e.base, `{"kind":"`+kind+`"}`); code != http.StatusNoContent {
			t.Errorf("%s: status %d", kind, code)
		}
	}
	for _, body := range []string{`{"kind":"https://example.com"}`, `{}`, `x`} {
		if code, _ := postJSON(t, e, "/api/feedback", e.base, body); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", body, code)
		}
	}
	if code, body := postJSON(t, e, "/api/diagnostics/export", e.base, `{}`); code != http.StatusOK || !strings.Contains(body, `"name":"a.zip"`) {
		t.Errorf("export: %d %s", code, body)
	}
	if got := strings.Join(opened, " "); got != "bug idea security gemini-terms" {
		t.Errorf("opened %q", got)
	}
}

// Neither another web page nor a phone on the LAN can open windows or write files on this PC.
func TestFeedbackGuards(t *testing.T) {
	bad := func(string) error { t.Error("the browser was opened"); return nil }
	badExport := func() (string, error) { t.Error("a file was written"); return "", nil }
	e := start(t)
	e.srv.OpenFeedback, e.srv.ExportDiagnostics = bad, badExport
	s, h := lanServer(t, true)
	s.OpenFeedback, s.ExportDiagnostics = bad, badExport
	cs := do(h, "POST", "/api/login", phone, lanHost, "code="+url.QueryEscape(s.LAN.Code), nil).Result().Cookies()
	if len(cs) != 1 {
		t.Fatalf("login failed: %v", cs)
	}
	for _, path := range []string{"/api/feedback", "/api/diagnostics/export"} {
		for _, origin := range []string{"", "http://evil.example.com"} {
			if code, _ := postJSON(t, e, path, origin, `{"kind":"bug"}`); code != http.StatusForbidden {
				t.Errorf("%s origin %q: status %d, want 403", path, origin, code)
			}
		}
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"kind":"bug"}`))
		r.RemoteAddr, r.Host = phone, lanHost
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+lanHost)
		r.AddCookie(cs[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s from a phone: status %d, want 403", path, w.Code)
		}
	}
}
