package gemini

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The test program doubles as huddle.exe and as Google's program.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "gemini-guard":
			Guard(os.Stdin, os.Stdout, ".")
			os.Exit(0)
		case "login", "logout", "usage":
			os.Exit(fakeAgy(os.Args[1:]))
		}
	}
	os.Exit(m.Run())
}

// fakeAgy keeps its session in its home, and "signs in" when the test writes the file "yes" there.
func fakeAgy(args []string) int {
	home, _ := os.UserHomeDir()
	session := filepath.Join(home, "session")
	switch strings.Join(args, " ") {
	case "login --status":
		if _, err := os.Stat(session); err != nil {
			return 1
		}
	case "login":
		fmt.Println("Opening your browser...\nhttps://evil.example/x\n\n  https://accounts.google.com/o/oauth2/auth?a=1")
		for range 100 {
			if _, err := os.Stat(filepath.Join(home, "yes")); err == nil {
				if os.WriteFile(session, nil, 0o600) != nil {
					return 1
				}
				return 0
			}
			time.Sleep(50 * time.Millisecond)
		}
		return 1
	case "logout":
		if _, err := os.Stat(filepath.Join(home, "stuck")); err == nil {
			return 1
		}
		_ = os.Remove(session)
	case "usage":
		fmt.Println("Gemini Models\tWeekly Limit Remaining\t59%\t2027-01-07T19:50:46Z")
	}
	return 0
}

// newTool serves the test program as the download.
func newTool(t *testing.T) *Tool {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(b) }))
	t.Cleanup(srv.Close)
	h := sha256.Sum256(b)
	dir := filepath.Join(t.TempDir(), "datos ñ con espacios") // a user's name can have them
	huddle := filepath.Join(dir, "programa (1) & más", "huddle.exe")
	if err := os.MkdirAll(filepath.Dir(huddle), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(huddle, b, 0o700); err != nil {
		t.Fatal(err)
	}
	on := false
	tool := New(filepath.Join(dir, "gemini"), huddle)
	tool.origin, tool.sum, tool.size = srv.URL, hex.EncodeToString(h[:]), int64(len(b))
	tool.Enabled = func() bool { return on }
	tool.Enable = func(v bool) error { on = v; return nil }
	tool.Open = func(string) error { return nil }
	t.Cleanup(tool.Cancel)
	return tool
}

func install(t *testing.T, tool *Tool) {
	t.Helper()
	if err := tool.install(t.Context(), func(int) {}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tool.exe(), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestInstallChecksWhatItDownloads(t *testing.T) {
	tool := newTool(t)
	good, n := tool.sum, tool.size
	for name, f := range map[string]func(){
		"other content": func() { tool.sum = strings.Repeat("0", 64) },
		"longer":        func() { tool.size-- },
		"shorter":       func() { tool.size++ },
	} {
		tool.sum, tool.size = good, n
		f()
		if err := tool.install(t.Context(), func(int) {}); err == nil {
			t.Fatal(name)
		}
		if ents, _ := os.ReadDir(tool.Dir); len(ents) != 0 {
			t.Fatal(name, "left files")
		}
	}
	tool.sum, tool.size = good, n
	last := 0
	if err := tool.install(t.Context(), func(p int) { last = p }); err != nil || last != 100 {
		t.Fatal(err, last)
	}
	if err := tool.verify(t.Context()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(tool.exe())
	b[len(b)/2]++
	if err := os.WriteFile(tool.exe(), b, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := tool.verify(t.Context()); err == nil {
		t.Fatal("a changed program was accepted")
	}
}

func TestSignInPage(t *testing.T) {
	const ok = "https://accounts.google.com/o/oauth2/auth?a=1"
	if signInPage("  "+ok+" ") != ok {
		t.Fatal("refused")
	}
	for _, s := range []string{"http://accounts.google.com/x", "https://accounts.google.com.evil.example/", "https://a@accounts.google.com/",
		"https://evil.example/https://accounts.google.com/", "visit https://accounts.google.com/x", "", "calc.exe"} {
		if signInPage(s) != "" {
			t.Error(s)
		}
	}
}

func TestParseUsage(t *testing.T) {
	r, err := parseUsage("Model\tx\nOther Models\tWeekly Limit Remaining\t1%\nGemini Models\tWeekly Limit Remaining\t59%\t2027-01-07T19:50:46Z\r\n", time.Now())
	if err != nil || len(r.Windows) != 1 {
		t.Fatal(r, err)
	}
	if w := r.Windows[0]; w.UsedPercent != 41 || w.Minutes != 10080 || w.ResetsAt != 1799351446 {
		t.Fatalf("%+v", w)
	}
	for _, s := range []string{"", "Gemini Models\tWeekly Limit Remaining\tNaN%", "Gemini Models\tWeekly Limit Remaining\t140%"} {
		if _, err := parseUsage(s, time.Now()); err == nil {
			t.Error(s)
		}
	}
}

func TestEnvLeavesKeysOut(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "secreto")
	t.Setenv("ANTIGRAVITY_APP_DATA_DIR", "secreto")
	t.Setenv("MI_CLAVE", "secreto")
	env := strings.Join(newTool(t).env("tmp"), "\n")
	if strings.Contains(env, "secreto") || !strings.Contains(env, "PATH=") || !strings.Contains(env, "AUTO_UPDATE=1") {
		t.Fatal(env)
	}
}

func ask(t *testing.T, dir, in string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	Guard(strings.NewReader(in), &out, dir)
	var a map[string]any
	if err := json.Unmarshal(out.Bytes(), &a); err != nil {
		t.Fatalf("%v: %q", err, out.String())
	}
	return a
}

func TestGuard(t *testing.T) {
	dir := t.TempDir()
	call := func(name, args string) string {
		return `{"toolCall":{"name":"` + name + `","args":` + args + `}}`
	}
	ok := call("run_command", `{"CommandLine":"dir","BypassSandbox":true,"WaitMsBeforeAsync":5000,"toolSummary":"x","IsDaemon":false}`)
	if a := ask(t, dir, ok); a["decision"] != "deny" {
		t.Fatal("allowed without its settings")
	}
	c := conf(dir)
	c.Canary = filepath.Join(dir, "it's outside")
	b, _ := json.Marshal(c)
	if err := os.WriteFile(filepath.Join(dir, "guard.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a := ask(t, dir, ok)
	over, _ := a["overwrite"].(map[string]any)
	line, _ := over["CommandLine"].(string)
	if a["decision"] != "allow" || over["BypassSandbox"] != false || !strings.HasSuffix(line, "\ndir") || !strings.Contains(line, "it''s outside") {
		t.Fatal(a)
	}
	if a := ask(t, dir, call("command_status", `{"id":"1"}`)); a["decision"] != "allow" {
		t.Fatal(a)
	}
	for _, in := range []string{
		"", "{", "null", "[]", `{"toolCall":null}`, `{"toolCall":{"name":"run_command"}}`,
		call("run_command", `{"CommandLine":" "}`), call("run_command", `{"CommandLine":7}`),
		call("run_command", `{"CommandLine":"dir","IsDaemon":true}`), call("run_command", `{"CommandLine":"dir","RunPersistent":true}`),
		call("run_command", `{"CommandLine":"dir","Nuevo":"x"}`), call("Run_Command", `{"CommandLine":"dir"}`),
		call("write_file", `{}`), call("view_file", `{}`), call("search_web", `{}`), call("invoke_subagent", `{}`), call("", `{}`),
	} {
		if a := ask(t, dir, in); a["decision"] != "deny" || a["reason"] == "" {
			t.Errorf("%s: %v", in, a)
		}
	}
	// What cannot be written down is not allowed.
	if err := os.Remove(c.Log); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(c.Log, 0o700); err != nil {
		t.Fatal(err)
	}
	if a := ask(t, dir, ok); a["decision"] != "deny" {
		t.Fatal("allowed without a record")
	}
}

type broken struct{}

func (broken) Read([]byte) (int, error) { panic("x") }

func TestGuardSurvivesAPanic(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(conf(dir))
	if err := os.WriteFile(filepath.Join(dir, "guard.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	Guard(io.Reader(broken{}), &out, dir)
	if !strings.Contains(out.String(), `"deny"`) {
		t.Fatal(out.String())
	}
}

func TestPrepareTriesTheGuard(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the guard is started by cmd.exe")
	}
	tool := newTool(t)
	if err := tool.Prepare(t.Context(), t.TempDir()); err == nil {
		t.Fatal("ready without the program")
	}
	install(t, tool)
	task := filepath.Join(t.TempDir(), "tarea ñ")
	if err := os.Mkdir(task, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := tool.Prepare(t.Context(), task); err != nil {
		t.Fatal(err)
	}
	if n, escaped, err := tool.Checked(task); len(n) != 0 || escaped || err != nil {
		t.Fatal(n, escaped, err)
	}
	if err := os.WriteFile(conf(task).Canary, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, escaped, _ := tool.Checked(task); !escaped {
		t.Fatal("the canary was not seen")
	}
	if err := os.Remove(tool.Huddle); err != nil {
		t.Fatal(err)
	}
	if err := tool.Prepare(t.Context(), task); err == nil {
		t.Fatal("ready without the guard")
	}
}

func wait(t *testing.T, tool *Tool, state string) Status {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if s := tool.Status(); s.State == state {
			return s
		}
	}
	t.Fatalf("not %s: %+v", state, tool.Status())
	return Status{}
}

func TestTurningItOn(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the session is looked for in USERPROFILE")
	}
	tool := newTool(t)
	pages := make(chan string, 3)
	tool.Open = func(u string) error { pages <- u; return nil }
	if s := tool.Status(); s.State != Off || tool.On() {
		t.Fatal(s)
	}
	if err := tool.Start(); err != nil {
		t.Fatal(err)
	}
	if u := <-pages; u != "https://accounts.google.com/o/oauth2/auth?a=1" {
		t.Fatal(u)
	}
	if err := tool.Start(); err == nil || tool.On() {
		t.Fatal("started twice, or on before the sign-in")
	}
	tool.Cancel()
	if s := wait(t, tool, SignedOut); s.Error != "" || !s.Installed {
		t.Fatalf("%+v", s)
	}
	if err := os.WriteFile(filepath.Join(tool.home(), "yes"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tool.Start(); err != nil {
		t.Fatal(err)
	}
	wait(t, tool, Ready)
	if r, err := tool.Limits(t.Context()); err != nil || r.Windows[0].UsedPercent != 41 {
		t.Fatal(r, err)
	}
	if err := os.Remove(filepath.Join(tool.home(), "session")); err != nil { // it expired
		t.Fatal(err)
	}
	if _, err := tool.Login(context.Background()); err == nil || tool.On() {
		t.Fatal("on without a session")
	}
	if err := tool.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tool.Dir); !os.IsNotExist(err) || tool.Status().State != Off {
		t.Fatal("something was left", err)
	}
}

// Only Google's program can close its session: without that, it must not be deleted.
func TestRemoveKeepsEverythingWhileSignedIn(t *testing.T) {
	tool := newTool(t)
	install(t, tool)
	if err := os.MkdirAll(tool.home(), 0o700); err != nil {
		t.Fatal(err)
	}
	session, stuck := filepath.Join(tool.home(), "session"), filepath.Join(tool.home(), "stuck")
	for _, p := range []string{session, stuck} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var leftovers *LeftoverError
	if err := tool.Remove(t.Context()); err == nil || errors.As(err, &leftovers) {
		t.Fatal("removed with the session open", err)
	}
	for _, p := range []string{tool.exe(), session} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
	// Signing out also fails when there is no session: nothing is left to close.
	if err := os.Remove(session); err != nil {
		t.Fatal(err)
	}
	if err := tool.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tool.Dir); !os.IsNotExist(err) {
		t.Fatal("something was left", err)
	}
}
