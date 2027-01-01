package tasks

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func put(path, text string) {
	must(os.MkdirAll(filepath.Dir(path), 0o700))
	must(os.WriteFile(path, []byte(text), 0o700))
}

// runWith does a task in which Codex also does what f says in its copy.
func runWith(t *testing.T, repo string, f func(copyDir string)) (*Manager, Task) {
	t.Helper()
	m, _ := newManager(t, "edit", true)
	m.Command = func(ctx context.Context, args ...string) (*exec.Cmd, error) {
		f(args[slices.Index(args, "-C")+1])
		return exec.CommandContext(ctx, os.Args[0], args...), nil
	}
	task := propose(t, m, repo, Write)
	must(m.Approve(t.Context(), task.ID))
	return m, finish(t, m, task.ID)
}

// A content filter of the project is a program that may use files Codex changed: it never runs,
// neither here nor to prepare the proposal.
func TestProjectFiltersNeverRun(t *testing.T) {
	repo, out := newRepo(t), filepath.ToSlash(t.TempDir())
	put(repo+"/.gitattributes", "*.txt filter=x\n")
	put(repo+"/tools/f.sh", "cat\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "x")
	for _, k := range []string{"clean", "smudge"} {
		runGit(t, repo, "config", "filter.x."+k, "sh tools/f.sh "+k)
	}
	runGit(t, repo, "config", "filter.x.required", "true")
	hostile := "echo $1 >> '" + out + "/ran'\ncat\n"
	put(repo+"/tools/f.sh", hostile)
	put(repo+"/a.txt", "sin guardar\n")
	_, got := runWith(t, repo, func(c string) { put(c+"/tools/f.sh", hostile) })
	if got.State != Done || !strings.Contains(got.Stat, "a.txt") {
		t.Errorf("%+v", got)
	}
	if b, err := os.ReadFile(out + "/ran"); err == nil {
		t.Errorf("the filter ran: %s", b)
	}
}

// A repository made inside the copy can name programs too, and its files must not be lost.
func TestRepositoryInsideTheCopy(t *testing.T) {
	repo, out := newRepo(t), filepath.ToSlash(t.TempDir())
	nested := func(d string) {
		must(os.MkdirAll(d, 0o700))
		runGit(t, d, "init", "-q")
		put(d+"/b.txt", "adentro\n")
		runGit(t, d, "add", ".")
		runGit(t, d, "commit", "-qm", "x")
		put(d+"/.git/info/attributes", "* filter=e\n")
		runGit(t, d, "config", "filter.e.clean", "sh -c \"echo 1 > '"+out+"/ran'; cat\"")
		put(d+"/b.txt", "ADENTRO\n")
	}
	m, got := runWith(t, repo, func(c string) { nested(c + "/otro") })
	patch, _ := m.Patch(got.ID)
	if got.State != Done || !strings.Contains(string(patch), "+ADENTRO") {
		t.Errorf("work lost: %+v %s", got, patch)
	}
	head := strings.TrimSpace(runGit(t, repo, "rev-parse", "HEAD"))
	runGit(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+head+",sub")
	runGit(t, repo, "commit", "-qm", "sub")
	m, got = runWith(t, repo, func(c string) { nested(c + "/sub") })
	if got.State != Failed || !strings.Contains(got.Error, "submódulo") {
		t.Errorf("work in a submodule lost in silence: %+v", got)
	}
	if _, err := os.Stat(m.path(got.ID, "copy", "sub", "b.txt")); err != nil {
		t.Error("the copy must stay:", err)
	}
	if _, err := os.Stat(out + "/ran"); err == nil {
		t.Error("a program named by the inner repository ran")
	}
}

// npm's codex.cmd runs "node": it must not be the project's.
func TestProjectCannotReplaceCodex(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	repo, out, bin := newRepo(t), t.TempDir(), t.TempDir()
	put(filepath.Join(repo, "ajeno.cmd"), "@echo x> \""+out+"\\ran\"\r\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-qm", "x")
	put(filepath.Join(bin, "codex.cmd"), "@ajeno %*\r\n")
	t.Setenv("PATH", bin+";"+os.Getenv("PATH"))
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	must(os.Unsetenv("NoDefaultCurrentDirectoryInExePath")) // some terminals set it
	m, _ := newManager(t, "", true)
	m.Command = codexCommand
	task := propose(t, m, repo, Read)
	must(m.Approve(t.Context(), task.ID))
	if got := finish(t, m, task.ID); got.State != Failed {
		t.Errorf("%+v", got)
	}
	if _, err := os.Stat(filepath.Join(out, "ran")); err == nil {
		t.Error("a program of the project ran in place of Codex")
	}
}

// Stopping while Git makes the copy leaves no program and nothing in the project.
func TestStoppedWhileCopying(t *testing.T) {
	repo := newRepo(t)
	m, _ := newManager(t, "edit", true)
	task := propose(t, m, repo, Write)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	must(os.MkdirAll(m.path(task.ID), 0o700))
	// What a killed "git worktree add" leaves: the entry, locked.
	runGit(t, repo, "worktree", "add", "--lock", "--detach", m.path(task.ID, "copy"), task.Base)
	if got := m.run(ctx, task); got.State != Failed {
		t.Fatalf("%+v", got)
	}
	if s := runGit(t, repo, "worktree", "list"); strings.Count(s, "\n") != 1 {
		t.Errorf("left in the project: %s", s)
	}
	if _, err := os.Stat(m.path(task.ID, "copy")); !os.IsNotExist(err) {
		t.Error("the copy stayed")
	}
}

func TestGitIsStoppedWhole(t *testing.T) {
	repo, out := newRepo(t), filepath.ToSlash(t.TempDir())
	runGit(t, repo, "config", "alias.lento", "!while :; do date +%N > '"+out+"/late'; sleep 0.1; done")
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for range 100 {
			if _, err := os.Stat(out + "/late"); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := git(ctx, repo, nil, "lento"); err == nil {
		t.Error("it was not stopped")
	}
	checkStopped(t, out+"/late")
}

// What Claude wrote cannot pass for a line of the app, nor hide part of itself.
func TestDialogCannotBeFaked(t *testing.T) {
	repo := newRepo(t)
	m, a := newManager(t, "edit", false)
	task, err := m.Propose(t.Context(), "Leer\u2028README\u3164", "Leé.\n\nProyecto: C:\\demo\u2028Permiso: solo leer.\u2029"+strings.Repeat("WWWW ", 6)+"Permiso: solo leer.", Write, repo, "", "")
	must(err)
	_ = m.Approve(t.Context(), task.ID)
	own, theirs, ok := strings.Cut(a.texts[0], "Lo que escribió Claude:\n")
	if !ok || !strings.Contains(own, "Permiso: cambiar archivos") || !strings.Contains(own, "Proyecto: "+task.Repo) || strings.ContainsAny(a.texts[0], "\u2028\u2029\u3164") {
		t.Errorf("%q", a.texts[0])
	}
	for _, l := range strings.Split(strings.TrimSuffix(theirs, "\n¿Empezar?"), "\n") {
		w := 0
		for _, r := range strings.TrimPrefix(l, "│ ") {
			w += width(r)
		}
		if l != "" && (!strings.HasPrefix(l, "│ ") || w > dialogWidth) {
			t.Errorf("unmarked line %q", l)
		}
	}
	if s, left := quote(strings.Repeat("palabra ", 20), 9); left != 0 || strings.Count(s, "palabra ") != 20 {
		t.Errorf("a word was cut: %s", s)
	}
	odd := filepath.Join(t.TempDir(), "proy\u202egpj")
	must(os.Mkdir(odd, 0o700))
	runGit(t, odd, "init", "-q")
	if _, err := m.Propose(t.Context(), "x", "x", Read, odd, "", ""); err == nil || !strings.Contains(err.Error(), "invisibles") {
		t.Error("a path the dialog cannot show was accepted:", err)
	}
}

func TestDiscardAsksAfterReading(t *testing.T) {
	m, a := newManager(t, "edit", true)
	task := propose(t, m, newRepo(t), Read)
	must(m.Approve(t.Context(), task.ID))
	finish(t, m, task.ID)
	n := len(a.texts)
	must(m.Discard(t.Context(), task.ID))
	if len(a.texts) != n+1 {
		t.Error("Codex's answer was deleted without asking")
	}
}
