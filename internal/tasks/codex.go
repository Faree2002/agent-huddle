package tasks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func codexCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	exe, err := exec.LookPath("codex")
	if err != nil {
		return nil, UserError("no se encontró el programa codex en esta PC")
	}
	return exec.CommandContext(ctx, exe, args...), nil
}

// CodexLogin says how the installed Codex is signed in, without reading its credentials.
func CodexLogin(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd, err := codexCommand(ctx, "login", "status")
	if err != nil {
		return "", err
	}
	cmd.Dir, cmd.Env = os.TempDir(), codexEnv(os.Environ())
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", UserError("Codex no tiene la sesión iniciada. Abrí una terminal y ejecutá: codex login")
	}
	// The output may show part of a key: only the kind is kept.
	if strings.Contains(string(out), "ChatGPT") {
		return "cuenta de ChatGPT", nil
	}
	if strings.Contains(strings.ToLower(string(out)), "api key") {
		return "clave de API (se cobra por uso)", nil
	}
	return "iniciada", nil
}

// codexEnv is the environment for Codex. Without API keys: the task uses the session the user
// started in Codex, never another way of paying. Without the Store's folders: Codex's sandbox cannot
// start the programs in it, and with its PowerShell first every command fails. Windows must not look
// for programs in the current folder either, which would be the project's.
func codexEnv(env []string) []string {
	out := without(env, func(k string) bool {
		return k == "OPENAI_API_KEY" || k == "CODEX_API_KEY" || k == EnvMarker || k == "NODEFAULTCURRENTDIRECTORYINEXEPATH" || strings.HasPrefix(k, "GIT_")
	})
	for i, kv := range out {
		if k, v, _ := strings.Cut(kv, "="); strings.EqualFold(k, "PATH") {
			var dirs []string
			for _, d := range filepath.SplitList(v) {
				if filepath.IsAbs(d) && !strings.Contains(strings.ToLower(filepath.ToSlash(d))+"/", "/windowsapps/") {
					dirs = append(dirs, d)
				}
			}
			out[i] = k + "=" + strings.Join(dirs, string(filepath.ListSeparator))
		}
	}
	return append(out, EnvMarker+"=1", "NoDefaultCurrentDirectoryInExePath=1")
}

// tmpName is the task's temporary folder. It is inside the copy because Codex's sandbox on Windows
// may refuse to work with a second writable folder; its own .gitignore keeps it out of the changes.
const tmpName = ".agent-huddle-tmp"

// codexArgs never skips Codex's sandbox. Each option closes a gap seen with Codex 0.154: without
// windows.sandbox every command is refused, and by default the shared temporary folder is writable
// and the commands see all the environment variables. Unless the copy is marked as untrusted, Codex
// writes in the user's settings that the project is trusted, and later runs the programs it names.
func codexArgs(mode, copyDir string) ([]string, error) {
	tmp := filepath.Join(copyDir, tmpName)
	if strings.ContainsAny(tmp, "'\r\n&|<>^%\"") { // it goes in TOML literal strings, maybe through cmd.exe
		return nil, UserError("Codex no puede usar la carpeta de datos de Agent Huddle: su ruta tiene un apóstrofo, & o %")
	}
	sandbox := "read-only"
	if mode == Write {
		sandbox = "workspace-write"
	}
	args := []string{"exec", "--json", "--color", "never", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--sandbox", sandbox, "-C", copyDir}
	for _, c := range []string{
		"projects={'" + copyDir + "'={trust_level='untrusted'},'" + strings.ToLower(copyDir) + "'={trust_level='untrusted'}}",
		"approval_policy=never",
		"windows.sandbox=unelevated",
		"web_search=disabled",
		"sandbox_workspace_write.network_access=false",
		"sandbox_workspace_write.exclude_tmpdir_env_var=true",
		"sandbox_workspace_write.exclude_slash_tmp=true",
		"sandbox_workspace_write.writable_roots=[]",
		"shell_environment_policy.inherit=core",
		"shell_environment_policy.set={TEMP='" + tmp + "',TMP='" + tmp + "'," + EnvMarker + "='1'}",
	} {
		args = append(args, "-c", c)
	}
	return append(args, "-"), nil // the request goes through the input, not the command line
}

// run does an approved task and returns it with its outcome.
func (m *Manager) run(ctx context.Context, t Task) Task {
	fail := func(err error) Task {
		t.State, t.Error = Failed, clip(clean(err.Error(), true), 600)
		return t
	}
	if err := os.MkdirAll(m.path(t.ID), 0o700); err != nil {
		return fail(err)
	}
	// The real path, without short names or links: with any other one Codex's sandbox runs nothing.
	home, err := filepath.EvalSymlinks(m.path(t.ID))
	if err != nil {
		return fail(err)
	}
	copyDir := filepath.Join(home, "copy")
	var args []string
	if WorkerName(t.Worker) == WorkerName(Codex) {
		if args, err = codexArgs(t.Mode, copyDir); err != nil {
			return fail(err)
		}
	}
	// Also after a failure or a stop: what was done must be visible. With its own time limit.
	later := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	}
	if t.GitDir, err = addCopy(ctx, t.Repo, copyDir, t.Base); err != nil {
		after, stop := later()
		defer stop()
		return fail(errors.Join(err, m.removeCopy(after, t)))
	}
	tmp := filepath.Join(copyDir, tmpName)
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".gitignore"), []byte("*\n"), 0o600); err != nil {
		return fail(err)
	}
	var runErr error
	switch t.Worker {
	case Gemini:
		if runErr, err = m.runGemini(ctx, home, copyDir, tmp, &t); err != nil { // the copy is not as the project had it
			return fail(errors.Join(runErr, err, restoreGitFile(copyDir, t.GitDir)))
		}
	case NanoBanana:
		runErr = m.runImage(ctx, copyDir, &t)
	default:
		cmd, err := m.Command(ctx, args...)
		if err != nil {
			return fail(err)
		}
		cmd.Dir, cmd.Env = home, codexEnv(os.Environ())
		cmd.Stdin = strings.NewReader(workPrompt(t))
		runErr = m.runCodex(cmd, &t)
	}
	after, stop := later()
	defer stop()
	if t.Mode == Write {
		patch := m.path(t.ID, "changes.patch")
		_ = os.RemoveAll(tmp)
		stat, err := collect(after, t, copyDir, m.path(t.ID), patch)
		if err != nil { // the copy is the only place left with the work
			return fail(errors.Join(runErr, err, restoreGitFile(copyDir, t.GitDir)))
		}
		if stat != "" {
			t.Stat, t.Patch = clip(stat, 4000), patch
		}
	}
	if err := m.removeCopy(after, t); err != nil {
		return fail(errors.Join(runErr, err))
	}
	if runErr != nil {
		return fail(runErr)
	}
	if t.Kind == Image && t.Patch == "" && t.Image == "" {
		return fail(UserError(WorkerName(t.Worker) + " terminó sin dejar ninguna imagen en la copia. Puede que su versión o su cuenta no permitan generarlas: leé su respuesta."))
	}
	t.State = Done
	return t
}

func (m *Manager) runCodex(cmd *exec.Cmd, t *Task) error {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	errTail := &tail{max: 2000}
	cmd.Stderr = errTail
	cmd.WaitDelay = 5 * time.Second
	end, err := startTree(cmd)
	if err != nil {
		return err
	}
	res := readEvents(out)
	werr := cmd.Wait()
	end() // nothing it started may outlive it
	t.Summary, t.Usage = clip(clean(res.last, true), maxSummary), res.usage
	// Codex says "done" even when its sandbox let no command run; it only logs the reason.
	// It often tries again another way: a command that worked later means it got past it.
	t.Blocked = errTail.blockedAt.After(res.ranAt)
	switch {
	case res.completed: // how it exits afterwards does not matter
		return nil
	case res.failure != "":
		return errors.New("Codex informó un error: " + res.failure)
	case werr != nil:
		return errors.New("Codex terminó con un error: " + strings.TrimSpace(errTail.String()))
	}
	return errors.New("la tarea quedó sin completar: Codex terminó antes")
}

type outcome struct {
	last, failure string
	usage         *Usage
	completed     bool
	ranAt         time.Time // when the last command that worked ended
}

// readEvents reads the JSON lines of `codex exec --json`. Unknown ones are skipped.
func readEvents(r io.Reader) outcome {
	var o outcome
	rd := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := readLine(rd, 8<<20)
		var e struct {
			Type string `json:"type"`
			Item struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				ExitCode *int   `json:"exit_code"`
			} `json:"item"`
			Usage *Usage `json:"usage"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &e) == nil {
			switch e.Type {
			case "item.completed":
				switch {
				case e.Item.Type == "agent_message":
					o.last = e.Item.Text
				case e.Item.Type == "command_execution" && e.Item.ExitCode != nil && *e.Item.ExitCode == 0:
					o.ranAt = time.Now()
				}
			case "turn.completed":
				o.completed, o.usage = true, e.Usage
				return o // a program it left open must not hold the task
			case "turn.failed":
				if o.failure = e.Error.Message; o.failure == "" {
					o.failure = "sin detalle"
				}
				return o
			}
		}
		if err != nil {
			return o
		}
	}
}

// readLine returns the next line; one longer than limit is read to its end and dropped.
func readLine(rd *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		part, err := rd.ReadSlice('\n')
		if len(line)+len(part) <= limit {
			line = append(line, part...)
		} else {
			line, limit = nil, -1
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// tail keeps the end of what is written to it.
type tail struct {
	max       int
	b         []byte
	blockedAt time.Time // when Codex last failed to start a command
}

func (t *tail) Write(p []byte) (int, error) {
	const failed = "exec_command failed: CreateProcess"
	// Only what is new, plus the end of the previous write in case the text came in two parts.
	if bytes.Contains(append(t.b[max(0, len(t.b)-len(failed)+1):len(t.b):len(t.b)], p...), []byte(failed)) {
		t.blockedAt = time.Now()
	}
	t.b = append(t.b, p...)
	if n := len(t.b) - t.max; n > 0 {
		t.b = append([]byte(nil), t.b[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.ToValidUTF8(string(t.b), "") }
