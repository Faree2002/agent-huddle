package tasks

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func choose(m *Manager, by map[string]string) {
	m.Choose = func(kind string) string { return by[kind] }
}

func TestChoices(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	if m.Choice(Code) != Auto || m.Choice(Text) != Auto || m.Choice(Image) != Codex {
		t.Error("defaults")
	}
	choose(m, map[string]string{Code: "otra", Text: Claude, Image: Gemini})
	if m.Choice(Code) != Auto || m.Choice(Text) != Claude || m.Choice(Image) != Codex {
		t.Error("a choice that is not valid must count as not chosen")
	}
	for _, c := range []struct {
		kind, worker string
		ok           bool
	}{{Code, Claude, true}, {Text, Gemini, true}, {Image, Codex, true}, {Image, Auto, true}, {Image, Claude, false}, {Image, Gemini, false}, {"video", Codex, false}, {Code, "copilot", false}} {
		if err := CheckChoice(c.kind, c.worker); (err == nil) != c.ok {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// What the user chose wins over the administrator and is never replaced: it only warns.
func TestPlanFollowsTheChoice(t *testing.T) {
	repo := newRepo(t)
	t.Setenv("HUDDLE_FAKE_KIND", Text)
	t.Setenv("HUDDLE_FAKE_SECOND", Claude)
	m, a := planManager(t, "edit", "ok", true)
	choose(m, map[string]string{Code: Codex, Text: Gemini})
	p := startPlan(t, m, repo)
	if p.State != Pending || p.Items[0].Worker != Gemini || p.Items[0].Kind != Text || p.Items[1].Worker != Codex || p.Items[1].Kind != Code {
		t.Fatalf("%+v", p)
	}
	if len(p.Notices) != 1 || p.Notices[0].Worker != Gemini || !strings.Contains(p.Notices[0].Text, "no está activado") {
		t.Fatalf("%+v", p.Notices)
	}
	if err := m.ApprovePlan(t.Context(), p.ID, p.Rev); err == nil || !strings.Contains(err.Error(), "no está activado") || len(a.texts) != 0 {
		t.Fatalf("%v", err)
	}
	p.Items[0].Kind, p.Items[0].Worker = Image, Claude
	if err := m.EditPlan(p.ID, p.Rev, p.Items); err == nil || !strings.Contains(err.Error(), "Claude no puede hacer imágenes") {
		t.Fatalf("%v", err)
	}
	p.Items[0].Kind = Text
	must(m.EditPlan(p.ID, p.Rev, p.Items))
	if p, _ = m.GetPlan(p.ID); len(p.Notices) != 0 {
		t.Fatalf("the notice is about someone who no longer takes part: %+v", p.Notices)
	}
	must(m.ApprovePlan(t.Context(), p.ID, p.Rev))
	p = waitPlan(t, m, p.ID)
	first, _ := m.Get(p.Tasks[0])
	if p.State != Done || first.Worker != Claude || first.Kind != Text || !strings.Contains(first.Stat, "a.txt") {
		t.Fatalf("%+v %+v", p, first)
	}
	if text := a.texts[0]; !strings.Contains(text, "para Codex y Claude") || !strings.Contains(text, "Tarea 1, Claude: textos, cambiar archivos") || !strings.Contains(text, "Sesión de Claude: tu cuenta de Claude") {
		t.Fatal(text)
	}
}

// The administrator chooses only where the user left it open, and never someone who cannot do it.
func TestAssign(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	out := errors.New("sin sesión")
	choose(m, map[string]string{Image: Auto})
	items := []Item{{Kind: Code, Worker: Claude}, {Kind: Image, Worker: Claude, Mode: Read}, {Kind: "raro", Worker: Codex}}
	notices := m.assign(items, []worker{{id: Codex, missing: out}, {id: Claude}})
	if items[0].Worker != Claude || items[1].Worker != Codex || items[1].Mode != Write || items[2].Worker != Claude || items[2].Kind != Code {
		t.Errorf("%+v", items)
	}
	if len(notices) != 1 || notices[0] != (Notice{Codex, "sin sesión"}) {
		t.Errorf("%+v", notices)
	}
}

func TestPlanKnowsTheChoices(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	choose(m, map[string]string{Text: Claude})
	got := planPrompt("x", 3, []worker{{id: Codex, missing: errors.New("no")}, {id: Claude}}, m.choicesText())
	for _, s := range []string{`"text" lo hace siempre claude; "image" lo hace siempre codex`, "Codex, ahora no puede empezar", "Claude: solo puede leer, buscar y cambiar"} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %q in:\n%s", s, got)
		}
	}
}

func TestCheckChoices(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	m.AdminLogin = func(context.Context) (string, error) { return "", UserError("Claude sin sesión") }
	choose(m, map[string]string{Code: Claude, Text: Auto})
	if got := m.CheckChoices(t.Context()); len(got) != 1 || got[Code] != "Claude sin sesión" {
		t.Errorf("%v", got)
	}
	m.Limits = used(100)
	if got := m.CheckChoices(t.Context()); got[Image] != string(errLimit(Codex).(UserError)) {
		t.Errorf("%v", got)
	}
}

func TestClaudeWorks(t *testing.T) {
	repo := newRepo(t)
	m, a := planManager(t, "edit", "ok", true)
	choose(m, map[string]string{Text: Claude, Code: Codex})
	for mode, summary := range map[string]string{Write: "listo: ", Read: "leído"} {
		task, err := m.Propose(t.Context(), "T", "Traducí", mode, repo, "", Text)
		if err != nil || task.Worker != Claude {
			t.Fatalf("%v %+v", err, task)
		}
		must(m.Approve(t.Context(), task.ID))
		got := finish(t, m, task.ID)
		if got.State != Done || !strings.HasPrefix(got.Summary, summary) || got.Usage == nil || got.Usage.Input != 3 {
			t.Fatalf("%+v", got)
		}
		if (mode == Write) != (got.Patch != "" && got.Blocked) {
			t.Fatalf("%+v", got)
		}
	}
	if b, _ := os.ReadFile(repo + "/a.txt"); string(b) != "hola\n" {
		t.Fatal("the project changed")
	}
	if !strings.Contains(a.texts[0], "no ejecuta comandos") || strings.Contains(a.texts[0], "ATENCIÓN") {
		t.Fatal(a.texts[0])
	}
	// Claude named someone else than the user did: the dialog says so.
	task, err := m.Propose(t.Context(), "T", "P", Read, repo, Claude, Code)
	must(err)
	must(m.Approve(t.Context(), task.ID))
	finish(t, m, task.ID)
	if text := a.texts[len(a.texts)-1]; !strings.Contains(text, "en Ajustes elegiste a Codex") {
		t.Fatal(text)
	}
	for _, c := range [][2]string{{Claude, Image}, {"", "video"}} {
		if _, err := m.Propose(t.Context(), "T", "P", Write, repo, c[0], c[1]); err == nil {
			t.Errorf("proposed %v", c)
		}
	}
	if _, err := m.Propose(t.Context(), "T", "P", Read, repo, "", Image); err == nil {
		t.Error("an image that could not be kept")
	}
}

func TestClaudeWorkArgs(t *testing.T) {
	for mode, want := range map[string][2]string{Read: {"Read,Grep,Glob", "dontAsk"}, Write: {"Read,Grep,Glob,Edit,Write", "acceptEdits"}} {
		args := claudeWorkArgs(mode)
		if args[slices.Index(args, "--tools")+1] != want[0] || args[slices.Index(args, "--permission-mode")+1] != want[1] ||
			!slices.Contains(args, "--restricted") || !slices.Contains(args, "--safe-mode") || !slices.Contains(args, "--strict-mcp-config") {
			t.Errorf("%s: %q", mode, args)
		}
	}
}

// An image task that leaves no file did not work, whatever its worker says.
func TestImageTask(t *testing.T) {
	repo := newRepo(t)
	for kind, state := range map[string]string{"edit": Done, "nothing": Failed} {
		m, _ := newManager(t, kind, true)
		task, err := m.Propose(t.Context(), "T", "Un logo", Write, repo, "", Image)
		if err != nil || task.Worker != Codex {
			t.Fatalf("%v %+v", err, task)
		}
		if !strings.HasPrefix(workPrompt(task), "$imagegen\n") || !strings.HasSuffix(workPrompt(task), "Un logo") {
			t.Error(workPrompt(task))
		}
		must(m.Approve(t.Context(), task.ID))
		if got := finish(t, m, task.ID); got.State != state || (state == Failed) != strings.Contains(got.Error, "sin dejar ninguna imagen") {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}
