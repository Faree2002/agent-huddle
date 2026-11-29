package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/projects"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// healthy prepares an installation where every doctor check passes.
func healthySandbox(t *testing.T) *sandbox {
	t.Helper()
	sb := newSandbox(t)
	if _, err := install.Install(sb.settings, sb.hookExe, false); err != nil {
		t.Fatal(err)
	}
	cfg := sb.cfg(t)
	if _, err := cfg.Token(true); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath(), projects.NewResolver())
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	return sb
}

func (sb *sandbox) env(webview2 error, answers ...string) doctorEnv {
	answer(answers...)
	return doctorEnv{
		hookExe:  sb.hookExe,
		webview2: func() error { return webview2 },
		confirm:  func(q string) bool { return ask(q, false) },
	}
}

func runDoctorTest(t *testing.T, env doctorEnv, fix bool) (int, string) {
	t.Helper()
	var out bytes.Buffer
	n, err := doctor(&out, env, fix)
	if err != nil {
		t.Fatalf("doctor: %v\n%s", err, out.String())
	}
	return n, out.String()
}

func TestDoctorHealthy(t *testing.T) {
	sb := healthySandbox(t)
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n != 0 {
		t.Fatalf("problems = %d, want 0\n%s", n, out)
	}
	// doctor extends status: the status report comes first, unchanged.
	statusOut := captureStdout(t, func() { _ = status() })
	if !strings.HasPrefix(out, statusOut) {
		t.Errorf("doctor must start with the status report\n--- doctor ---\n%s\n--- status ---\n%s", out, statusOut)
	}
	for _, w := range []string{"Hooks", "WebView2", "Token", "Base de datos", "Spool", "Puerto", "Todo en orden"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

// Acceptance: the hooks' exe was deleted → detected; --fix reinstalls (after confirmation).
func TestDoctorHookExeDeleted(t *testing.T) {
	sb := healthySandbox(t)
	gone := filepath.Join(sb.root, "old", "huddlew.exe")
	if _, err := install.Install(sb.settings, gone, false); err != nil {
		t.Fatal(err)
	}
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n == 0 || !strings.Contains(out, "no existe") {
		t.Fatalf("a missing hook exe must be reported (problems=%d)\n%s", n, out)
	}
	before, _ := os.ReadFile(sb.settings)

	// Declined: settings.json is not touched.
	n, out = runDoctorTest(t, sb.env(nil, "n"), true)
	if after, _ := os.ReadFile(sb.settings); !bytes.Equal(before, after) {
		t.Error("declining the confirmation must leave settings.json unchanged")
	}
	if n == 0 {
		t.Errorf("declined fix: the problem remains\n%s", out)
	}

	// Accepted: the hooks now run the installed exe.
	n, out = runDoctorTest(t, sb.env(nil, "s"), true)
	if n != 0 {
		t.Fatalf("after --fix problems = %d, want 0\n%s", n, out)
	}
	if !strings.Contains(out, "Backup:") {
		t.Errorf("the fix must report the settings.json backup\n%s", out)
	}
	assertHooksRun(t, sb.settings, sb.hookExe)
}

func assertHooksRun(t *testing.T, settings, exe string) {
	t.Helper()
	ents, err := readHookEntries(settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != len(install.ObservedEvents) {
		t.Fatalf("hook entries = %d, want %d", len(ents), len(install.ObservedEvents))
	}
	for _, e := range ents {
		if e.Command != exe {
			t.Errorf("%s runs %q, want %q", e.Event, e.Command, exe)
		}
	}
}

// args and async are checked too: a synchronous or edited entry is refreshed by --fix.
func TestDoctorHookEntryEdited(t *testing.T) {
	sb := healthySandbox(t)
	b, _ := os.ReadFile(sb.settings)
	b = bytes.Replace(b, []byte(`"async": true`), []byte(`"async": false`), 1)
	if err := os.WriteFile(sb.settings, b, 0o600); err != nil {
		t.Fatal(err)
	}
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n == 0 || !strings.Contains(out, "async") {
		t.Fatalf("a synchronous hook must be reported\n%s", out)
	}
	if n, out = runDoctorTest(t, sb.env(nil), true); n == 0 {
		t.Errorf("no confirmation (EOF) means no change: the problem remains\n%s", out)
	}
	if n, out = runDoctorTest(t, sb.env(nil, "s"), true); n != 0 {
		t.Fatalf("after --fix problems = %d\n%s", n, out)
	}
}

// Acceptance: disableAllHooks:true is detected and --fix turns the hooks back on after the user
// confirms (it also re-enables other programs' hooks, which the question says); "no" changes nothing.
func TestDoctorDisableAllHooks(t *testing.T) {
	sb := healthySandbox(t)
	var root map[string]any
	b, _ := os.ReadFile(sb.settings)
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	root["disableAllHooks"] = true
	b, _ = json.MarshalIndent(root, "", "  ")
	if err := os.WriteFile(sb.settings, b, 0o600); err != nil {
		t.Fatal(err)
	}
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n == 0 || !strings.Contains(out, "disableAllHooks") {
		t.Fatalf("disableAllHooks must be reported\n%s", out)
	}
	// "No": settings.json is left byte for byte and the problem remains.
	n, out = runDoctorTest(t, sb.env(nil, "n"), true)
	if after, _ := os.ReadFile(sb.settings); !bytes.Equal(b, after) {
		t.Errorf("declining must not change settings.json\n%s", out)
	}
	if n == 0 {
		t.Error("the problem remains after declining")
	}
	// "Sí": the switch is removed, other keys stay, a backup exists and doctor is clean.
	n, out = runDoctorTest(t, sb.env(nil, "s"), true)
	if !strings.Contains(out, "otros programas") {
		t.Errorf("the question must say it also re-enables other programs' hooks\n%s", out)
	}
	after, _ := os.ReadFile(sb.settings)
	var got map[string]any
	if err := json.Unmarshal(after, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["disableAllHooks"]; ok {
		t.Errorf("disableAllHooks still set:\n%s", after)
	}
	if _, ok := got["hooks"]; !ok {
		t.Error("the hooks section was lost")
	}
	if baks, _ := filepath.Glob(sb.settings + ".bak-huddle-*"); len(baks) == 0 {
		t.Error("no backup of settings.json")
	}
	if n != 0 {
		t.Errorf("problems remain after the fix: %d\n%s", n, out)
	}
}

// Acceptance: WebView2 missing (simulated) is detected; --fix gives the way to install it.
func TestDoctorWebView2Missing(t *testing.T) {
	sb := healthySandbox(t)
	missing := errors.New("WebView2Loader: not found")
	n, out := runDoctorTest(t, sb.env(missing), false)
	if n == 0 || !strings.Contains(out, "WebView2") || !strings.Contains(out, "no está instalado") {
		t.Fatalf("missing WebView2 must be reported\n%s", out)
	}
	_, out = runDoctorTest(t, sb.env(missing), true)
	if !strings.Contains(out, "go.microsoft.com/fwlink/p/?LinkId=2124703") {
		t.Errorf("--fix must say where to get WebView2\n%s", out)
	}
	// Not applicable (Linux, macOS): no line, no problem.
	env := sb.env(nil)
	env.webview2 = nil
	if n, out := runDoctorTest(t, env, false); n != 0 || strings.Contains(out, "] WebView2") {
		t.Errorf("without a WebView2 check there is nothing to report (n=%d)\n%s", n, out)
	}
}

// Acceptance: a corrupt spool file is detected and --fix moves it to spool/bad (never deletes).
func TestDoctorCorruptSpool(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(cfg.SpoolDir(), "00000000000000000001-1-0001.json")
	bad := filepath.Join(cfg.SpoolDir(), "00000000000000000002-1-0002.json")
	os.WriteFile(good, []byte(`{"v":2,"provider":"claude-code","payload":{}}`), 0o600)
	os.WriteFile(bad, []byte(`{"v":2,"payl`), 0o600)

	n, out := runDoctorTest(t, sb.env(nil), false)
	if n == 0 || !strings.Contains(out, "1 dañado") {
		t.Fatalf("a corrupt spool file must be reported\n%s", out)
	}
	n, out = runDoctorTest(t, sb.env(nil), true)
	if n != 0 {
		t.Fatalf("after --fix problems = %d\n%s", n, out)
	}
	if _, err := os.Stat(good); err != nil {
		t.Errorf("a valid spool file must stay: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(cfg.SpoolDir(), "bad", filepath.Base(bad))); err != nil || string(b) != `{"v":2,"payl` {
		t.Errorf("corrupt file must be moved intact to spool/bad: %q %v", b, err)
	}
}

func TestDoctorToken(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	os.WriteFile(cfg.TokenPath(), []byte("short"), 0o600)
	n, out := runDoctorTest(t, sb.env(nil), false)
	if n == 0 || !strings.Contains(out, "Token") || !strings.Contains(out, "inválido") {
		t.Fatalf("an invalid token must be reported\n%s", out)
	}
	if strings.Contains(out, "short") {
		t.Error("doctor must never print the token")
	}
	os.Remove(cfg.TokenPath())
	if n, out := runDoctorTest(t, sb.env(nil), false); n != 0 || !strings.Contains(out, "se crea al abrir") {
		t.Errorf("a token not created yet is a notice, not a problem (n=%d)\n%s", n, out)
	}
}

// The database is checked read-only: quick_check, and doctor never migrates or rewrites it.
func TestDoctorDatabase(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	b, _ := os.ReadFile(cfg.DBPath())
	copy(b, "this is not sqlite")
	os.WriteFile(cfg.DBPath(), b, 0o600)
	n, out := runDoctorTest(t, sb.env(nil), true)
	if n == 0 || !strings.Contains(out, "Base de datos") {
		t.Fatalf("a corrupt database must be reported\n%s", out)
	}
	if after, _ := os.ReadFile(cfg.DBPath()); !bytes.Equal(b, after) {
		t.Error("doctor must not modify the database, not even with --fix")
	}
	if _, err := os.Stat(cfg.DBPath() + "-wal"); err == nil {
		t.Error("doctor must open the database read-only")
	}
}

func TestDoctorPort(t *testing.T) {
	sb := healthySandbox(t)
	// Another program holds the port.
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(sb.port))
	if err != nil {
		t.Fatal(err)
	}
	n, out := runDoctorTest(t, sb.env(nil), false)
	ln.Close()
	if n == 0 || !strings.Contains(out, "otro programa") {
		t.Fatalf("a port held by another program must be reported\n%s", out)
	}

	// Agent Huddle itself answers on the port: fine.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"test"}`))
	}))
	l2, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(sb.port))
	if err != nil {
		t.Fatal(err)
	}
	srv.Listener = l2
	srv.Start()
	defer srv.Close()
	if n, out := runDoctorTest(t, sb.env(nil), false); n != 0 || !strings.Contains(out, "lo usa Agent Huddle") {
		t.Errorf("our own server on the port is not a problem (n=%d)\n%s", n, out)
	}
}

// A spool close to the hook's cap is a problem: events are about to be dropped.
func TestDoctorSpoolSize(t *testing.T) {
	sb := healthySandbox(t)
	cfg := sb.cfg(t)
	cfg.EnsureDirs()
	old := spoolLimit
	spoolLimit = func() int { return 4 }
	defer func() { spoolLimit = old }()
	for i := 0; i < 4; i++ {
		os.WriteFile(filepath.Join(cfg.SpoolDir(), strconv.Itoa(i)+".json"), []byte(`{"v":2}`), 0o600)
	}
	if n, out := runDoctorTest(t, sb.env(nil), false); n == 0 || !strings.Contains(out, "tope") {
		t.Errorf("a full spool must be reported\n%s", out)
	}
}
