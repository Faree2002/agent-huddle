package tasks

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Kinds of work: the user can choose who does each one.
const (
	Code  = "code"
	Text  = "text"
	Image = "image"
)

// Kinds and Names list them, and the workers, in the order they are shown.
var (
	Kinds = []string{Code, Text, Image}
	Names = []string{Codex, Gemini, NanoBanana}
)

const errWorker = UserError("quien hace la tarea tiene que ser codex, gemini o nanobanana")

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

// Can reports whether a worker is able to do a kind of work. Gemini makes no
// images, because its guard allows it nothing but the terminal; Nano Banana makes nothing else.
func Can(worker, kind string) bool { return CheckChoice(kind, worker) == nil }

// CheckChoice fails unless a worker can be chosen for a kind of work.
func CheckChoice(kind, worker string) error {
	switch {
	case !slices.Contains(Kinds, kind):
		return UserError("el tipo de trabajo tiene que ser code, text o image")
	case !slices.Contains(Names, worker):
		return errWorker
	case kind == Image && worker == Gemini, kind != Image && worker == NanoBanana:
		return UserError(fmt.Sprintf("%s no puede hacer %s: elegí otra IA", WorkerName(worker), kindName(kind)))
	}
	return nil
}

// Choice returns who the user wants for a kind of work: Codex, which can do everything, until they
// choose. A choice that is not valid, as in a settings file changed by hand, does not count.
func (m *Manager) Choice(kind string) string {
	if m.Choose != nil {
		if id := m.Choose(kind); Can(id, kind) {
			return id
		}
	}
	return Codex
}

// CheckChoices looks for whoever the user chose and returns, by kind of work, why it cannot start.
func (m *Manager) CheckChoices(ctx context.Context) map[string]string {
	out, seen := map[string]string{}, map[string]string{}
	for _, kind := range Kinds {
		id := m.Choice(kind)
		if _, ok := seen[id]; !ok {
			seen[id] = ""
			w, err := m.look(ctx, id)
			if err == nil && exhausted(w.usage, time.Now()) {
				err = UserError(WorkerName(id) + " llegó a su límite de uso: probá cuando se renueve")
			}
			if err != nil {
				seen[id] = err.Error()
			}
		}
		if seen[id] != "" {
			out[kind] = seen[id]
		}
	}
	return out
}

// Assign gives a task that waits to another worker. Not while a dialog is open: the user may be
// approving it for the one it had.
func (m *Manager) Assign(id, worker string) error {
	if !m.dialog.TryLock() {
		return ErrDialog
	}
	defer m.dialog.Unlock()
	worker, err := m.checkWorker(worker)
	if err != nil {
		return err
	}
	m.mu.Lock()
	t := m.tasks[id]
	switch {
	case t == nil:
		err = ErrNotFound
	case t.State != Pending:
		err = ErrState
	default:
		err = CheckChoice(kindOf(t.Kind), worker)
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	next := *t
	next.Worker = worker
	if err = m.save(&next); err == nil {
		*t = next
	}
	m.mu.Unlock()
	if err == nil {
		m.changed(next)
	}
	return err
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
