package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const geminiPrompt = `Trabajás solo en la carpeta actual, que es una copia de un proyecto. Reglas del entorno:
- Solo tenés la terminal, con PowerShell. Las demás herramientas están desactivadas: leé y cambiá los archivos con comandos.
- No hay Internet y no se puede leer ni escribir fuera de la carpeta. Si algo se rechaza, no insistas: seguí sin eso y decilo al final.
- No podés ejecutar Python ni otros lenguajes, pruebas, compiladores ni Git (tampoco git diff). Aunque el pedido lo diga, no lo intentes: comprobá releyendo los archivos o buscando texto en ellos, y decí al final qué quedó sin ejecutar.
- Guardá los archivos en UTF-8 sin BOM y respetá los fines de línea que ya tienen.
- No hace falta guardar los cambios en Git: quedan en los archivos.
%s- Al terminar, respondé qué hiciste, qué comprobaste y qué quedó pendiente, en el idioma del pedido.

Pedido:
%s`

// asideName holds, during a task, the folders that Antigravity CLI would load from the project. They
// can name programs, and it runs those outside its sandbox.
const asideName = "aside"

var customFolders = []string{".agents", ".agent", "_agents", "_agent", ".gemini", ".antigravity"}

// setAside moves those folders out of the copy and returns how to put them back.
func setAside(copyDir, aside string) (restore func() error, err error) {
	type moved struct{ from, to string }
	var all []moved
	restore = func() error {
		if len(all) == 0 {
			return nil
		}
		if err := tidy(copyDir); err != nil { // no links to follow when deleting
			return err
		}
		for _, x := range all {
			parent := filepath.Dir(x.from)
			if err := os.MkdirAll(parent, 0o700); err != nil {
				return err
			}
			if real, err := filepath.EvalSymlinks(parent); err != nil || !strings.EqualFold(real, parent) {
				return errors.Join(UserError("la copia quedó con un enlace en lugar de una carpeta del proyecto"), err)
			}
			if err := os.RemoveAll(x.from); err != nil {
				return err
			}
			if err := os.Rename(x.to, x.from); err != nil {
				return err
			}
		}
		all = nil
		return nil
	}
	var found []string
	err = filepath.WalkDir(copyDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(customFolders, func(n string) bool { return strings.EqualFold(n, d.Name()) }) || p == copyDir {
			return nil
		}
		found = append(found, p)
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil || len(found) == 0 {
		return restore, err
	}
	if err := os.MkdirAll(aside, 0o700); err != nil {
		return restore, err
	}
	for i, p := range found {
		to := filepath.Join(aside, strconv.Itoa(i))
		if err := os.Rename(p, to); err != nil {
			return restore, err
		}
		all = append(all, moved{p, to})
	}
	return restore, nil
}

// runGemini does the work of a task in its copy. The second error means that the copy could not be
// left as a copy of the project, so its changes must not be read.
func (m *Manager) runGemini(ctx context.Context, home, copyDir, tmp string, t *Task) (runErr, bad error) {
	if m.Gemini == nil {
		return UserError("Gemini no está disponible"), nil
	}
	restore, err := setAside(copyDir, filepath.Join(home, asideName))
	defer func() { bad = restore() }()
	if err != nil {
		return err, nil
	}
	if err := m.Gemini.Prepare(ctx, home); err != nil {
		return err, nil
	}
	only := ""
	if t.Mode == Read {
		only = "- Esta tarea es solo de lectura: no cambies archivos, los cambios se descartan.\n"
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := m.Gemini.Command(ctx, copyDir, tmp, fmt.Sprintf(geminiPrompt, only, t.Prompt))
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err, nil
	}
	errTail := &tail{max: 2000}
	cmd.Stderr, cmd.WaitDelay = errTail, 5*time.Second
	end, err := startTree(cmd)
	if err != nil {
		return err, nil
	}
	res := readGemini(out, func(done map[string]int) error {
		allowed, escaped, err := m.Gemini.Checked(home)
		return unchecked(done, allowed, escaped, err)
	})
	if res.stop != nil {
		stop() // before anything else happens
	}
	werr := cmd.Wait()
	end()
	if _, escaped, err := m.Gemini.Checked(home); res.stop == nil && (escaped || err != nil) {
		res.stop = unchecked(nil, nil, escaped, err)
	}
	t.Summary, t.Usage, t.Blocked = clip(clean(res.last, true), maxSummary), res.usage, res.blocked
	switch {
	case res.stop != nil:
		return res.stop, nil
	case res.completed && strings.TrimSpace(res.last) != "":
		return nil, nil
	case res.completed:
		return UserError("Gemini terminó sin responder: puede que haya rechazado el pedido"), nil
	case res.failure != "":
		return errors.New("Gemini informó un error: " + res.failure), nil
	case werr != nil:
		return errors.New("Gemini terminó con un error: " + strings.TrimSpace(errTail.String())), nil
	}
	return errors.New("la tarea quedó sin completar: Gemini terminó antes"), nil
}

// unchecked fails when something was done without the guard's permission, which it writes down
// before each action.
func unchecked(done, allowed map[string]int, escaped bool, err error) error {
	if err != nil {
		return fmt.Errorf("se detuvo a Gemini porque no se pudo leer el registro de control: %w", err)
	}
	if escaped {
		return UserError("se detuvo a Gemini porque un comando pudo escribir fuera de la copia")
	}
	const cmd = "run_command"
	other, ok := 0, 0
	for k, n := range done {
		if k != cmd {
			other += n
		}
	}
	for k, n := range allowed {
		if k != cmd {
			ok += n
		}
	}
	if done[cmd] > allowed[cmd] || other > ok {
		return UserError("se detuvo a Gemini porque hizo algo sin pasar por el control")
	}
	return nil
}

type geminiOutcome struct {
	outcome
	blocked bool
	stop    error
}

// readGemini reads the JSON lines of Antigravity CLI. check runs after each action, with how many
// were done of each kind; an error from it ends the reading.
func readGemini(r io.Reader, check func(map[string]int) error) geminiOutcome {
	var o geminiOutcome
	done := map[string]int{}
	rd := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := readLine(rd, 8<<20)
		var e struct {
			Event string `json:"event"`
			Step  struct {
				Type  string `json:"step_type"`
				State string `json:"state"`
				Tool  string `json:"tool_name"`
			} `json:"step_update"`
			Result struct {
				Status   string `json:"status"`
				Response string `json:"response"`
				Error    any    `json:"error"`
				Usage    *struct {
					Input    int64 `json:"input_tokens"`
					Output   int64 `json:"output_tokens"`
					Thinking int64 `json:"thinking_tokens"`
					Cached   int64 `json:"cache_read_tokens"`
				} `json:"usage"`
				Denied []json.RawMessage `json:"denied_actions"`
			} `json:"result"`
		}
		if json.Unmarshal(line, &e) == nil {
			switch s := e.Step; {
			case e.Event == "result":
				if u := e.Result.Usage; u != nil { // as Codex counts: the input includes what came from the cache
					o.usage = &Usage{Input: u.Input + u.Cached, Cached: u.Cached, Output: u.Output, Reasoning: u.Thinking}
				}
				o.last, o.blocked = e.Result.Response, o.blocked || len(e.Result.Denied) > 0
				if o.completed = e.Result.Status == "SUCCESS"; !o.completed {
					if o.failure, _ = e.Result.Error.(string); o.failure == "" {
						o.failure = "sin detalle"
					}
				}
				return o // a program it left open must not hold the task
			case s.Type == "subagent":
				o.stop = UserError("se detuvo a Gemini porque quiso repartir la tarea sin pasar por el control")
				return o
			case s.Type == "tool" && s.State == "ERROR":
				o.blocked = true // unless another command works later
			case s.Type == "tool" && s.State == "DONE":
				done[s.Tool]++
				o.blocked = false
				if o.stop = check(done); o.stop != nil {
					return o
				}
			}
		}
		if err != nil {
			return o
		}
	}
}
