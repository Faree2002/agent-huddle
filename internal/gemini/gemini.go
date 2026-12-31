// Package gemini runs Google's own program for Gemini, Antigravity CLI, as a worker of the tasks.
// The program is the official one, unmodified: it is downloaded into the data folder, signs in by
// itself and keeps its own session, which nothing here reads.
package gemini

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// The only version that runs: its isolation was measured with this one. The sum is checked after
// the download and again before every task.
const (
	Version = "1.6.7"
	origin  = "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.7-6098544143237120/windows-x64/cli_windows_x64.exe"
	sum     = "f18b9a1d03728bf95d69d9ad133a7588ef48f631b4a7920f25c8e96e7bb10d67"
	size    = 336719392
	model   = "gemini-helium-low" // the one that spends the least of the free quota
)

// UserError is a refusal whose text is meant for the user.
type UserError string

func (e UserError) Error() string { return string(e) }

const (
	errSigned  = UserError("Gemini no tiene la sesión iniciada. Iniciala en Ajustes, Reparto de tareas")
	errMissing = UserError("falta bajar el programa de Google. Activá Gemini en Ajustes, Reparto de tareas")
)

// Tool is the program in one folder. Set the fields before the first call.
type Tool struct {
	Dir    string // everything it needs, so that deleting it leaves nothing
	Huddle string // huddle.exe, which has the guard
	// Open shows a page in the user's browser.
	Open func(url string) error
	// Enabled and Enable read and keep the user's choice.
	Enabled func() bool
	Enable  func(bool) error
	// OnChange runs when Status changes, without the lock.
	OnChange func()

	origin, sum string // other ones in the tests
	size        int64

	mu     sync.Mutex
	status Status
	stop   context.CancelFunc // of the download or the sign-in in progress
	wg     sync.WaitGroup
}

// New returns the tool kept in dir.
func New(dir, huddle string) *Tool {
	return &Tool{Dir: dir, Huddle: huddle, origin: origin, sum: sum, size: size}
}

func (t *Tool) exe() string  { return filepath.Join(t.Dir, "agy.exe") }
func (t *Tool) home() string { return filepath.Join(t.Dir, "home") }

func (t *Tool) installed() bool {
	fi, err := os.Stat(t.exe())
	return err == nil && fi.Mode().IsRegular() && fi.Size() == t.size
}

// verify fails unless the program is exactly the published one.
func (t *Tool) verify(ctx context.Context) error {
	if !t.installed() {
		return errMissing
	}
	f, err := os.Open(t.exe())
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, reader{ctx, f}); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != t.sum {
		return UserError("el programa de Google cambió y no se va a usar: borralo y bajalo de nuevo en Ajustes, Reparto de tareas")
	}
	return nil
}

// reader stops when its context ends.
type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// install downloads the program. progress receives the percentage done.
func (t *Tool) install(ctx context.Context, progress func(int)) error {
	if err := os.MkdirAll(t.Dir, 0o700); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.origin, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("no se pudo bajar el programa de Google: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UserError("Google no entregó el programa (" + resp.Status + ")")
	}
	part := t.exe() + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(part) // gone already when all went well
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h, &meter{total: t.size, tell: progress}), io.LimitReader(resp.Body, t.size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("se cortó la descarga: %w", err)
	}
	if n != t.size || hex.EncodeToString(h.Sum(nil)) != t.sum {
		return UserError("lo que se bajó no es el programa esperado y se borró")
	}
	return os.Rename(part, t.exe())
}

// meter tells every new percentage of what goes through it.
type meter struct {
	total, n int64
	last     int
	tell     func(int)
}

func (m *meter) Write(p []byte) (int, error) {
	m.n += int64(len(p))
	if now := int(min(m.n*100/m.total, 100)); now != m.last {
		m.last = now
		m.tell(now)
	}
	return len(p), nil
}

// kept are the variables the program gets: what Windows and the usual tools need. Any other one
// could hold a key, and what Gemini runs would see it.
var kept = map[string]bool{"SYSTEMROOT": true, "WINDIR": true, "SYSTEMDRIVE": true, "COMSPEC": true, "PATH": true, "PATHEXT": true,
	"OS": true, "NUMBER_OF_PROCESSORS": true, "PROCESSOR_ARCHITECTURE": true, "PROGRAMDATA": true, "PROGRAMFILES": true,
	"PROGRAMFILES(X86)": true, "PROGRAMW6432": true, "COMMONPROGRAMFILES": true, "PSMODULEPATH": true}

// env is the environment of the program: with its own home, so that it neither sees nor changes
// what the user may have from Google, and with tmp for everything temporary.
func (t *Tool) env(tmp string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if !kept[strings.ToUpper(k)] {
			continue
		}
		if strings.EqualFold(k, "PATH") { // the sandbox cannot start the programs of the Store
			v = strings.Join(slices.DeleteFunc(filepath.SplitList(v), func(d string) bool {
				return !filepath.IsAbs(d) || strings.Contains(strings.ToLower(filepath.ToSlash(d))+"/", "/windowsapps/")
			}), string(filepath.ListSeparator))
		}
		out = append(out, k+"="+v)
	}
	home := t.home()
	return append(out, "USERPROFILE="+home, "HOME="+home, "TEMP="+tmp, "TMP="+tmp, "LOCALAPPDATA="+tmp, "APPDATA="+tmp,
		"AGY_CLI_DISABLE_AUTO_UPDATE=1", "ANTIGRAVITY_DISABLE_TELEMETRY=1", "NoDefaultCurrentDirectoryInExePath=1")
}

// command runs the program for something that is not a task.
func (t *Tool) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	if !t.installed() {
		return nil, errMissing
	}
	tmp := filepath.Join(t.Dir, "tmp")
	for _, d := range []string{t.home(), tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	cmd := exec.CommandContext(ctx, t.exe(), args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = t.home(), t.env(tmp), 2*time.Second
	hideWindow(cmd)
	return cmd, nil
}

// Login fails unless the program has a session. Its answer, which names the account, is not kept.
func (t *Tool) Login(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd, err := t.command(ctx, "login", "--status")
	if err != nil {
		return "", err
	}
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		t.mu.Lock()
		idle := t.stop == nil
		if idle {
			t.status = Status{State: SignedOut}
		}
		t.mu.Unlock()
		if idle {
			t.changed()
		}
		return "", errSigned
	}
	if err != nil {
		return "", fmt.Errorf("no se pudo consultar la sesión de Gemini: %w", err)
	}
	return "cuenta de Google", nil
}

// signIn starts the program's own sign-in and opens Google's page in the user's browser. The
// program would open it by itself with its own home, and the browser would start there without the
// user's sessions: with nothing in the PATH it only prints the address.
func (t *Tool) signIn(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd, err := t.command(ctx, "login")
	if err != nil {
		return err
	}
	cmd.Env = append(cmd.Env, "PATH="+t.home())
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	opened := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(r)
		done := false
		for sc.Scan() { // to the end: the program must not wait for a reader
			if u := signInPage(sc.Text()); u != "" && !done {
				done = true
				if err := t.Open(u); err != nil {
					opened <- err
					cancel()
				}
			}
		}
		close(opened)
	}()
	werr := cmd.Wait()
	if err := <-opened; err != nil {
		return fmt.Errorf("no se pudo abrir el navegador: %w", err)
	}
	if ctx.Err() == context.DeadlineExceeded {
		return UserError("pasaron 5 minutos sin que se iniciara la sesión")
	}
	if werr != nil {
		return UserError("no se pudo iniciar la sesión en Google")
	}
	return nil
}

// signInPage returns the address in a line, only when it is Google's sign-in.
func signInPage(line string) string {
	line = strings.TrimSpace(line)
	u, err := url.Parse(line)
	if err != nil || u.Scheme != "https" || u.Host != "accounts.google.com" || u.User != nil {
		return ""
	}
	return u.String()
}

// Limits asks the program how much is left of the plan. It spends nothing.
func (t *Tool) Limits(ctx context.Context) (*limits.Reading, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd, err := t.command(ctx, "usage")
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseUsage(string(out), time.Now())
}

// parseUsage reads lines such as "Gemini Models<TAB>Weekly Limit Remaining<TAB>59%<TAB>date".
func parseUsage(out string, now time.Time) (*limits.Reading, error) {
	r := limits.Reading{ReadAt: now.UnixNano()}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 || f[0] != "Gemini Models" || !strings.HasSuffix(f[1], "Limit Remaining") {
			continue
		}
		left, err := strconv.ParseFloat(strings.TrimSuffix(f[2], "%"), 64)
		if err != nil || !(left >= 0 && left <= 100) {
			continue
		}
		w := limits.Window{UsedPercent: 100 - left}
		if strings.HasPrefix(f[1], "Weekly") {
			w.Minutes = 7 * 24 * 60
		}
		if len(f) > 3 {
			if at, err := time.Parse(time.RFC3339, f[3]); err == nil {
				w.ResetsAt = at.Unix()
			}
		}
		r.Windows = append(r.Windows, w)
	}
	if len(r.Windows) == 0 {
		return nil, errors.New("Gemini no informó su límite de uso")
	}
	return &r, nil
}

// settings are the rules of a task. Commands run in the program's sandbox; its other tools, which
// do not go through it, are refused here and again by the guard.
const settings = `{"enableTerminalSandbox":true,"toolPermission":"proceed-in-sandbox","permissions":{"deny":[` +
	`"read_file(*)","write_file(*)","read_url(*)","execute_url(*)","download_url(*)","mcp(*)"]}}`

// Command builds the process of a task. Prepare must have run first.
func (t *Tool) Command(ctx context.Context, copyDir, tmp, prompt string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, t.exe(), "-p", prompt, "--settings", settings, "--sandbox", "--no-server",
		"--model", model, "--output-format", "stream-json", "--disable-slash-commands")
	cmd.Dir, cmd.Env = copyDir, t.env(tmp)
	return cmd
}
