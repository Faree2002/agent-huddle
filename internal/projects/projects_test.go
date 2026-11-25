package projects

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestWorktreesGroupedWithMainRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	repo := filepath.Join(base, "repo with spaces")
	wt := filepath.Join(base, "repo-wt")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "init")
	git(t, repo, "worktree", "add", "-q", wt, "-b", "feature")

	r := NewResolver()
	main := r.Resolve(filepath.Join(repo, "sub"))
	other := r.Resolve(wt)
	if main.Kind != "git" || other.Kind != "git" {
		t.Fatalf("kinds %s %s", main.Kind, other.Kind)
	}
	if main.ProjectID != other.ProjectID || main.Name != "repo with spaces" {
		t.Errorf("not grouped: %+v vs %+v", main, other)
	}
	if main.IsWorktree || !other.IsWorktree || other.Branch != "feature" {
		t.Errorf("worktree flags: main=%+v wt=%+v", main, other)
	}
	plain := r.Resolve(base)
	if plain.Kind != "dir" {
		t.Errorf("non-git dir: %+v", plain)
	}
}
