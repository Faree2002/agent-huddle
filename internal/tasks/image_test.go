package tasks

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeImages struct {
	off  bool
	pic  Picture
	err  error
	wait bool
	asks []string
}

func (f *fakeImages) On() bool                              { return !f.off }
func (f *fakeImages) Login(context.Context) (string, error) { return "clave de API de Google", nil }
func (f *fakeImages) Generate(ctx context.Context, prompt string) (Picture, error) {
	f.asks = append(f.asks, prompt)
	if f.wait {
		<-ctx.Done()
		return Picture{}, ctx.Err()
	}
	return f.pic, f.err
}

func imageTask(t *testing.T, answer bool) (*Manager, *asked, *fakeImages, Task) {
	t.Helper()
	m, a := newManager(t, "fail", answer) // Codex must not be the one
	f := &fakeImages{pic: Picture{Data: []byte("\x89PNG\r\n\x1a\nfoto"), Ext: ".png", Text: "Listo", Usage: &Usage{Input: 1}, USD: 0.034}}
	m.Images = f
	choose(m, map[string]string{Image: NanoBanana})
	task, err := m.Propose(t.Context(), "Un logo: ¡él!", "Un logo", Write, newRepo(t), "", Image)
	must(err)
	if task.Worker != NanoBanana {
		t.Fatalf("%+v", task)
	}
	return m, a, f, task
}

func TestNanoBanana(t *testing.T) {
	m, a, f, task := imageTask(t, true)
	must(os.WriteFile(filepath.Join(task.Repo, "sin-guardar"), nil, 0o600))
	must(m.Approve(t.Context(), task.ID))
	got := finish(t, m, task.ID)
	if got.State != Done || !strings.Contains(got.Stat, "imagen-un-logo-el.png") || got.Summary != "Listo" || got.USD != 0.034 || len(f.asks) != 1 || f.asks[0] != "Un logo" {
		t.Fatalf("%+v %q", got, f.asks)
	}
	file, err := m.ImageFile(task.ID)
	must(err)
	if b, err := os.ReadFile(file); err != nil || !bytes.Equal(b, f.pic.Data) || file != got.Image {
		t.Error(err, file)
	}
	// The cost is said before the yes, above anything Claude wrote.
	own, _, _ := strings.Cut(a.texts[0], "Lo que escribió Claude:")
	for _, want := range []string{"US$ 0,04", "Nano Banana", "ningún archivo del proyecto", "Permiso: agregar una imagen"} {
		if !strings.Contains(own, want) {
			t.Errorf("%q is not in\n%s", want, own)
		}
	}
	if strings.Contains(own, "sin datos") || strings.Contains(own, "Codex") {
		t.Error(own)
	}
	m.Prune(t.Context(), time.Now().Add(time.Hour))
	if _, err := m.Get(task.ID); err != nil {
		t.Error("a paid image was deleted by itself")
	}
}

func TestNanoBananaNeedsTheYes(t *testing.T) {
	m, _, f, task := imageTask(t, false)
	if err := m.Approve(t.Context(), task.ID); err != ErrDeclined || len(f.asks) != 0 {
		t.Error(err, f.asks)
	}
	f.off = true
	if err := m.Approve(t.Context(), task.ID); err != errNanoBanana {
		t.Error(err)
	}
	// Turned off, nobody takes its place.
	if got := m.CheckChoices(t.Context()); m.Choice(Image) != NanoBanana || !strings.Contains(got[Image], "no está activado") {
		t.Error(got)
	}
	m.Images = nil
	if _, err := m.Propose(t.Context(), "T", "P", Write, task.Repo, NanoBanana, Image); err != errNanoBanana {
		t.Error(err)
	}
	for _, kind := range []string{Code, Text} {
		if Can(NanoBanana, kind) {
			t.Error("it only makes images, not", kind)
		}
	}
}

// A paid image is kept even when the project ignores it, and no file of the project is replaced.
func TestNanoBananaKeepsTheImage(t *testing.T) {
	m, _, _, task := imageTask(t, true)
	must(os.WriteFile(filepath.Join(task.Repo, "imagen-un-logo-el.png"), []byte("otra"), 0o600))
	runGit(t, task.Repo, "add", ".")
	runGit(t, task.Repo, "commit", "-qm", "dos")
	task, err := m.Propose(t.Context(), task.Title, "P", Write, task.Repo, "", Image)
	must(err)
	must(m.Approve(t.Context(), task.ID))
	if got := finish(t, m, task.ID); got.State != Done || !strings.Contains(got.Stat, "imagen-un-logo-el-2.png") || strings.Contains(got.Stat, "el.png") {
		t.Fatalf("%+v", got)
	}
	must(os.WriteFile(filepath.Join(task.Repo, ".gitignore"), []byte("*.png\n"), 0o600))
	runGit(t, task.Repo, "add", ".")
	runGit(t, task.Repo, "commit", "-qm", "tres")
	task, err = m.Propose(t.Context(), "T", "P", Write, task.Repo, "", Image)
	must(err)
	must(m.Approve(t.Context(), task.ID))
	if got := finish(t, m, task.ID); got.State != Done || got.Patch != "" || got.Image == "" {
		t.Fatalf("%+v", got)
	}
}

func TestNanoBananaFails(t *testing.T) {
	m, _, f, task := imageTask(t, true)
	f.pic, f.err = Picture{USD: 0.002}, UserError("sus reglas")
	must(m.Approve(t.Context(), task.ID))
	if got := finish(t, m, task.ID); got.State != Failed || got.Error != "sus reglas" || got.USD != 0.002 || got.Image != "" {
		t.Fatalf("%+v", got)
	}
	if _, err := m.ImageFile(task.ID); err != ErrNotFound {
		t.Error(err)
	}
	// Stopped by the user: it may be charged, and nothing else would say so.
	m, _, f, task = imageTask(t, true)
	f.wait = true
	must(m.Approve(t.Context(), task.ID))
	for range 200 {
		if got, _ := m.Get(task.ID); got.State == Running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond) // the copy is made first
	must(m.Cancel(task.ID))
	if got := finish(t, m, task.ID); got.State != Cancelled || (got.Summary != "" && !strings.Contains(got.Summary, "puede cobrar")) {
		t.Fatalf("%+v", got)
	}
}

func TestImageName(t *testing.T) {
	for title, want := range map[string]string{"Ícono  ñandú/../x": "imagen-icono-nandu-x", "日本": "imagen", strings.Repeat("palabra ", 20): "imagen-palabra-palabra-palabra-palabra-palabra"} {
		if got := imageName(title); got != want {
			t.Errorf("%q: %s", title, got)
		}
	}
}
