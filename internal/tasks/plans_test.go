package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// fakeClaude answers as `claude -p` does: a plan when it is given a schema, a text otherwise.
func fakeClaude(kind string) {
	in, _ := io.ReadAll(os.Stdin)
	fmt.Println(`{"type":"system","subtype":"init"}`)
	result := map[string]any{"type": "result", "subtype": "success", "usage": map[string]int{"input_tokens": 1, "cache_read_input_tokens": 2, "output_tokens": 3}}
	switch {
	case kind == "hang":
		time.Sleep(time.Minute)
	case kind == "limit":
		fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}`)
		result["is_error"], result["result"] = true, "x"
	case kind == "bad":
		result["result"] = "sin plan"
	case slices.Contains(os.Args, "--json-schema"):
		_, err := os.Stat("secreto.env")
		n := 2
		if strings.Contains(string(in), "Como máximo 2 tareas") {
			n = 1
		}
		tasks := []Item{{"Uno", fmt.Sprintf("secreto a la vista: %v", err == nil), Write, "", os.Getenv("HUDDLE_FAKE_KIND")}, {"Dos", "b", Write, os.Getenv("HUDDLE_FAKE_SECOND"), ""}}
		result["structured_output"] = map[string]any{"summary": "Dos partes", "tasks": tasks[:n]}
	case slices.Contains(os.Args, "Read,Grep,Glob,Edit,Write"):
		must(os.WriteFile("a.txt", []byte("de Claude\n"), 0o600))
		result["result"], result["permission_denials"] = "listo: "+string(in), []string{"x"}
	case slices.Contains(os.Args, "Read,Grep,Glob"):
		result["result"] = "leído"
	default:
		result["result"] = fmt.Sprintf("Informe. Uno: %v. Quedaron: %v", strings.Contains(string(in), `"titulo": "Uno"`), strings.Contains(string(in), "sin hacer."))
	}
	b, _ := json.Marshal(result)
	fmt.Println(string(b))
}

func planManager(t *testing.T, codex, claude string, answer bool) (*Manager, *asked) {
	t.Helper()
	m, a := newManager(t, codex, answer)
	t.Setenv("HUDDLE_FAKE_CLAUDE", claude)
	m.AdminLogin = func(context.Context) (string, error) { return accountPlan, nil }
	m.Admin = func(ctx context.Context, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		// The real environment drops HUDDLE_FAKE_CODEX, which would win.
		cmd.Env = without(os.Environ(), func(k string) bool { return k == "HUDDLE_FAKE_CODEX" })
		return cmd, nil
	}
	return m, a
}

func waitPlan(t *testing.T, m *Manager, id string) Plan {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		m.mu.Lock()
		busy := m.plan != ""
		m.mu.Unlock()
		if p, err := m.GetPlan(id); !busy && err == nil && (p.Closed() || p.State == Pending) {
			return p
		}
	}
	t.Fatal("the plan did not move on")
	return Plan{}
}

func startPlan(t *testing.T, m *Manager, repo string) Plan {
	t.Helper()
	p, err := m.StartPlan(t.Context(), "Hacé dos cosas", repo)
	if err != nil {
		t.Fatal(err)
	}
	return waitPlan(t, m, p.ID)
}

func used(pct float64) func(context.Context) (*limits.Reading, error) {
	return func(context.Context) (*limits.Reading, error) {
		return &limits.Reading{Windows: []limits.Window{{Minutes: 300, UsedPercent: pct}}}, nil
	}
}

func TestPlanRunsWithOneYes(t *testing.T) {
	repo := newRepo(t)
	must(os.WriteFile(filepath.Join(repo, "secreto.env"), []byte("x"), 0o600))
	m, a := planManager(t, "edit", "ok", true)
	p := startPlan(t, m, repo)
	if p.State != Pending || len(p.Items) != 2 || p.Rev != 1 || !p.Dirty || len(a.texts) != 0 || len(m.List()) != 0 {
		t.Fatalf("a plan must only wait: %+v", p)
	}
	if p.Items[0].Prompt != "secreto a la vista: false" {
		t.Fatal("Claude saw a file that is not in Git")
	}
	items := []Item{{"Uno", "editado", Write, Codex, Code}, p.Items[1]}
	if err := m.EditPlan(p.ID, 1, items); err != nil {
		t.Fatal(err)
	}
	if err := m.ApprovePlan(t.Context(), p.ID, 1); !errors.Is(err, errRev) || len(a.texts) != 0 {
		t.Fatalf("approved something else than what the user saw: %v", err)
	}
	if err := m.ApprovePlan(t.Context(), p.ID, 2); err != nil {
		t.Fatal(err)
	}
	p = waitPlan(t, m, p.ID)
	if p.State != Done || len(a.texts) != 1 || p.Error != "" || p.Report != "Informe. Uno: true. Quedaron: false" || p.Usage.Input != 6 {
		t.Fatalf("%+v %v", p, a.texts)
	}
	if !strings.Contains(a.texts[0], "│ editado") || !strings.Contains(a.texts[0], "Plan de 2 tareas") {
		t.Fatal(a.texts[0])
	}
	if !slices.Equal(p.Overlap, []string{"a.txt", "nuevo.txt"}) {
		t.Fatalf("overlap: %v", p.Overlap)
	}
	for i, id := range p.Tasks {
		if got, _ := m.Get(id); got.State != Done || got.Plan != p.ID || got.Title != items[i].Title || got.Patch == "" {
			t.Fatalf("%+v", got)
		}
	}
	if s := runGit(t, repo, "worktree", "list"); len(p.Tasks) != 2 || strings.Count(s, "\n") != 1 {
		t.Fatalf("%v %s", p.Tasks, s)
	}
	if err := m.ApprovePlan(t.Context(), p.ID, 2); !errors.Is(err, ErrState) {
		t.Fatalf("it must not run twice: %v", err)
	}
	// It is read back, and discarding it keeps the work.
	m2, err := Open(m.dir)
	must(err)
	if got, _ := m2.GetPlan(p.ID); got.Report != p.Report || len(m2.List()) != 2 {
		t.Fatalf("%+v", got)
	}
	if err := m.DiscardPlan(p.ID); err != nil || len(m.Plans()) != 0 || len(m.List()) != 2 {
		t.Fatal(err)
	}
}

func TestPlanNeedsTheYes(t *testing.T) {
	m, a := planManager(t, "edit", "ok", false)
	p := startPlan(t, m, newRepo(t))
	if err := m.ApprovePlan(t.Context(), p.ID, p.Rev); !errors.Is(err, ErrDeclined) || len(a.texts) != 1 || len(m.List()) != 0 {
		t.Fatalf("%v", err)
	}
	if err := m.RejectPlan(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.EditPlan(p.ID, p.Rev, p.Items); !errors.Is(err, ErrState) {
		t.Fatal(err)
	}
}

func TestPlanLimits(t *testing.T) {
	repo := newRepo(t)
	m, _ := planManager(t, "edit", "ok", true)
	m.Limits = used(100)
	if p := startPlan(t, m, repo); p.State != Pending || p.Items[0].Worker != Claude || len(p.Notices) != 0 {
		t.Fatalf("Codex has none left, but Claude can work: %+v", p)
	}
	m.Limits = used(85)
	m.ClaudeLimits = func() (*limits.Reading, error) { return used(85)(t.Context()) }
	if p := startPlan(t, m, repo); len(p.Items) != 1 {
		t.Fatalf("with little left Claude must be asked for fewer tasks: %+v", p)
	}
	m.Limits = used(10)
	m.ClaudeLimits = func() (*limits.Reading, error) { return used(100)(t.Context()) }
	if _, err := m.StartPlan(t.Context(), "x", repo); !errors.Is(err, errClaudeLimit) {
		t.Fatalf("Claude has none left: %v", err)
	}
	m.ClaudeLimits = nil
	// Codex runs out after the first task: the second never starts and the report says so.
	p := startPlan(t, m, repo)
	n := 0
	m.Limits = func(ctx context.Context) (*limits.Reading, error) {
		if n++; n > 1 {
			return used(100)(ctx)
		}
		return used(10)(ctx)
	}
	must(m.ApprovePlan(t.Context(), p.ID, p.Rev))
	p = waitPlan(t, m, p.ID)
	if p.State != Done || len(p.Tasks) != 1 || !strings.Contains(p.Error, "1 tareas sin empezar") || !strings.HasSuffix(p.Report, "true") {
		t.Fatalf("%+v", p)
	}
}

// Claude's usage is the last one saved: one from before its reset says nothing about today.
func TestRenewedLimitIsIgnored(t *testing.T) {
	now := time.Now()
	old := &limits.Reading{Reached: true, Windows: []limits.Window{{Minutes: 300, UsedPercent: 100, ResetsAt: now.Unix() - 1}}}
	if exhausted(old, now) || low(old, now) || describe(old) != "sin datos" {
		t.Errorf("%v %v %s", exhausted(old, now), low(old, now), describe(old))
	}
}

func TestPlanFailures(t *testing.T) {
	repo := newRepo(t)
	for kind, want := range map[string]string{"limit": string(errClaudeLimit), "bad": "no devolvió un plan"} {
		m, _ := planManager(t, "edit", kind, true)
		if p := startPlan(t, m, repo); p.State != Failed || !strings.Contains(p.Error, want) {
			t.Errorf("%s: %+v", kind, p)
		}
	}
	m, _ := planManager(t, "edit", "ok", true)
	m.AdminLogin = func(context.Context) (string, error) { return "", UserError("sin sesión") }
	if _, err := m.StartPlan(t.Context(), "x", repo); err == nil || m.plan != "" {
		t.Error("it must not start without a session, nor keep the turn")
	}
}

func TestPlanStops(t *testing.T) {
	repo := newRepo(t)
	m, _ := planManager(t, "hang", "hang", true)
	p, err := m.StartPlan(t.Context(), "x", repo)
	must(err)
	if _, err := m.StartPlan(t.Context(), "y", repo); !errors.Is(err, ErrBusy) {
		t.Fatalf("two at once: %v", err)
	}
	must(m.CancelPlan(p.ID))
	if p = waitPlan(t, m, p.ID); p.State != Cancelled {
		t.Fatalf("%+v", p)
	}
	t.Setenv("HUDDLE_FAKE_CLAUDE", "ok")
	p = startPlan(t, m, repo)
	alone := propose(t, m, repo, Read)
	must(m.ApprovePlan(t.Context(), p.ID, p.Rev))
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if p, _ = m.GetPlan(p.ID); len(p.Tasks) == 1 {
			break
		}
	}
	if err := m.Approve(t.Context(), alone.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("another task got in the middle of a plan: %v", err)
	}
	must(m.CancelPlan(p.ID))
	p = waitPlan(t, m, p.ID)
	if got, _ := m.Get(p.Tasks[0]); p.State != Cancelled || len(p.Tasks) != 1 || got.State != Cancelled || p.Report != "" {
		t.Fatalf("%+v %+v", p, got)
	}
	// Closing the app leaves it as interrupted.
	t.Setenv("HUDDLE_FAKE_CLAUDE", "hang")
	p, err = m.StartPlan(t.Context(), "z", repo)
	must(err)
	m.Close()
	if p, _ = m.GetPlan(p.ID); p.State != Interrupted {
		t.Fatalf("%+v", p)
	}
}

func TestClaudeEnvAndArgs(t *testing.T) {
	env := claudeEnv([]string{"ANTHROPIC_API_KEY=a", "ANTHROPIC_BASE_URL=b", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=s", "CLAUDE_CONFIG_DIR=c", "HOME=h"})
	if got := strings.Join(env, " "); got != "ANTHROPIC_API_KEY=a ANTHROPIC_BASE_URL=b CLAUDE_CODE_USE_BEDROCK=1 CLAUDE_CONFIG_DIR=c HOME=h "+EnvMarker+"=1 NoDefaultCurrentDirectoryInExePath=1" {
		t.Error(got)
	}
	for _, schema := range []string{"", "{}"} {
		args := claudeArgs(schema)
		i := slices.Index(args, "--tools")
		if want := map[string]string{"": "", "{}": "Read,Grep,Glob"}[schema]; !slices.Contains(args, "--restricted") || !slices.Contains(args, "--safe-mode") || args[i+1] != want {
			t.Errorf("%q", args)
		}
	}
}

// Claude runs without the user's settings, but keeps how they sign in; a key never goes in the arguments.
func TestClaudeAccessFromSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ANTHROPIC_API_KEY", "old")
	must(os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"apiKeyHelper":"print-key","hooks":{"Stop":[]},"permissions":{"allow":["Bash"]},
		"env":{"ANTHROPIC_API_KEY":"new","AWS_REGION":"r","CLAUDE_CONFIG_DIR":"x","CLAUDE_CODE_SHELL":"y","OTHER":"z"}}`), 0o600))
	cmd := exec.Command("claude", "-p")
	claudeAccess(cmd, dir)
	if got, want := strings.Join(cmd.Args, " "), `claude --settings {"apiKeyHelper":"print-key"} -p`; got != want {
		t.Errorf("%s", got)
	}
	for _, kv := range []string{"ANTHROPIC_API_KEY=new", "AWS_REGION=r"} {
		if !slices.Contains(cmd.Env, kv) {
			t.Errorf("missing %s", kv)
		}
	}
	for _, kv := range []string{"ANTHROPIC_API_KEY=old", "CLAUDE_CONFIG_DIR=x", "CLAUDE_CODE_SHELL=y", "OTHER=z"} {
		if slices.Contains(cmd.Env, kv) {
			t.Errorf("unexpected %s", kv)
		}
	}
	cmd = exec.Command("claude", "-p")
	if claudeAccess(cmd, t.TempDir()); len(cmd.Args) != 2 || !slices.Contains(cmd.Env, "ANTHROPIC_API_KEY=old") {
		t.Errorf("without settings: %q", cmd.Args)
	}
}

// What is not the user's Claude plan may be billed apart: the app asks before spending, and the
// limits of the plan do not count.
func TestPlanWithAnotherAccount(t *testing.T) {
	repo := newRepo(t)
	for _, yes := range []bool{false, true} {
		m, a := planManager(t, "edit", "ok", yes)
		m.AdminLogin = func(context.Context) (string, error) { return "api_key", nil }
		m.ClaudeLimits = func() (*limits.Reading, error) { return used(100)(t.Context()) }
		p, err := m.StartPlan(t.Context(), "x", repo)
		if len(a.texts) != 1 || !strings.Contains(a.texts[0], "clave de API") {
			t.Fatalf("it must ask: %q", a.texts)
		}
		if !yes {
			if !errors.Is(err, ErrDeclined) || len(m.Plans()) != 0 || m.plan != "" {
				t.Fatalf("%v", err)
			}
			continue
		}
		must(err)
		if p = waitPlan(t, m, p.ID); p.State != Pending || p.Account != "api_key" {
			t.Fatalf("%+v", p)
		}
	}
}

func TestDiscardOnlyKnownPlans(t *testing.T) {
	m, _ := planManager(t, "edit", "ok", true)
	outside := filepath.Join(filepath.Dir(m.dir), "ajeno")
	must(os.MkdirAll(outside, 0o700))
	for _, id := range []string{"", ".", "../ajeno", `..\ajeno`} {
		if err := m.DiscardPlan(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error(err)
	}
}

// Claude must know what each worker can run, also when there is only one to choose from.
func TestPlanSaysWhatEachWorkerCanRun(t *testing.T) {
	codex, gemini := worker{id: Codex}, worker{id: Gemini}
	const (
		noPrograms = "Gemini: solo puede leer, buscar y cambiar archivos"
		noGit      = "ni Git (tampoco git diff)"
		programs   = "Codex: puede ejecutar los programas"
		choose     = "dásela a quien pueda ejecutarlo"
	)
	for _, c := range []struct {
		name       string
		crew       []worker
		want, lack []string
	}{
		{"codex", []worker{codex}, []string{programs}, []string{"Gemini", noGit, choose}},
		{"gemini", []worker{gemini}, []string{noPrograms, "No puede ejecutar Python", noGit}, []string{"Codex", choose}},
		{"both", []worker{codex, gemini}, []string{programs, noPrograms, "No puede ejecutar Python", noGit, choose}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := planPrompt("Hacé algo", 3, c.crew, "")
			for _, s := range c.want {
				if !strings.Contains(got, s) {
					t.Errorf("missing %q in:\n%s", s, got)
				}
			}
			for _, s := range c.lack {
				if strings.Contains(got, s) {
					t.Errorf("unexpected %q in:\n%s", s, got)
				}
			}
			if strings.Contains(got, "%!") || !strings.HasSuffix(got, "Pedido de la persona:\nHacé algo") {
				t.Errorf("badly formed:\n%s", got)
			}
		})
	}
}
