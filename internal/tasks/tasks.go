// Package tasks hands tasks to the workers: Codex, Gemini or, for images, Nano Banana. The user writes them in the app, or Claude
// proposes them from its own sessions: this app never starts it. Nothing runs until the user says yes in a
// dialog of the app. They work in their own copy of the project (a Git worktree) and nothing here
// merges, pushes or applies its changes.
package tasks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// States of a task. Only a pending one can be approved, and none ever runs twice.
const (
	Pending     = "pending"
	Running     = "running"
	Done        = "done"
	Failed      = "failed"
	Rejected    = "rejected"
	Cancelled   = "cancelled"
	Interrupted = "interrupted" // Agent Huddle closed while it was running
)

// Modes: what Codex may do in its copy.
const (
	Read  = "read"
	Write = "write"
)

const (
	maxPrompt  = 8000
	maxTitle   = 120
	maxPending = 20
	maxSummary = 16000
)

// EnvMarker is set for Codex and everything it runs: with it, `huddle mcp` refuses to start, so a
// task cannot hand out another one.
const EnvMarker = "AGENT_HUDDLE_TASK"

// Usage is what Codex reported at the end. It is never estimated.
type Usage struct {
	Input     int64 `json:"input_tokens"`
	Cached    int64 `json:"cached_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Reasoning int64 `json:"reasoning_output_tokens"`
}

// Task is one proposal and what became of it.
type Task struct {
	ID        string  `json:"id"`
	State     string  `json:"state"`
	Mode      string  `json:"mode"`
	Title     string  `json:"title"`
	Prompt    string  `json:"prompt"`
	Worker    string  `json:"worker,omitempty"`   // empty in the tasks of earlier versions: Codex
	Kind      string  `json:"kind,omitempty"`     // empty in the tasks of earlier versions: Code
	FromApp   bool    `json:"from_app,omitempty"` // written in the app, not proposed by Claude
	Repo      string  `json:"repo"`
	Base      string  `json:"base"`  // commit the copy starts from
	Dirty     bool    `json:"dirty"` // the project had uncommitted changes, which the copy lacks
	CreatedAt int64   `json:"created_at"`
	StartedAt int64   `json:"started_at,omitempty"`
	EndedAt   int64   `json:"ended_at,omitempty"`
	Summary   string  `json:"summary,omitempty"`
	Error     string  `json:"error,omitempty"`
	Stat      string  `json:"stat,omitempty"` // git diff --stat
	Patch     string  `json:"patch,omitempty"`
	Image     string  `json:"image,omitempty"` // the picture Nano Banana made, apart from the copy
	Usage     *Usage  `json:"usage,omitempty"`
	USD       float64 `json:"usd,omitempty"`     // estimated cost; only Nano Banana charges by use
	Blocked   bool    `json:"blocked,omitempty"` // some command could not run in the sandbox
	GitDir    string  `json:"git_dir,omitempty"` // of the copy, noted before the worker could touch it
}

// Closed reports whether nothing else will happen to the task by itself.
func (t Task) Closed() bool { return t.State != Pending && t.State != Running }

// UserError is a refusal whose text is meant for the user.
type UserError string

func (e UserError) Error() string { return string(e) }

const (
	ErrNotFound = UserError("esa tarea no existe")
	ErrBusy     = UserError("ya hay una tarea en curso: esperá a que termine")
	ErrState    = UserError("la tarea ya no está en ese estado")
	ErrDialog   = UserError("ya hay una confirmación abierta en la PC")
	ErrDeclined = UserError("no se confirmó")
)

// Manager keeps the tasks of one data folder. Set the fields before the first call.
type Manager struct {
	// Confirm asks the user in a dialog of the app and is the only way to approve.
	Confirm func(title, text string) bool
	// Login says how Codex is signed in; Limits asks for its usage limits.
	Login  func(context.Context) (string, error)
	Limits func(context.Context) (*limits.Reading, error)
	// Command builds the Codex process.
	Command func(ctx context.Context, args ...string) (*exec.Cmd, error)
	Timeout time.Duration
	// Gemini is the other worker; nil when it is not available.
	Gemini GeminiTool
	// Images is Nano Banana; nil when it is not available.
	Images ImageTool
	// Choose returns who the user wants for a kind of work, empty when they have not chosen.
	Choose func(kind string) string
	// OnChange runs after every change, without the lock.
	OnChange func(Task)

	dir     string
	mu      sync.Mutex
	tasks   map[string]*Task
	running string // task
	cancel  context.CancelFunc
	closed  bool
	wg      sync.WaitGroup
	dialog  sync.Mutex
}

var validID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Open reads the tasks kept in dir. One that was running is marked as interrupted, never resumed.
func Open(dir string) (*Manager, error) {
	m := &Manager{dir: dir, tasks: map[string]*Task{}, Timeout: 20 * time.Minute,
		Login: CodexLogin, Limits: func(ctx context.Context) (*limits.Reading, error) { return limits.Codex(ctx, time.Now) },
		Command: codexCommand}
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if !e.IsDir() || !validID.MatchString(e.Name()) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name(), "task.json"))
		if err != nil {
			continue
		}
		var t Task
		if json.Unmarshal(b, &t) != nil || t.ID != e.Name() {
			continue
		}
		if t.State == Running {
			t.State, t.EndedAt = Interrupted, time.Now().UnixNano()
			t.Error = "Agent Huddle se cerró mientras la tarea estaba en curso."
			_ = os.RemoveAll(filepath.Join(dir, t.ID, "copy", ".git")) // Codex may have replaced it
			if err := m.save(&t); err != nil {
				return nil, err
			}
		}
		m.tasks[t.ID] = &t
	}
	return m, nil
}

func (m *Manager) path(id string, name ...string) string {
	return filepath.Join(append([]string{m.dir, id}, name...)...)
}

func (m *Manager) save(t *Task) error { return m.write(t.ID, "task.json", t) }

func (m *Manager) write(id, name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.path(id), 0o700); err != nil {
		return err
	}
	tmp := m.path(id, name+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path(id, name))
}

func newID() (string, error) {
	var id [6]byte
	_, err := rand.Read(id[:])
	return hex.EncodeToString(id[:]), err
}

func (m *Manager) changed(t Task) {
	if m.OnChange != nil {
		m.OnChange(t)
	}
}

// List returns every task, newest first.
func (m *Manager) List() []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, *t)
	}
	slices.SortFunc(out, func(a, b Task) int { return int(max(min(b.CreatedAt-a.CreatedAt, 1), -1)) })
	return out
}

// Get returns one task.
func (m *Manager) Get(id string) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.tasks[id]; t != nil {
		return *t, nil
	}
	return Task{}, ErrNotFound
}

// Propose records a task for the user to decide. dir is any folder of the project; worker is who
// would do it; when empty, the one the user chose for that kind of work.
func (m *Manager) Propose(ctx context.Context, title, prompt, mode, dir, worker, kind string) (Task, error) {
	return m.add(ctx, Task{Title: title, Prompt: prompt, Mode: mode, Worker: worker, Kind: kind}, dir)
}

// Order records a task written in the app. It waits for the same dialog as the ones Claude proposes:
// another program on this PC could have sent it.
func (m *Manager) Order(ctx context.Context, prompt, mode, dir, worker, kind string) (Task, error) {
	// Windows copies a path as "C:\like this".
	dir = strings.Trim(strings.TrimSpace(dir), `"`)
	return m.add(ctx, Task{Title: firstLine(prompt), Prompt: prompt, Mode: mode, Worker: worker, Kind: kind, FromApp: true}, dir)
}

// firstLine is the title of a request written without one.
func firstLine(prompt string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(clean(prompt, true)), "\n")
	if r := []rune(line); len(r) > 80 {
		return strings.TrimSpace(string(r[:80])) + "…"
	}
	return line
}

func (m *Manager) add(ctx context.Context, in Task, dir string) (Task, error) {
	mode, worker := in.Mode, in.Worker
	title, prompt, err := checkText(in.Title, in.Prompt, mode)
	if err != nil {
		return Task{}, err
	}
	kind := kindOf(in.Kind)
	if worker == "" {
		worker = m.Choice(kind)
	}
	if err := CheckChoice(kind, worker); err != nil {
		return Task{}, err
	}
	if kind == Image && mode != Write {
		return Task{}, UserError("para hacer imágenes, la tarea tiene que poder cambiar su copia")
	}
	if worker, err = m.checkWorker(worker); err != nil {
		return Task{}, err
	}
	if !filepath.IsAbs(dir) {
		return Task{}, UserError("falta la carpeta del proyecto")
	}
	repo, base, dirty, err := inspect(ctx, dir)
	if err != nil {
		return Task{}, err
	}
	id, err := newID()
	if err != nil {
		return Task{}, err
	}
	t := &Task{ID: id, State: Pending, Mode: mode, Title: title, Prompt: prompt, Worker: worker, Kind: kind, FromApp: in.FromApp,
		Repo: repo, Base: base, Dirty: dirty, CreatedAt: time.Now().UnixNano()}
	m.mu.Lock()
	n := 0
	for _, o := range m.tasks {
		if o.State == Pending {
			n++
		}
	}
	if n >= maxPending || m.closed {
		m.mu.Unlock()
		return Task{}, UserError("hay demasiadas tareas esperando tu decisión")
	}
	if err := m.save(t); err != nil {
		m.mu.Unlock()
		return Task{}, err
	}
	m.tasks[t.ID] = t
	out := *t
	m.mu.Unlock()
	m.changed(out)
	return out, nil
}

// checkText returns the title and the request of a task as they will be shown and sent.
func checkText(title, prompt, mode string) (string, string, error) {
	title, prompt = strings.TrimSpace(clean(title, false)), strings.TrimSpace(clean(prompt, true))
	switch {
	case title == "" || prompt == "":
		return "", "", UserError("faltan el título o el pedido")
	case utf8.RuneCountInString(title) > maxTitle:
		return "", "", UserError(fmt.Sprintf("el título pasa de %d caracteres", maxTitle))
	case utf8.RuneCountInString(prompt) > maxPrompt:
		return "", "", UserError(fmt.Sprintf("el pedido pasa de %d caracteres", maxPrompt))
	case mode != Read && mode != Write:
		return "", "", UserError("el modo tiene que ser read o write")
	}
	return title, prompt, nil
}

// clean drops what could make a text look different from what it is: control and invisible
// characters, such as the ones that reverse the reading order.
func clean(s string, lines bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && lines:
			return r
		case r == '\u2028' || r == '\u2029':
			if lines {
				return '\n'
			}
			return ' '
		case r == '\t' || r == '\n' || r == '\u2800' || unicode.Is(unicode.Zs, r):
			return ' '
		case r == utf8.RuneError || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			return -1
		}
		return r
	}, s)
}

// Approve checks the worker, asks the user and starts the task. Whoever calls it cannot answer for the
// user: the yes comes only from Confirm.
func (m *Manager) Approve(ctx context.Context, id string) error {
	if m.Confirm == nil {
		return UserError("las tareas se aprueban desde la app de Agent Huddle")
	}
	if !m.dialog.TryLock() {
		return ErrDialog
	}
	defer m.dialog.Unlock()
	t, err := m.ready(id)
	if err != nil {
		return err
	}
	w, err := m.look(ctx, t.Worker)
	if err != nil {
		return err
	}
	if exhausted(w.usage, time.Now()) {
		return UserError(w.name() + " llegó a su límite de uso. La tarea queda esperando.")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !m.Confirm("Agent Huddle: darle una tarea a "+w.name(), ApprovalText(t, w.login, w.usage, m.Choice(kindOf(t.Kind)))) {
		return ErrDeclined
	}
	return m.start(id)
}

// Busy reports whether a task is in progress.
func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running != ""
}

// Ask shows one more question of the app; false when another is open or there is no app.
func (m *Manager) Ask(title, text string) bool {
	if m.Confirm == nil || !m.dialog.TryLock() {
		return false
	}
	defer m.dialog.Unlock()
	return m.Confirm(title, text)
}

func (m *Manager) ready(id string) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readyLocked(id)
}

func (m *Manager) readyLocked(id string) (Task, error) {
	t := m.tasks[id]
	switch {
	case t == nil:
		return Task{}, ErrNotFound
	case t.State != Pending || m.closed:
		return Task{}, ErrState
	case m.running != "":
		return Task{}, ErrBusy
	}
	return *t, nil
}

func (m *Manager) start(id string) error {
	m.mu.Lock()
	if _, err := m.readyLocked(id); err != nil { // it may have changed while the dialog was open
		m.mu.Unlock()
		return err
	}
	t := m.tasks[id]
	next := *t
	next.State, next.StartedAt = Running, time.Now().UnixNano()
	if err := m.save(&next); err != nil {
		m.mu.Unlock()
		return err
	}
	*t = next
	ctx, cancel := context.WithTimeout(context.Background(), m.Timeout)
	m.running, m.cancel = id, cancel
	m.wg.Add(1)
	m.mu.Unlock()
	m.changed(next)
	go func() {
		defer m.wg.Done()
		defer cancel()
		res := m.run(ctx, next)
		res.EndedAt = time.Now().UnixNano()
		m.mu.Lock()
		if t.State == Cancelled || t.State == Interrupted { // decided while it ran
			res.State, res.Error = t.State, t.Error
		} else if res.State == Failed && ctx.Err() == context.DeadlineExceeded {
			res.State, res.Error = Failed, fmt.Sprintf("Se cortó: pasó el máximo de %s.", minutes(m.Timeout))
		}
		*t = res
		m.running, m.cancel = "", nil
		_ = m.save(t)
		m.mu.Unlock()
		m.changed(res)
	}()
	return nil
}

func minutes(d time.Duration) string { return fmt.Sprintf("%d minutos", int(d.Minutes())) }

// Reject closes a pending task without running it.
func (m *Manager) Reject(id string) error {
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return ErrNotFound
	}
	if t.State != Pending {
		m.mu.Unlock()
		return ErrState
	}
	next := *t
	next.State, next.EndedAt = Rejected, time.Now().UnixNano()
	err := m.save(&next)
	if err == nil {
		*t = next
	}
	m.mu.Unlock()
	if err == nil {
		m.changed(next)
	}
	return err
}

// Cancel stops the running task and everything it started.
func (m *Manager) Cancel(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tasks[id]
	if t == nil {
		return ErrNotFound
	}
	if t.State != Running || m.cancel == nil {
		return ErrState
	}
	t.State, t.Error = Cancelled, ""
	m.cancel()
	return nil
}

// Discard deletes a closed task and its copy. When it ran, there is work to lose and it asks.
func (m *Manager) Discard(ctx context.Context, id string) error {
	t, err := m.Get(id)
	if err != nil {
		return err
	}
	if !t.Closed() {
		return ErrState
	}
	if t.StartedAt != 0 {
		if !m.Ask("Agent Huddle: borrar una tarea", "¿Borrar la tarea «"+t.Title+"», con la respuesta y los cambios de "+WorkerName(t.Worker)+"?\n\n"+
			"No se pueden recuperar. Tu proyecto no se toca.") {
			return ErrDeclined
		}
	}
	return m.remove(ctx, t)
}

func (m *Manager) remove(ctx context.Context, t Task) error {
	m.mu.Lock()
	cur := m.tasks[t.ID]
	if cur == nil || !cur.Closed() || m.running == t.ID {
		m.mu.Unlock()
		return ErrState
	}
	m.mu.Unlock()
	if t.StartedAt != 0 {
		if err := m.removeCopy(ctx, t); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(m.path(t.ID)); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.tasks, t.ID)
	m.mu.Unlock()
	m.changed(Task{ID: t.ID})
	return nil
}

// removeCopy deletes the copy and what was needed to compare it.
func (m *Manager) removeCopy(ctx context.Context, t Task) error {
	// RemoveAll deletes a link itself, never what it points to; git might follow it.
	for _, name := range []string{"copy", "objects", "index", asideName} {
		if err := os.RemoveAll(m.path(t.ID, name)); err != nil {
			return fmt.Errorf("no se pudo borrar la copia: %w", err)
		}
	}
	// Only forgets it in the project: the folder is already gone. Twice, because Git locks the copy
	// while it makes it and may have been stopped then.
	_, _ = git(ctx, t.Repo, nil, "worktree", "remove", "--force", "--force", m.path(t.ID, "copy"))
	return nil
}

// Patch returns the changes the worker made.
func (m *Manager) Patch(id string) ([]byte, error) {
	t, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	if t.Patch == "" {
		return nil, ErrNotFound
	}
	return os.ReadFile(m.path(id, "changes.patch"))
}

// Prune forgets the closed tasks older than cut. Those with changes or an image stay until the user discards
// them.
func (m *Manager) Prune(ctx context.Context, cut time.Time) {
	for _, t := range m.List() {
		if t.Closed() && t.EndedAt < cut.UnixNano() && (t.Mode == Read || t.StartedAt == 0 || (t.State == Done && t.Patch == "" && t.Image == "")) {
			_ = m.remove(ctx, t)
		}
	}
}

// Close stops the running task, which is left as interrupted, and waits for it.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	if t := m.tasks[m.running]; t != nil && t.State == Running {
		t.State, t.Error = Interrupted, "Agent Huddle se cerró mientras la tarea estaba en curso."
		m.cancel()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func exhausted(r *limits.Reading, now time.Time) bool {
	if r == nil {
		return false
	}
	renewed := false
	for _, w := range r.Windows {
		if w.UsedPercent >= 100 {
			if w.ResetsAt == 0 || w.ResetsAt > now.Unix() {
				return true
			}
			renewed = true
		}
	}
	return r.Reached && !renewed // a saved reading keeps saying it after the reset
}

// The dialog must fit on the screen; a longer request is shown in part, saying so.
const (
	dialogWidth = 270 // pixels at 100 %; Windows wraps by itself at about 300
	dialogLines = 22
)

// width is an upper limit of what r takes in the dialog's font (Segoe UI, 9 points).
func width(r rune) int {
	switch {
	case strings.ContainsRune(" ijl.,:;'!|I", r):
		return 4
	case strings.ContainsRune("mwMW@%&", r):
		return 12
	case r < 0x7f && !unicode.IsUpper(r) && !unicode.IsPunct(r) && !unicode.IsSymbol(r):
		return 7
	case r < 0x250:
		return 12
	case r >= 0xfb50 && r <= 0xfdff, r >= 0x12000 && r <= 0x1254f: // whole phrases in one character
		return dialogWidth
	}
	return 20
}

// quote marks every line of the request, cut to the dialog's width, so that none can pass for
// a line of the app. It returns how many characters did not fit.
func quote(s string, maxLines int) (string, int) {
	var b strings.Builder
	n, left := 0, 0
	for _, line := range strings.Split(s, "\n") {
		r := []rune(line)
		for first := true; first || len(r) > 0; first = false {
			end := 0
			for w := 0; end < len(r) && (end == 0 || w+width(r[end]) <= dialogWidth); end++ {
				w += width(r[end])
			}
			if i := slices.Index(r[:end], ' '); end < len(r) && i > 0 {
				for r[end-1] != ' ' {
					end--
				}
			}
			part := r[:end]
			r = r[end:]
			if n++; n > maxLines {
				left += len(part) + 1
				continue
			}
			b.WriteString("│ " + string(part) + "\n")
		}
	}
	return b.String(), left
}

// ApprovalText is everything the user needs to decide, without relying on any other screen. What
// the app knows goes first; the request, last and marked. chosen is who the user wants for that
// kind of work: Claude may have named another.
func ApprovalText(t Task, login string, usage *limits.Reading, chosen string) string {
	var b strings.Builder
	name := WorkerName(t.Worker)
	first, label, request := "Claude propone una tarea para "+name+".", "Lo que escribió Claude:", t.Title+"\n\n"+t.Prompt
	if t.FromApp {
		first, label, request = "Tarea para "+name+", escrita en la pantalla Tareas. Si no la escribiste vos, elegí No.", "El pedido:", t.Prompt
	}
	fmt.Fprintf(&b, "%s\n\nProyecto: %s\nTipo de trabajo: %s\n", first, t.Repo, kindName(t.Kind))
	if WorkerName(chosen) != name {
		fmt.Fprintf(&b, "ATENCIÓN: en Ajustes elegiste a %s para esto.\n", WorkerName(chosen))
	}
	paid := t.Worker == NanoBanana // it gets the request and nothing else
	if paid {
		b.WriteString("Permiso: agregar una imagen, solo en una copia aparte.\n")
	} else if t.Mode == Write {
		b.WriteString("Permiso: cambiar archivos, solo en una copia aparte.\n")
	} else {
		b.WriteString("Permiso: solo leer.\n")
	}
	if t.Dirty && !paid {
		b.WriteString("La copia sale del último commit: no incluye tus cambios sin guardar en Git.\n")
	}
	if paid {
		fmt.Fprintf(&b, "Se paga con: %s\n\n%s\n", login, imageCost)
	} else {
		fmt.Fprintf(&b, "Sesión de %s: %s\nUso de %s: %s\n", name, login, name, describe(usage))
		fmt.Fprintf(&b, "\nGasta uso de tu cuenta de %s. %s\n", name, risk(t.Worker))
	}
	shown, left := quote(request, dialogLines)
	if left > 0 {
		fmt.Fprintf(&b, "\nATENCIÓN: faltan unos %d caracteres. Leé el pedido completo en la pantalla Tareas antes de aceptar.\n", left)
	}
	b.WriteString("\n" + label + "\n" + shown + "\n¿Empezar?")
	return b.String()
}

func describe(r *limits.Reading) string {
	if r == nil {
		return "sin datos"
	}
	var parts []string
	for _, w := range r.Windows {
		if w.ResetsAt != 0 && w.ResetsAt <= time.Now().Unix() {
			continue // renewed since it was read
		}
		name := "uso"
		switch {
		case w.Minutes > 0 && w.Minutes%1440 == 0:
			name = fmt.Sprintf("%d d", w.Minutes/1440)
		case w.Minutes > 0:
			name = fmt.Sprintf("%d h", w.Minutes/60)
		}
		parts = append(parts, fmt.Sprintf("%.0f %% (%s)", w.UsedPercent, name))
	}
	if len(parts) == 0 {
		return "sin datos"
	}
	return strings.Join(parts, ", ")
}
