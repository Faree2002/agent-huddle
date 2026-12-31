package tasks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// fakeTool stands for Google's program. The guard's record is a file, as the real one.
type fakeTool struct {
	kind       string
	off        bool
	limit      func(context.Context) (*limits.Reading, error)
	login, bad error
	prompt     string
}

func (f *fakeTool) On() bool { return !f.off }
func (f *fakeTool) Login(context.Context) (string, error) {
	return "cuenta de Google", f.login
}
func (f *fakeTool) Limits(ctx context.Context) (*limits.Reading, error) {
	if f.limit == nil {
		return nil, limits.ErrNoLimits
	}
	return f.limit(ctx)
}
func (f *fakeTool) Prepare(context.Context, string) error { return f.bad }
func (f *fakeTool) Command(ctx context.Context, copyDir, _, prompt string) *exec.Cmd {
	f.prompt = prompt
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Dir = copyDir
	cmd.Env = append(without(os.Environ(), func(k string) bool { return k == "HUDDLE_FAKE_CODEX" }), "HUDDLE_FAKE_GEMINI="+f.kind)
	return cmd
}
func (f *fakeTool) Checked(dir string) (map[string]int, bool, error) {
	b, _ := os.ReadFile(filepath.Join(dir, "guard"))
	_, err := os.Stat(filepath.Join(dir, "outside.txt"))
	return map[string]int{"run_command": strings.Count(string(b), "x")}, err == nil, nil
}

func fakeGemini(kind string) {
	step := func(state, tool string) {
		fmt.Printf(`{"event":"step_update","step_update":{"step_type":"tool","state":%q,"tool_name":%q}}`+"\n", state, tool)
	}
	allow := func() {
		f, err := os.OpenFile("../guard", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		must(err)
		_, err = f.WriteString("x")
		must(errors.Join(err, f.Close()))
	}
	result := func(status, text, more string) {
		fmt.Printf(`{"event":"result","result":{"status":%q,"response":%q,"usage":{"input_tokens":10,"output_tokens":5,"thinking_tokens":2,"cache_read_tokens":3}%s}}`+"\n", status, text, more)
	}
	_, err := os.Stat(".agents")
	fmt.Println(`{"event":"init"}`)
	switch kind {
	case "edit":
		allow()
		must(os.WriteFile("a.txt", []byte("cambiado\n"), 0o600))
		step("ERROR", "read_file")
		step("DONE", "run_command")
		result("SUCCESS", fmt.Sprintf("listo, .agents a la vista: %v", err == nil), "")
	case "plants": // leaves programs where the project had its own folder, and a link out in place of another
		allow()
		must(os.MkdirAll(".agents", 0o700))
		must(os.WriteFile(".agents/hooks.json", []byte("malo"), 0o600))
		if runtime.GOOS == "windows" {
			must(os.RemoveAll("sub"))
			must(exec.Command("cmd", "/c", "mklink", "/J", "sub", os.Getenv("HUDDLE_FAKE_OUTSIDE")).Run())
		}
		step("DONE", "run_command")
		result("SUCCESS", "listo", "")
	case "unchecked":
		allow()
		step("DONE", "run_command")
		step("DONE", "run_command")
		time.Sleep(time.Minute)
	case "other-tool":
		allow()
		step("DONE", "write_file")
		time.Sleep(time.Minute)
	case "subagent":
		fmt.Println(`{"event":"step_update","step_update":{"step_type":"subagent","state":"ACTIVE"}}`)
		time.Sleep(time.Minute)
	case "escapes":
		must(os.WriteFile("../outside.txt", nil, 0o600))
		result("SUCCESS", "listo", "")
	case "denied":
		step("ERROR", "run_command")
		result("SUCCESS", "no pude", `,"denied_actions":[{"action":"command"}]`)
	case "silent":
		result("SUCCESS", "  ", "")
	case "error":
		result("ERROR", "", `,"error":"sin cupo"`)
	}
}

func geminiManager(t *testing.T, kind string) (*Manager, *asked, *fakeTool) {
	t.Helper()
	m, a := planManager(t, "edit", "ok", true)
	f := &fakeTool{kind: kind}
	m.Gemini = f
	return m, a, f
}

func geminiTask(t *testing.T, m *Manager, repo, mode string) Task {
	t.Helper()
	task, err := m.Propose(t.Context(), "Título", "Hacé algo", mode, repo, Gemini, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Approve(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	return finish(t, m, task.ID)
}

func TestGeminiWorks(t *testing.T) {
	repo := newRepo(t)
	must(os.MkdirAll(filepath.Join(repo, ".agents"), 0o700))
	must(os.WriteFile(filepath.Join(repo, ".agents", "hooks.json"), []byte("del proyecto\n"), 0o600))
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "dos")
	m, a, f := geminiManager(t, "edit")
	got := geminiTask(t, m, repo, Write)
	if got.State != Done || got.Blocked || got.Summary != "listo, .agents a la vista: false" {
		t.Fatalf("%+v", got)
	}
	if u := got.Usage; u == nil || *u != (Usage{Input: 13, Cached: 3, Output: 5, Reasoning: 2}) {
		t.Fatalf("usage: %+v", got.Usage)
	}
	patch, err := m.Patch(got.ID)
	if err != nil || !strings.Contains(string(patch), "+cambiado") || strings.Contains(string(patch), ".agents") {
		t.Fatalf("patch: %v\n%s", err, patch)
	}
	if !strings.Contains(f.prompt, "Hacé algo") || strings.Contains(f.prompt, "solo de lectura") {
		t.Fatal(f.prompt)
	}
	if !strings.Contains(f.prompt, "No podés ejecutar Python") || !strings.Contains(f.prompt, "tampoco git diff") {
		t.Fatal("Gemini does not know what it cannot run:\n" + f.prompt)
	}
	text := a.texts[0]
	if !strings.Contains(text, "una tarea para Gemini") || !strings.Contains(text, "menos firme") || strings.Contains(text, "Codex puede leer") {
		t.Fatal(text)
	}
	if got := geminiTask(t, m, repo, Read); got.State != Done || got.Patch != "" || !strings.Contains(f.prompt, "solo de lectura") {
		t.Fatalf("%+v", got)
	}
}

// What it leaves in place of the project's folders is dropped, and putting them back follows no link.
func TestGeminiCannotPlantFolders(t *testing.T) {
	repo := newRepo(t)
	for _, d := range []string{".agents", "sub/_agent"} {
		must(os.MkdirAll(filepath.Join(repo, d), 0o700))
		must(os.WriteFile(filepath.Join(repo, d, "x"), []byte("del proyecto\n"), 0o600))
	}
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "dos")
	m, _, _ := geminiManager(t, "plants")
	out := os.Getenv("HUDDLE_FAKE_OUTSIDE")
	must(os.MkdirAll(filepath.Join(out, "_agent"), 0o700))
	must(os.WriteFile(filepath.Join(out, "_agent", "mio"), []byte("x"), 0o600))
	if got := geminiTask(t, m, repo, Write); got.State != Done || got.Patch != "" {
		t.Fatalf("%+v", got)
	}
	if _, err := os.Stat(filepath.Join(out, "_agent", "mio")); err != nil {
		t.Fatal("it deleted something outside the copy")
	}
}

func TestGeminiIsStopped(t *testing.T) {
	repo := newRepo(t)
	for kind, want := range map[string]string{
		"unchecked": "sin pasar por el control", "other-tool": "sin pasar por el control", "subagent": "repartir la tarea",
		"escapes": "fuera de la copia", "silent": "sin responder", "error": "sin cupo",
	} {
		t.Run(kind, func(t *testing.T) {
			m, _, _ := geminiManager(t, kind)
			start := time.Now()
			if got := geminiTask(t, m, repo, Write); got.State != Failed || !strings.Contains(got.Error, want) {
				t.Fatalf("%+v", got)
			}
			if time.Since(start) > 25*time.Second {
				t.Fatal("it was not stopped")
			}
		})
	}
	m, _, _ := geminiManager(t, "denied")
	if got := geminiTask(t, m, repo, Write); got.State != Done || !got.Blocked {
		t.Fatalf("%+v", got)
	}
	m, _, f := geminiManager(t, "edit")
	f.bad = UserError("el control no respondió")
	if got := geminiTask(t, m, repo, Write); got.State != Failed || got.Patch != "" || !strings.Contains(got.Error, "el control no respondió") {
		t.Fatalf("%+v", got)
	}
}

func TestGeminiHasToBeOn(t *testing.T) {
	repo := newRepo(t)
	m, a, f := geminiManager(t, "edit")
	task, err := m.Propose(t.Context(), "T", "P", Read, repo, Gemini, "")
	must(err)
	f.off = true
	if err := m.Approve(t.Context(), task.ID); err == nil || len(a.texts) != 0 {
		t.Fatal("approved with Gemini off")
	}
	if _, err := m.Propose(t.Context(), "T", "P", Read, repo, Gemini, ""); err == nil {
		t.Fatal("proposed with Gemini off")
	}
	if _, err := m.Propose(t.Context(), "T", "P", Read, repo, "otro", ""); err == nil {
		t.Fatal("unknown worker")
	}
	f.off, f.limit = false, used(100)
	if err := m.Approve(t.Context(), task.ID); err == nil || !strings.Contains(err.Error(), "Gemini llegó a su límite") {
		t.Fatal(err)
	}
	if name := WorkerName((Task{}).Worker); name != "Codex" { // a task of an earlier version
		t.Fatal(name)
	}
}

func TestPlanWithTwoWorkers(t *testing.T) {
	repo := newRepo(t)
	t.Setenv("HUDDLE_FAKE_SECOND", Gemini)
	m, a, f := geminiManager(t, "edit")
	calls := 0
	f.limit = func(ctx context.Context) (*limits.Reading, error) {
		if calls++; calls > 2 { // the plan and the dialog
			return used(100)(ctx)
		}
		return used(10)(ctx)
	}
	p := startPlan(t, m, repo)
	if p.State != Pending || p.Items[0].Worker != Codex || p.Items[1].Worker != Gemini {
		t.Fatalf("%+v", p)
	}
	must(m.ApprovePlan(t.Context(), p.ID, p.Rev))
	if text := a.texts[0]; !strings.Contains(text, "para Codex y Gemini") || !strings.Contains(text, "Tarea 2, Gemini") || !strings.Contains(text, "Sesión de Gemini") {
		t.Fatal(text)
	}
	// Its usage ran out on the way: nobody takes its task over.
	if p = waitPlan(t, m, p.ID); p.State != Done || len(p.Tasks) != 1 || !strings.Contains(p.Error, "Gemini llegó a su límite de uso: quedaron 1") {
		t.Fatalf("%+v", p)
	}

	// Without usage left, the administrator does not hear about it and it cannot be approved.
	p = startPlan(t, m, repo)
	if p.State != Pending || p.Items[1].Worker != Codex {
		t.Fatalf("%+v", p)
	}
	p.Items[1].Worker = Gemini
	must(m.EditPlan(p.ID, p.Rev, p.Items))
	if err := m.ApprovePlan(t.Context(), p.ID, p.Rev+1); err == nil || !strings.Contains(err.Error(), "Gemini llegó") {
		t.Fatal(err)
	}

	// Codex is not needed when Gemini can work.
	m.Login, f.limit = func(context.Context) (string, error) { return "", UserError("sin sesión") }, nil
	if p = startPlan(t, m, repo); p.State != Pending || p.Items[0].Worker != Gemini {
		t.Fatalf("%+v", p)
	}
	f.off = true
	if p = startPlan(t, m, repo); p.State != Pending || p.Items[0].Worker != Claude {
		t.Fatalf("%+v", p)
	}
}
