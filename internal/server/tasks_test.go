package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/gemini"
	"github.com/Faree2002/agent-huddle/internal/limits"
	"github.com/Faree2002/agent-huddle/internal/tasks"
)

func taskManager(t *testing.T, confirm func(string, string) bool) *tasks.Manager {
	t.Helper()
	m, err := tasks.Open(filepath.Join(t.TempDir(), "tasks"))
	if err != nil {
		t.Fatal(err)
	}
	m.Confirm = confirm
	m.Login = func(context.Context) (string, error) { return "x", nil }
	m.Limits = func(context.Context) (*limits.Reading, error) { return nil, limits.ErrNoLimits }
	m.Command = func(context.Context, ...string) (*exec.Cmd, error) {
		t.Error("Codex ran")
		return nil, tasks.ErrState
	}
	t.Cleanup(m.Close)
	return m
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "a"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	return dir
}

// Claude has the token and can forge the Origin of the app's window. Neither can turn the feature
// on, approve a task or delete work: that takes a yes in the dialog.
func TestTasksNeedTheDialog(t *testing.T) {
	asked := 0
	m := taskManager(t, func(string, string) bool { asked++; return false })
	e := start(t, func(s *Server) { s.Tasks = m })
	repo := gitRepo(t)
	body := `{"title":"T","prompt":"P","mode":"write","dir":"` + filepath.ToSlash(repo) + `"}`
	token := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, e.base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Huddle-Token", e.srv.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b := make([]byte, 4096)
		n, _ := resp.Body.Read(b)
		return resp.StatusCode, string(b[:n])
	}
	if code, _ := token("POST", "/api/tasks/propose", body); code != http.StatusConflict {
		t.Errorf("off by default: %d", code)
	}
	if code, _ := postJSON(t, e, "/api/tasks/enable", e.base, `{"on":true}`); code != http.StatusConflict || asked != 1 || e.srv.Cfg.TaskSharingEnabled() {
		t.Errorf("turned on without a yes: %d, asked %d", code, asked)
	}
	if err := e.srv.Cfg.SaveTaskSharing(true); err != nil {
		t.Fatal(err)
	}
	if code, _ := postJSON(t, e, "/api/tasks/propose", e.base, body); code != http.StatusUnauthorized {
		t.Errorf("proposed without the token: %d", code)
	}
	if code, out := token("POST", "/api/tasks/propose", body); code != http.StatusOK || !strings.Contains(out, "pending") {
		t.Fatalf("%d %s", code, out)
	}
	id := e.srv.Tasks.List()[0].ID
	act := `{"id":"` + id + `","action":"approve"}`
	if code, _ := token("POST", "/api/tasks", act); code != http.StatusForbidden || asked != 1 {
		t.Errorf("the token must not reach the actions: %d, asked %d", code, asked)
	}
	if code, _ := postJSON(t, e, "/api/tasks", e.base, act); code != http.StatusConflict || asked != 2 {
		t.Errorf("approve: %d, asked %d", code, asked)
	}
	if got := e.srv.Tasks.List()[0]; got.State != tasks.Pending {
		t.Errorf("%+v", got)
	}
	if code, out := token("GET", "/api/tasks/"+id+"/result", ""); code != http.StatusOK || strings.Contains(out, "prompt") {
		t.Errorf("result: %d %s", code, out)
	}
	if code, _ := postJSON(t, e, "/api/tasks", e.base, `{"id":"`+id+`","action":"reject"}`); code != http.StatusNoContent {
		t.Errorf("reject: %d", code)
	}
	if code, _ := postJSON(t, e, "/api/tasks/enable", e.base, `{"on":false}`); code != http.StatusNoContent || asked != 2 {
		t.Errorf("turning it off must not ask: %d, asked %d", code, asked)
	}
}

// A plan comes only from the app window, with the feature on, and also waits for the dialog.
func TestPlansNeedTheWindow(t *testing.T) {
	m := taskManager(t, func(string, string) bool { t.Error("asked too soon"); return true })
	m.AdminLogin = func(context.Context) (string, error) { return "claude.ai", nil }
	m.Admin = func(context.Context, ...string) (*exec.Cmd, error) { return nil, tasks.UserError("sin Claude") }
	e := start(t, func(s *Server) { s.Tasks = m })
	body := `{"prompt":"P","dir":"` + filepath.ToSlash(gitRepo(t)) + `"}`
	if code, _ := postJSON(t, e, "/api/plans", e.base, body); code != http.StatusConflict {
		t.Errorf("off by default: %d", code)
	}
	if err := e.srv.Cfg.SaveTaskSharing(true); err != nil {
		t.Fatal(err)
	}
	if code, _ := postJSON(t, e, "/api/plans", "http://evil.example", body); code != http.StatusForbidden || len(m.Plans()) != 0 {
		t.Errorf("another origin: %d", code)
	}
	if code, out := postJSON(t, e, "/api/plans", e.base, body); code != http.StatusNoContent || len(m.Plans()) != 1 {
		t.Fatalf("%d %s", code, out)
	}
	for m.Plans()[0].State == tasks.Planning {
		time.Sleep(20 * time.Millisecond)
	}
	id := m.Plans()[0].ID
	if code, _ := postJSON(t, e, "/api/plans/action", e.base, `{"id":"`+id+`","action":"approve","rev":1}`); code != http.StatusConflict {
		t.Errorf("a failed plan was approved: %d", code)
	}
	if code, _ := postJSON(t, e, "/api/plans/action", e.base, `{"id":"`+id+`","action":"discard"}`); code != http.StatusNoContent || len(m.Plans()) != 0 {
		t.Errorf("discard: %d", code)
	}
}

// A phone sees nothing of the tasks and can do nothing with them, not even with the token.
func TestTasksStayOnThisPC(t *testing.T) {
	s, h := lanServer(t, true)
	s.Tasks = taskManager(t, func(string, string) bool { t.Error("a phone opened a dialog"); return true })
	if err := s.Cfg.SaveTaskSharing(true); err != nil {
		t.Fatal(err)
	}
	task, err := s.Tasks.Propose(t.Context(), "Título secreto", "P", tasks.Read, gitRepo(t), "", "")
	if err != nil {
		t.Fatal(err)
	}
	cs := do(h, "POST", "/api/login", phone, lanHost, "code="+url.QueryEscape(s.LAN.Code), nil).Result().Cookies()
	if w := do(h, "GET", "/api/tasks", phone, lanHost, "", cs[0]); strings.Contains(w.Body.String(), "secreto") {
		t.Error("the phone got the tasks")
	}
	json := func(path, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.RemoteAddr, r.Host = phone, lanHost
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "http://"+lanHost)
		r.Header.Set("X-Huddle-Token", s.Token)
		r.AddCookie(cs[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for path, body := range map[string]string{"/api/tasks": `{"id":"` + task.ID + `","action":"approve"}`, "/api/tasks/enable": `{"on":true}`,
		"/api/tasks/gemini": `{"action":"start"}`, "/api/tasks/kinds": `{"kind":"code","worker":"claude"}`, "/api/plans": `{"prompt":"x"}`, "/api/plans/action": `{"id":"` + task.ID + `","action":"approve"}`} {
		if code := json(path, body); code != http.StatusForbidden {
			t.Errorf("%s: %d", path, code)
		}
	}
	if code := json("/api/tasks/propose", `{}`); code != http.StatusUnauthorized && code != http.StatusForbidden {
		t.Errorf("propose: %d", code)
	}
	if w := do(h, "GET", "/api/tasks/"+task.ID+"/patch", phone, lanHost, "", cs[0]); w.Code != http.StatusForbidden {
		t.Errorf("patch: %d", w.Code)
	}
}

// Gemini downloads a program and opens a sign-in page: only the user, in the dialog, starts it.
func TestGeminiNeedsTheDialog(t *testing.T) {
	asked, yes := 0, false
	m := taskManager(t, func(_, text string) bool { asked++; return yes })
	g := gemini.New(filepath.Join(t.TempDir(), "gemini"), "")
	e := start(t, func(s *Server) {
		s.Tasks, s.Gemini, m.Gemini = m, g, g
		g.Enabled, g.Enable = s.Cfg.GeminiWorkerEnabled, s.Cfg.SaveGeminiWorker
	})
	post := func(action string) int {
		code, _ := postJSON(t, e, "/api/tasks/gemini", e.base, `{"action":"`+action+`"}`)
		return code
	}
	if code := post("start"); code != http.StatusConflict || asked != 0 {
		t.Fatal("started with task sharing off", code)
	}
	if code := post("off"); code != http.StatusNoContent || asked != 0 {
		t.Fatal("cannot be turned off with task sharing off", code)
	}
	if err := e.srv.Cfg.SaveTaskSharing(true); err != nil {
		t.Fatal(err)
	}
	if code := post("start"); code != http.StatusConflict || asked != 1 || e.srv.Cfg.GeminiWorkerEnabled() {
		t.Fatal("started without a yes", code)
	}
	if code, _ := postJSON(t, e, "/api/tasks/gemini", "http://evil.example", `{"action":"start"}`); code != http.StatusForbidden || asked != 1 {
		t.Fatal("another site opened the dialog", code)
	}
	if err := os.MkdirAll(g.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if code := post("remove"); code != http.StatusConflict || asked != 2 {
		t.Fatal("deleted without a yes", code)
	}
	yes = true
	if code := post("remove"); code != http.StatusNoContent {
		t.Fatal(code)
	}
	if _, err := os.Stat(g.Dir); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	if code := post("otra"); code != http.StatusBadRequest {
		t.Fatal(code)
	}
}

// Who does each kind of work is chosen in the app window, and it is kept.
func TestTaskKinds(t *testing.T) {
	m := taskManager(t, func(string, string) bool { t.Error("asked"); return false })
	m.AdminLogin = func(context.Context) (string, error) { return "", tasks.UserError("Claude sin sesión") }
	e := start(t, func(s *Server) { s.Tasks, m.Choose = m, s.Cfg.TaskWorker })
	post := func(origin, body string) (int, string) { return postJSON(t, e, "/api/tasks/kinds", origin, body) }
	if code, out := post(e.base, `{"kind":"text","worker":"claude"}`); code != http.StatusOK || !strings.Contains(out, "Claude sin sesión") {
		t.Fatalf("%d %s", code, out)
	}
	if code, out := post(e.base, `{"kind":"image","worker":"claude"}`); code != http.StatusConflict || !strings.Contains(out, "no puede hacer imágenes") {
		t.Errorf("%d %s", code, out)
	}
	if code, _ := post("http://evil.example", `{"kind":"code","worker":"claude"}`); code != http.StatusForbidden {
		t.Errorf("another origin: %d", code)
	}
	if code, _ := post(e.base, `{"kind":"code","worker":"codex"}`); code != http.StatusOK {
		t.Error(code)
	}
	cfg, err := os.ReadFile(filepath.Join(e.srv.Cfg.DataDir, "config.json"))
	if err != nil || !strings.Contains(string(cfg), `"task_workers"`) || e.srv.Cfg.TaskWorker("text") != "claude" || e.srv.Cfg.TaskWorker("code") != "codex" || e.srv.Cfg.TaskWorker("image") != "" {
		t.Errorf("%v %s", err, cfg)
	}
}
