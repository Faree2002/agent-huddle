package tasks

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Kinds of work: the user can choose who does each one.
const (
	Code  = "code"
	Text  = "text"
	Image = "image"
)

// Kinds lists them in the order they are shown.
var Kinds = []string{Code, Text, Image}

// Auto leaves the choice to the administrator, by what each worker does well and its usage.
const Auto = "auto"

func kindName(kind string) string {
	switch kind {
	case Text:
		return "textos"
	case Image:
		return "imágenes"
	}
	return "código"
}

// kindOf reads the kind of tasks kept by earlier versions, which had none.
func kindOf(kind string) string {
	if kind == "" {
		return Code
	}
	return kind
}

// Can reports whether a worker is able to do a kind of work. Images are made only by Codex: the
// guard of Gemini allows it nothing but the terminal, and Claude Code has no tool for them.
func Can(worker, kind string) bool {
	return slices.Contains(allWorkers, worker) && slices.Contains(Kinds, kind) && (kind != Image || worker == Codex)
}

// DefaultChoice is who does a kind of work until the user chooses.
func DefaultChoice(kind string) string {
	if kind == Image {
		return Codex
	}
	return Auto
}

// CheckChoice fails unless worker, or Auto, can be chosen for a kind of work.
func CheckChoice(kind, worker string) error {
	switch {
	case !slices.Contains(Kinds, kind):
		return UserError("el tipo de trabajo tiene que ser code, text o image")
	case worker == Auto || Can(worker, kind):
		return nil
	case !slices.Contains(allWorkers, worker):
		return errWorker
	}
	return errCannot(worker, kind)
}

func errCannot(worker, kind string) error {
	return UserError(fmt.Sprintf("%s no puede hacer %s: elegí otra IA", WorkerName(worker), kindName(kind)))
}

// Choice returns who the user wants for a kind of work. One that is not valid, as in a settings file
// changed by hand, counts as not chosen.
func (m *Manager) Choice(kind string) string {
	if m.Choose != nil {
		if id := m.Choose(kind); id != "" && CheckChoice(kind, id) == nil {
			return id
		}
	}
	return DefaultChoice(kind)
}

// Notice says why a worker of a plan cannot start now.
type Notice struct {
	Worker string `json:"worker"`
	Text   string `json:"text"`
}

// CheckChoices looks for whoever the user chose and returns, by kind of work, why it cannot start.
func (m *Manager) CheckChoices(ctx context.Context) map[string]string {
	out, seen := map[string]string{}, map[string]string{}
	for _, kind := range Kinds {
		id := m.Choice(kind)
		if id == Auto {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = ""
			if w := m.find(ctx, id); w.missing != nil {
				seen[id] = w.missing.Error()
			}
		}
		if seen[id] != "" {
			out[kind] = seen[id]
		}
	}
	return out
}

// find looks for a worker and notes why it cannot start now, if so.
func (m *Manager) find(ctx context.Context, id string) worker {
	w, err := m.look(ctx, id)
	if err == nil && exhausted(w.usage, time.Now()) {
		err = errLimit(id)
	}
	w.id, w.missing = id, err
	return w
}

// assign gives each task of a new plan to whoever the user chose for its kind. Where they left it
// open, it keeps the administrator's choice if that worker can do it. It never replaces a choice of the
// user: a worker that cannot start is a notice for them to decide.
func (m *Manager) assign(items []Item, crew []worker) []Notice {
	var notices []Notice
	for i := range items {
		it := &items[i]
		if !slices.Contains(Kinds, it.Kind) {
			it.Kind = Code
		}
		if it.Kind == Image {
			it.Mode = Write // the image is a file
		}
		fits := func(w worker) bool { return Can(w.id, it.Kind) }
		ready := func(w worker) bool { return w.missing == nil && fits(w) }
		if id := m.Choice(it.Kind); id != Auto {
			it.Worker = id
		} else if !slices.ContainsFunc(crew, func(w worker) bool { return w.id == it.Worker && ready(w) }) {
			n := slices.IndexFunc(crew, ready)
			if n < 0 {
				n = slices.IndexFunc(crew, fits)
			}
			it.Worker = Codex // can do everything
			if n >= 0 {
				it.Worker = crew[n].id
			}
		}
		n := slices.IndexFunc(crew, func(w worker) bool { return w.id == it.Worker })
		if n < 0 || crew[n].missing == nil || slices.ContainsFunc(notices, func(x Notice) bool { return x.Worker == it.Worker }) {
			continue
		}
		notices = append(notices, Notice{it.Worker, clip(clean(crew[n].missing.Error(), true), 600)})
	}
	return notices
}

// choicesText tells the administrator what the user already decided.
func (m *Manager) choicesText() string {
	var out []string
	for _, kind := range Kinds {
		if id := m.Choice(kind); id != Auto {
			out = append(out, fmt.Sprintf("%q lo hace siempre %s", kind, id))
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "  La persona ya eligió: " + strings.Join(out, "; ") + ".\n"
}

// imagePrompt goes before the request of an image. Codex keeps what its own tool makes outside the
// project, where Agent Huddle would not see it.
const imagePrompt = `$imagegen
Generá la imagen con tu herramienta integrada de imágenes, sin claves de API ni programas propios. Después copiá el archivo final a la carpeta actual, que es una copia del proyecto, en la ruta que dice el pedido o en una que tenga sentido. Si no tenés esa herramienta, no la reemplaces por otra cosa: decilo.

Pedido:
`

// workPrompt is the request as its worker gets it.
func workPrompt(t Task) string {
	if t.Kind == Image {
		return imagePrompt + t.Prompt
	}
	return t.Prompt
}
