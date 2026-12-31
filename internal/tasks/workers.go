package tasks

import (
	"context"
	"os/exec"
	"slices"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// Workers: who does a task.
const (
	Codex  = "codex"
	Gemini = "gemini"
	Claude = "claude" // besides being the administrator
)

// allWorkers in the order they are shown.
var allWorkers = []string{Codex, Gemini, Claude}

const errWorker = UserError("quien hace la tarea tiene que ser codex, gemini o claude")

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
	case Claude:
		return "Claude"
	}
	return "Codex"
}

// risk is what the user has to know before giving a task to a worker.
func risk(id string) string {
	if id == Gemini {
		return "Trabaja encerrado en la copia y sin Internet, pero ese encierro es menos firme que el de Codex. Google recibe lo que lee del proyecto y puede usarlo según tu cuenta."
	}
	if id == Claude {
		return "Claude solo puede leer y cambiar archivos de la copia: no ejecuta comandos ni usa la red. Lo que lee del proyecto va a Anthropic o a tu proveedor."
	}
	return "Codex puede leer otros archivos de esta PC y usar la red."
}

// Workers returns who can get tasks now.
func (m *Manager) Workers() []string {
	if m.Gemini != nil && m.Gemini.On() {
		return []string{Codex, Gemini, Claude}
	}
	return []string{Codex, Claude}
}

func (m *Manager) checkWorker(id string) (string, error) {
	switch id {
	case "", Codex:
		return Codex, nil
	case Gemini:
		if m.Gemini == nil || !m.Gemini.On() {
			return "", UserError("Gemini no está activado: se activa en Ajustes, Reparto de tareas")
		}
		return Gemini, nil
	case Claude:
		return Claude, nil
	}
	return "", errWorker
}

// worker is one of them, as it was found just now.
type worker struct {
	id, login string
	usage     *limits.Reading // nil when unknown
	missing   error           // why it cannot start now
}

func (w worker) name() string { return WorkerName(w.id) }

// look checks the session of a worker and asks for its usage.
func (m *Manager) look(ctx context.Context, id string) (worker, error) {
	id, err := m.checkWorker(id)
	if err != nil {
		return worker{}, err
	}
	w := worker{id: id}
	account := ""
	switch id {
	case Gemini:
		w.login, err = m.Gemini.Login(ctx)
	case Claude:
		account, err = m.AdminLogin(ctx)
		w.login = accountName(account)
	default:
		w.login, err = m.Login(ctx)
	}
	if err == nil {
		w.usage = m.usage(ctx, id, account)
	}
	return w, err
}

// usage asks for the usage of a worker; account is how Claude is signed in.
func (m *Manager) usage(ctx context.Context, id, account string) *limits.Reading {
	if id == Claude {
		r, _ := m.claudeUsage(account)
		return r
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

func errLimit(id string) error {
	return UserError(WorkerName(id) + " llegó a su límite de uso: probá cuando se renueve")
}

// names joins the names of the workers of a plan, each once.
func names(items []Item) string {
	var out []string
	for _, id := range workersOf(items) {
		out = append(out, WorkerName(id))
	}
	if n := len(out) - 1; n > 0 {
		return strings.Join(out[:n], ", ") + " y " + out[n]
	}
	return strings.Join(out, "")
}

// workersOf returns who takes part in a plan, in order.
func workersOf(items []Item) []string {
	var out []string
	for _, id := range allWorkers {
		if slices.ContainsFunc(items, func(it Item) bool { return it.Worker == id || (it.Worker == "" && id == Codex) }) {
			out = append(out, id)
		}
	}
	return out
}
