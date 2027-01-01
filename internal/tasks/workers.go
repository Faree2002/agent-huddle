package tasks

import (
	"context"
	"os/exec"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// Workers: who does a task.
const (
	Codex  = "codex"
	Gemini = "gemini"
	// NanoBanana is not an agent: it is Google's image service, which gets a text and returns a picture.
	NanoBanana = "nanobanana"
)

// GeminiTool is what the tasks need from Google's program (package gemini).
type GeminiTool interface {
	On() bool // the user turned it on and it is installed
	Login(context.Context) (string, error)
	Limits(context.Context) (*limits.Reading, error)
	// Prepare checks the program and sets up its guard for the task in dir.
	Prepare(ctx context.Context, dir string) error
	Command(ctx context.Context, copyDir, tmp, prompt string) *exec.Cmd
	// Checked says what the guard allowed and whether something wrote outside the copy.
	Checked(dir string) (allowed map[string]int, escaped bool, err error)
}

// WorkerName is how a worker is shown.
func WorkerName(id string) string {
	switch id {
	case Gemini:
		return "Gemini"
	case NanoBanana:
		return "Nano Banana"
	}
	return "Codex"
}

// risk is what the user has to know before giving a task to a worker.
func risk(id string) string {
	if id == Gemini {
		return "Trabaja encerrado en la copia y sin Internet, pero ese encierro es menos firme que el de Codex. Google recibe lo que lee del proyecto y puede usarlo según tu cuenta."
	}
	return "Codex puede leer otros archivos de esta PC y usar la red."
}

const errNanoBanana = UserError("Nano Banana no está activado: se activa en Ajustes, Reparto de tareas")

func (m *Manager) checkWorker(id string) (string, error) {
	switch id {
	case "", Codex:
		return Codex, nil
	case Gemini:
		if m.Gemini == nil || !m.Gemini.On() {
			return "", UserError("Gemini no está activado: se activa en Ajustes, Reparto de tareas")
		}
		return Gemini, nil
	case NanoBanana:
		if m.Images == nil || !m.Images.On() {
			return "", errNanoBanana
		}
		return NanoBanana, nil
	}
	return "", errWorker
}

// worker is one of them, as it was found just now.
type worker struct {
	id, login string
	usage     *limits.Reading // nil when unknown
}

func (w worker) name() string { return WorkerName(w.id) }

// look checks the session of a worker and asks for its usage.
func (m *Manager) look(ctx context.Context, id string) (worker, error) {
	id, err := m.checkWorker(id)
	if err != nil {
		return worker{}, err
	}
	w := worker{id: id}
	switch id {
	case Gemini:
		w.login, err = m.Gemini.Login(ctx)
	case NanoBanana:
		w.login, err = m.Images.Login(ctx)
	default:
		w.login, err = m.Login(ctx)
	}
	if err == nil {
		w.usage = m.usage(ctx, id)
	}
	return w, err
}

func (m *Manager) usage(ctx context.Context, id string) *limits.Reading {
	if id == NanoBanana {
		return nil // it is paid by image: Google's API does not tell what is left
	}
	ask := m.Limits
	if id == Gemini {
		if m.Gemini == nil {
			return nil
		}
		ask = m.Gemini.Limits
	}
	r, err := ask(ctx)
	if err != nil {
		return nil // shown as unknown
	}
	return r
}
