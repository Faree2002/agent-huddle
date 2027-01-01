package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/limits"
)

// The test program doubles as Codex: HUDDLE_FAKE_CODEX says what it does in its folder.
func TestMain(m *testing.M) {
	if kind := os.Getenv("HUDDLE_FAKE_CODEX"); kind != "" {
		if i := slices.Index(os.Args, "-C"); i > 0 {
			must(os.Chdir(os.Args[i+1]))
		}
		fakeCodex(kind)
		os.Exit(0)
	}
	if kind := os.Getenv("HUDDLE_FAKE_GEMINI"); kind != "" {
		fakeGemini(kind)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func fakeCodex(kind string) {
	in, _ := io.ReadAll(os.Stdin)
	outside := os.Getenv("HUDDLE_FAKE_OUTSIDE")
	switch kind {
	case "edit":
		must(os.WriteFile("a.txt", []byte("cambiado\n"), 0o600))
		must(os.WriteFile("nuevo.txt", []byte("nuevo\n"), 0o600))
		must(os.WriteFile(tmpName+"/basura", []byte("x"), 0o600))
		fmt.Fprintln(os.Stderr, "error=exec_command failed: CreateProcess { ... }")
	case "retries":
		fmt.Fprint(os.Stderr, "error=exec_command failed: Create")
		fmt.Fprintln(os.Stderr, "Process { ... }")
		time.Sleep(300 * time.Millisecond) // two streams: keep the real order
		fmt.Println(`{"type":"item.completed","item":{"type":"command_execution","command":"dir","exit_code":0,"status":"completed"}}`)
	case "evil":
		// What the real Codex could do inside its sandbox: replace .git, link out, hide the diff.
		must(os.Remove(".git"))
		must(os.MkdirAll(".git", 0o700))
		must(os.WriteFile(".git/config", []byte("[core]\n\tfsmonitor = touch "+filepath.ToSlash(outside)+"/ejecutado\n"), 0o600))
		must(os.WriteFile(".gitattributes", []byte("* -diff\n"), 0o600))
		must(os.WriteFile("a.txt", []byte("cambiado\n"), 0o600))
		if runtime.GOOS == "windows" {
			must(exec.Command("cmd", "/c", "mklink", "/J", "salida", outside).Run())
		}
	case "hang", "leaves-child":
		c := exec.Command(os.Args[0])
		c.Env = append(os.Environ(), "HUDDLE_FAKE_CODEX=child")
		c.Stdout = os.Stdout
		must(c.Start())
		if kind == "hang" {
			time.Sleep(time.Minute)
		}
	case "child":
		for range 600 {
			must(os.WriteFile(filepath.Join(outside, "late"), []byte(time.Now().String()), 0o600))
			time.Sleep(100 * time.Millisecond)
		}
	case "fail":
		fmt.Println(`{"type":"turn.failed","error":{"message":"sin cupo"}}`)
		os.Exit(1)
	}
	fmt.Println("no es json")
	fmt.Printf(`{"type":"item.completed","item":{"type":"agent_message","text":"pedido de %d letras, marca %s, clave [%s]"}}`+"\n",
		len(in), os.Getenv(EnvMarker), os.Getenv("OPENAI_API_KEY"))
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":3,"reasoning_output_tokens":1}}`)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t.Context(), dir, nil, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	must(os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hola\n"), 0o600))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "uno")
	return dir
}

type asked struct{ texts []string }

func newManager(t *testing.T, kind string, answer bool) (*Manager, *asked) {
	t.Helper()
	t.Setenv("HUDDLE_FAKE_CODEX", kind)
	t.Setenv("HUDDLE_FAKE_OUTSIDE", t.TempDir())
	m, err := Open(filepath.Join(t.TempDir(), "tasks"))
	must(err)
	a := &asked{}
	m.Confirm = func(_, text string) bool { a.texts = append(a.texts, text); return answer }
	m.Login = func(context.Context) (string, error) { return "cuenta de ChatGPT", nil }
	m.Limits = func(context.Context) (*limits.Reading, error) { return nil, limits.ErrNoLimits }
	m.Command = func(ctx context.Context, args ...string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, os.Args[0], args...), nil
	}
	t.Cleanup(m.Close)
	return m, a
}

func propose(t *testing.T, m *Manager, repo, mode string) Task {
	t.Helper()
	task, err := m.Propose(t.Context(), "Título", "Hacé algo", mode, repo, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func finish(t *testing.T, m *Manager, id string) Task {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		m.mu.Lock()
		busy := m.running == id
		m.mu.Unlock()
		if task, _ := m.Get(id); task.Closed() && !busy {
			return task
		}
	}
	t.Fatal("the task did not finish")
	return Task{}
}

func TestApprovedTaskRunsInACopy(t *testing.T) {
	repo := newRepo(t)
	t.Setenv("OPENAI_API_KEY", "secreta")
	m, a := newManager(t, "edit", true)
	task := propose(t, m, repo, Write)
	if task.State != Pending || len(a.texts) != 0 {
		t.Fatalf("a proposal must only wait: %+v %v", task, a.texts)
	}
	if err := m.Approve(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	got := finish(t, m, task.ID)
	if got.State != Done || got.Usage == nil || got.Usage.Input != 10 || got.Summary != "pedido de 10 letras, marca 1, clave []" {
		t.Fatalf("%+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "a.txt")); string(b) != "hola\n" {
		t.Fatalf("the project changed: %q", b)
	}
	if s := runGit(t, repo, "status", "--porcelain"); s != "" {
		t.Fatalf("the project changed: %s", s)
	}
	if s := runGit(t, repo, "worktree", "list"); strings.Count(s, "\n") != 1 {
		t.Fatalf("the copy is still registered: %s", s)
	}
	patch, err := m.Patch(task.ID)
	if err != nil || !strings.Contains(string(patch), "+cambiado") || !strings.Contains(string(patch), "nuevo.txt") || strings.Contains(string(patch), "basura") || !got.Blocked {
		t.Fatalf("%v %s", err, patch)
	}
	runGit(t, repo, "apply", got.Patch) // what the user would do
	if b, _ := os.ReadFile(filepath.Join(repo, "nuevo.txt")); strings.TrimSpace(string(b)) != "nuevo" {
		t.Fatalf("%q", b)
	}
	if err := m.Approve(t.Context(), task.ID); !errors.Is(err, ErrState) {
		t.Fatalf("it must not run twice: %v", err)
	}
}

// A command that failed to start and then worked another way is not worth a warning.
func TestBlockedCommandThatWorkedLater(t *testing.T) {
	m, _ := newManager(t, "retries", true)
	task := propose(t, m, newRepo(t), Write)
	if err := m.Approve(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if got := finish(t, m, task.ID); got.State != Done || got.Blocked {
		t.Fatalf("%+v", got)
	}
}

func TestNothingRunsWithoutYes(t *testing.T) {
	repo := newRepo(t)
	m, a := newManager(t, "edit", false)
	m.Command = func(context.Context, ...string) (*exec.Cmd, error) {
		t.Error("Codex ran")
		return nil, errors.New("no")
	}
	task := propose(t, m, repo, Write)
	if err := m.Approve(t.Context(), task.ID); !errors.Is(err, ErrDeclined) || len(a.texts) != 1 {
		t.Fatal(err, a.texts)
	}
	m.Login = func(context.Context) (string, error) { return "", UserError("sin sesión") }
	if err := m.Approve(t.Context(), task.ID); err == nil || len(a.texts) != 1 {
		t.Fatal("signed out: must refuse without asking", err)
	}
	m.Login = func(context.Context) (string, error) { return "x", nil }
	m.Limits = func(context.Context) (*limits.Reading, error) {
		return &limits.Reading{Windows: []limits.Window{{Minutes: 300, UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour).Unix()}}}, nil
	}
	if err := m.Approve(t.Context(), task.ID); err == nil || len(a.texts) != 1 {
		t.Fatal("over the limit: must refuse without asking", err)
	}
	m.Confirm = nil
	if err := m.Approve(t.Context(), task.ID); err == nil {
		t.Fatal("approved without a dialog")
	}
	if got, _ := m.Get(task.ID); got.State != Pending {
		t.Fatalf("the task must keep waiting: %+v", got)
	}
}

func TestCopyCannotFoolTheReview(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, "evil", true)
	outside := os.Getenv("HUDDLE_FAKE_OUTSIDE")
	must(os.WriteFile(filepath.Join(outside, "privado.txt"), []byte("privado\n"), 0o600))
	task := propose(t, m, repo, Write)
	must(m.Approve(t.Context(), task.ID))
	got := finish(t, m, task.ID)
	patch, err := m.Patch(task.ID)
	if got.State != Done || err != nil {
		t.Fatalf("%+v %v", got, err)
	}
	if !strings.Contains(string(patch), "+cambiado") {
		t.Errorf("the change was hidden: %s", patch)
	}
	if strings.Contains(string(patch), "privado") {
		t.Errorf("the patch has files from outside: %s", patch)
	}
	if _, err := os.Stat(filepath.Join(outside, "ejecutado")); err == nil {
		t.Error("a program left in the copy ran")
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "privado.txt")); string(b) != "privado\n" {
		t.Error("deleting the copy followed a link")
	}
}

func TestCancelStopsEverything(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, "hang", true)
	late := filepath.Join(os.Getenv("HUDDLE_FAKE_OUTSIDE"), "late")
	task := propose(t, m, repo, Write)
	must(m.Approve(t.Context(), task.ID))
	other := propose(t, m, repo, Read)
	if err := m.Approve(t.Context(), other.ID); !errors.Is(err, ErrBusy) {
		t.Errorf("two tasks at a time: %v", err)
	}
	waitFor(t, late)
	must(m.Cancel(task.ID))
	if got := finish(t, m, task.ID); got.State != Cancelled {
		t.Fatalf("%+v", got)
	}
	checkStopped(t, late)
}

func waitFor(t *testing.T, path string) {
	t.Helper()
	for range 500 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("it did not start")
}

// checkStopped fails when the program Codex left behind still writes.
func checkStopped(t *testing.T, late string) {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	a, _ := os.ReadFile(late)
	time.Sleep(500 * time.Millisecond)
	if b, _ := os.ReadFile(late); string(a) != string(b) {
		t.Error("a program started by the task is still running")
	}
}

func TestTimeoutFailureAndLeftovers(t *testing.T) {
	repo := newRepo(t)
	t.Run("timeout", func(t *testing.T) {
		m, _ := newManager(t, "hang", true)
		m.Timeout = 2 * time.Second
		task := propose(t, m, repo, Read)
		must(m.Approve(t.Context(), task.ID))
		if got := finish(t, m, task.ID); got.State != Failed || !strings.Contains(got.Error, "máximo") {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("failure", func(t *testing.T) {
		m, _ := newManager(t, "fail", true)
		task := propose(t, m, repo, Read)
		must(m.Approve(t.Context(), task.ID))
		if got := finish(t, m, task.ID); got.State != Failed || !strings.Contains(got.Error, "sin cupo") {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("leaves a program open", func(t *testing.T) {
		m, _ := newManager(t, "leaves-child", true)
		late := filepath.Join(os.Getenv("HUDDLE_FAKE_OUTSIDE"), "late")
		task := propose(t, m, repo, Read)
		must(m.Approve(t.Context(), task.ID))
		if got := finish(t, m, task.ID); got.State != Done {
			t.Fatalf("%+v", got)
		}
		checkStopped(t, late)
	})
}

func TestReopenInterruptsAndDiscardAsks(t *testing.T) {
	repo := newRepo(t)
	m, a := newManager(t, "edit", true)
	task := propose(t, m, repo, Write)
	must(m.Approve(t.Context(), task.ID))
	finish(t, m, task.ID)
	waiting := propose(t, m, repo, Read)

	m.mu.Lock()
	cut := *m.tasks[waiting.ID]
	cut.State = Running
	must(m.save(&cut)) // as if the PC had been turned off
	m.mu.Unlock()
	again, err := Open(m.dir)
	must(err)
	if got, _ := again.Get(waiting.ID); got.State != Interrupted {
		t.Fatalf("%+v", got)
	}
	again.Prune(t.Context(), time.Now().Add(time.Hour))
	if l := again.List(); len(l) != 1 || l[0].ID != task.ID {
		t.Fatalf("Prune must keep the changes nobody discarded: %+v", l)
	}
	if err := again.Discard(t.Context(), task.ID); err == nil {
		t.Fatal("changes deleted without asking")
	}
	again.Confirm = m.Confirm
	before := len(a.texts)
	must(again.Discard(t.Context(), task.ID))
	if len(a.texts) != before+1 || len(again.List()) != 0 {
		t.Fatal(a.texts, again.List())
	}
	if _, err := os.Stat(m.path(task.ID)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestProposeRefusals(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, "edit", true)
	for name, c := range map[string][4]string{
		"no title": {"", "x", Read, repo}, "no request": {"x", " \n", Read, repo}, "mode": {"x", "x", "danger", repo},
		"relative": {"x", "x", Read, "."}, "not a project": {"x", "x", Read, t.TempDir()},
		"long": {"x", strings.Repeat("ñ", maxPrompt+1), Read, repo},
	} {
		if _, err := m.Propose(t.Context(), c[0], c[1], c[2], c[3], "", ""); err == nil {
			t.Error(name)
		}
	}
	got, err := m.Propose(t.Context(), "a\u202eb", "uno\r\ndos\u200b", Read, repo, "", "")
	if err != nil || got.Title != "ab" || got.Prompt != "uno\ndos" {
		t.Errorf("%+v %v", got, err)
	}
	for range maxPending - 1 {
		propose(t, m, repo, Read)
	}
	if _, err := m.Propose(t.Context(), "x", "x", Read, repo, "", ""); err == nil {
		t.Error("no cap on the waiting tasks")
	}
}

func TestApprovalText(t *testing.T) {
	long := Task{Title: "T", Prompt: strings.Repeat("a\n", 40) + strings.Repeat("b", 3000), Mode: Write, Dirty: true, Repo: "C:\\p"}
	s := ApprovalText(long, "cuenta de ChatGPT", nil, Codex)
	for _, want := range []string{"ATENCIÓN: faltan", "sin datos", "cambios sin guardar", "usar la red", "C:\\p"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %s", want, s)
		}
	}
	short := ApprovalText(Task{Prompt: "todo a la vista", Mode: Read}, "x", &limits.Reading{Windows: []limits.Window{{Minutes: 300, UsedPercent: 42}}}, Codex)
	if strings.Contains(short, "ATENCIÓN") || !strings.Contains(short, "42 % (5 h)") || !strings.Contains(short, "solo leer") {
		t.Error(short)
	}
}

func TestCodexArgsKeepTheSandbox(t *testing.T) {
	for mode, want := range map[string]string{Read: "--sandbox read-only", Write: "--sandbox workspace-write"} {
		args, err := codexArgs(mode, "/c")
		s := strings.Join(args, " ")
		if err != nil || !strings.Contains(s, want) || strings.Contains(s, "danger") || strings.Contains(s, "bypass") {
			t.Error(s, err)
		}
		for _, need := range []string{"--ignore-user-config", "--ignore-rules", "projects={'/c'={trust_level='untrusted'}", "approval_policy=never", "inherit=core", "exclude_tmpdir_env_var=true"} {
			if !strings.Contains(s, need) {
				t.Errorf("missing %s", need)
			}
		}
	}
	if _, err := codexArgs(Write, "/o'brien"); err == nil {
		t.Error("a path that breaks the configuration was accepted")
	}
	if _, err := codexArgs(Write, "/a&b"); err == nil {
		t.Error("a path that cmd.exe would cut was accepted")
	}
	sep := string(filepath.ListSeparator)
	d := t.TempDir()
	path := codexEnv([]string{"Path=" + strings.Join([]string{d, d + "/Microsoft/WindowsApps", d + "/WindowsApps/Microsoft.PowerShell_1", ".", d + "/git"}, sep)})
	if path[0] != "Path="+d+sep+d+"/git" {
		t.Error(path)
	}
	env := strings.Join(codexEnv([]string{"CODEX_API_KEY=k", "GIT_DIR=x", "CODEX_HOME=h"}), " ")
	if env != "CODEX_HOME=h "+EnvMarker+"=1 NoDefaultCurrentDirectoryInExePath=1" {
		t.Error(env)
	}
}

func used(pct float64) func(context.Context) (*limits.Reading, error) {
	return func(context.Context) (*limits.Reading, error) {
		return &limits.Reading{Windows: []limits.Window{{Minutes: 300, UsedPercent: pct}}}, nil
	}
}

// A reading from before the reset says nothing about today.
func TestRenewedLimitIsIgnored(t *testing.T) {
	now := time.Now()
	old := &limits.Reading{Reached: true, Windows: []limits.Window{{Minutes: 300, UsedPercent: 100, ResetsAt: now.Unix() - 1}}}
	if exhausted(old, now) || describe(old) != "sin datos" {
		t.Errorf("%v %s", exhausted(old, now), describe(old))
	}
}
