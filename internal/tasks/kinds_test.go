package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func choose(m *Manager, by map[string]string) {
	m.Choose = func(kind string) string { return by[kind] }
}

func TestChoices(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	for _, k := range Kinds {
		if m.Choice(k) != Codex {
			t.Error("default of", k)
		}
	}
	choose(m, map[string]string{Code: "claude", Text: Gemini, Image: Gemini})
	if m.Choice(Code) != Codex || m.Choice(Text) != Gemini || m.Choice(Image) != Codex {
		t.Error("a choice that is not valid must not count")
	}
	for _, c := range []struct {
		kind, worker string
		ok           bool
	}{{Code, Codex, true}, {Text, Gemini, true}, {Image, Codex, true}, {Image, Gemini, false}, {"video", Codex, false}, {Code, "claude", false}, {Code, "", false}} {
		if err := CheckChoice(c.kind, c.worker); (err == nil) != c.ok {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestProposalFollowsTheChoice(t *testing.T) {
	repo := newRepo(t)
	m, a, f := geminiManager(t, "edit")
	choose(m, map[string]string{Text: Gemini})
	for _, c := range []struct{ worker, kind, mode, want string }{
		{"", "", Read, Codex}, {"", Text, Write, Gemini}, {Codex, Text, Write, Codex}, {"", Image, Write, Codex},
		{Gemini, Image, Write, ""}, {"", Image, Read, ""}, {"", "video", Write, ""}, {"claude", Code, Write, ""},
	} {
		task, err := m.Propose(t.Context(), "T", "P", c.mode, repo, c.worker, c.kind)
		if (err != nil) != (c.want == "") || task.Worker != c.want {
			t.Errorf("%+v: %v %+v", c, err, task)
		}
	}
	// Claude named someone else than the user did: the dialog says so.
	task, err := m.Propose(t.Context(), "T", "P", Read, repo, Codex, Text)
	must(err)
	must(m.Approve(t.Context(), task.ID))
	finish(t, m, task.ID)
	if !strings.Contains(a.texts[0], "en Ajustes elegiste a Gemini") || !strings.Contains(a.texts[0], "Tipo de trabajo: textos") {
		t.Fatal(a.texts[0])
	}
	// The one the user chose is off: nobody takes its place.
	f.off = true
	if _, err := m.Propose(t.Context(), "T", "P", Read, repo, "", Text); err == nil || !strings.Contains(err.Error(), "no está activado") {
		t.Fatal(err)
	}
}

func TestAssign(t *testing.T) {
	repo := newRepo(t)
	m, a, f := geminiManager(t, "edit")
	task := propose(t, m, repo, Write)
	must(m.Assign(task.ID, Gemini))
	// Not while the user is being asked about it.
	m.Confirm = func(_, text string) bool {
		a.texts = append(a.texts, text)
		if err := m.Assign(task.ID, Codex); !errors.Is(err, ErrDialog) {
			t.Errorf("changed under the dialog: %v", err)
		}
		return true
	}
	must(m.Approve(t.Context(), task.ID))
	if got := finish(t, m, task.ID); got.Worker != Gemini || got.State != Done || !strings.Contains(a.texts[0], "una tarea para Gemini") {
		t.Fatalf("%+v %v", got, a.texts)
	}
	if err := m.Assign(task.ID, Codex); !errors.Is(err, ErrState) {
		t.Error(err)
	}
	if err := m.Assign("0123456789ab", Codex); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	image, err := m.Propose(t.Context(), "T", "P", Write, repo, "", Image)
	must(err)
	if err := m.Assign(image.ID, Gemini); err == nil || !strings.Contains(err.Error(), "no puede hacer imágenes") {
		t.Error(err)
	}
	f.off = true
	if err := m.Assign(propose(t, m, repo, Write).ID, Gemini); err == nil {
		t.Error("given to Gemini, which is off")
	}
}

func TestCheckChoices(t *testing.T) {
	m, _ := newManager(t, "edit", true)
	choose(m, map[string]string{Text: Gemini})
	if got := m.CheckChoices(t.Context()); len(got) != 1 || !strings.Contains(got[Text], "no está activado") {
		t.Errorf("%v", got)
	}
	m.Limits = used(100)
	if got := m.CheckChoices(t.Context()); len(got) != 3 || !strings.Contains(got[Image], "Codex llegó a su límite") {
		t.Errorf("%v", got)
	}
	m.Login = func(context.Context) (string, error) { return "", UserError("sin sesión") }
	if got := m.CheckChoices(t.Context()); got[Code] != "sin sesión" {
		t.Errorf("%v", got)
	}
}

// An image task that leaves no file did not work, whatever its worker says.
func TestImageTask(t *testing.T) {
	repo := newRepo(t)
	for kind, state := range map[string]string{"edit": Done, "nothing": Failed} {
		m, _ := newManager(t, kind, true)
		task, err := m.Propose(t.Context(), "T", "Un logo", Write, repo, "", Image)
		must(err)
		if p := workPrompt(task); !strings.HasPrefix(p, "$imagegen\n") || !strings.HasSuffix(p, "Un logo") {
			t.Error(p)
		}
		must(m.Approve(t.Context(), task.ID))
		if got := finish(t, m, task.ID); got.State != state || (state == Failed) != strings.Contains(got.Error, "sin dejar ninguna imagen") {
			t.Errorf("%s: %+v", kind, got)
		}
	}
}
