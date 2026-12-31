package tasks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const maxPatch = 20 << 20

// git runs Git without the project's hooks or its file system monitor, which are programs.
func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + filepath.Join(os.TempDir(), "agent-huddle-no-hooks", "none")}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(without(os.Environ(), func(k string) bool { return strings.HasPrefix(k, "GIT_") }),
		append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}, env...)...)
	cmd.WaitDelay = 2 * time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	end, err := startTree(cmd) // stopped whole, with any program Git starts
	if err == nil {
		err = cmd.Wait()
		end()
	}
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New("git " + args[0] + ": " + clip(msg, 400))
	}
	return out.String(), nil
}

// noPrograms is the environment that turns off the content filters set up in the project or by the
// user (Git LFS, for example): they are programs, and could take code from the files Codex changed.
// The copy then holds the files as Git stores them.
func noPrograms(ctx context.Context, dir string, opts ...string) ([]string, error) {
	list, err := git(ctx, dir, nil, append(opts, "config", "--list", "--name-only", "-z")...)
	if err != nil {
		return nil, err
	}
	conf := [][2]string{{"submodule.recurse", "false"}}
	seen := map[string]bool{}
	for _, k := range strings.Split(list, "\x00") {
		i := strings.LastIndex(k, ".")
		if !strings.HasPrefix(k, "filter.") || i < len("filter.") || seen[k[:i]] {
			continue
		}
		seen[k[:i]] = true
		conf = append(conf, [2]string{k[:i] + ".clean", ""}, [2]string{k[:i] + ".smudge", ""},
			[2]string{k[:i] + ".process", ""}, [2]string{k[:i] + ".required", "false"})
	}
	env := []string{fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(conf))}
	for i, c := range conf {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, c[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, c[1]))
	}
	return env, nil
}

// without returns env minus the variables whose name (in capitals) matches.
func without(env []string, drop func(string) bool) []string {
	var out []string
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); !drop(strings.ToUpper(k)) {
			out = append(out, kv)
		}
	}
	return out
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func inspect(ctx context.Context, dir string) (repo, base string, dirty bool, err error) {
	top, err := git(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", false, UserError("la carpeta no es un proyecto de Git: " + clean(dir, false))
	}
	repo = filepath.FromSlash(strings.TrimSpace(top))
	if clean(repo, false) != repo { // the dialog could not show it as it is
		return "", "", false, UserError("la ruta del proyecto tiene caracteres invisibles o especiales")
	}
	head, err := git(ctx, repo, nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", "", false, UserError("el proyecto todavía no tiene ningún commit")
	}
	env, err := noPrograms(ctx, repo)
	if err != nil {
		return "", "", false, err
	}
	st, err := git(ctx, repo, env, "status", "--porcelain", "--ignore-submodules=all")
	return repo, strings.TrimSpace(head), st != "", err
}

// addCopy makes the copy where Codex works and returns its Git folder.
func addCopy(ctx context.Context, repo, copyDir, base string) (string, error) {
	env, err := noPrograms(ctx, repo)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, repo, env, "worktree", "add", "--detach", copyDir, base); err != nil {
		return "", err
	}
	dir, err := git(ctx, copyDir, nil, "rev-parse", "--absolute-git-dir")
	return filepath.FromSlash(strings.TrimSpace(dir)), err
}

// collect writes the changes in the copy to patch and returns their summary. The copy is not
// trusted: Codex may have replaced its .git, linked to other folders or added Git attributes. So
// Git gets the folder noted before Codex ran, links that lead out and other repositories' .git are
// removed first, the attributes are those of the base commit and no filter runs. New objects do not go into the user's project.
func collect(ctx context.Context, t Task, copyDir, work, patch string) (string, error) {
	if err := tidy(copyDir); err != nil {
		return "", err
	}
	common, err := git(ctx, t.Repo, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	objects := filepath.Join(work, "objects")
	if err := os.MkdirAll(objects, 0o700); err != nil {
		return "", err
	}
	opts := []string{"--git-dir=" + t.GitDir, "--work-tree=" + copyDir}
	env, err := noPrograms(ctx, copyDir, opts...)
	if err != nil {
		return "", err
	}
	env = append(env, "GIT_INDEX_FILE="+filepath.Join(work, "index"), "GIT_OBJECT_DIRECTORY="+objects,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(strings.TrimSpace(common), "objects"), "GIT_ATTR_SOURCE="+t.Base)
	run := func(args ...string) (string, error) {
		return git(ctx, copyDir, env, append(slices.Clone(opts), args...)...)
	}
	if _, err := run("read-tree", t.Base); err != nil {
		return "", err
	}
	if _, err := run("add", "-A", "--", "."); err != nil {
		return "", err
	}
	if err := checkSubmodules(run, copyDir); err != nil {
		return "", err
	}
	diff := []string{"diff", "--cached", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames"}
	if _, err := run(append(diff, "--binary", "--output="+patch, t.Base)...); err != nil {
		return "", err
	}
	fi, err := os.Stat(patch)
	if err != nil {
		return "", err
	}
	if fi.Size() == 0 || fi.Size() > maxPatch {
		if err := os.Remove(patch); err != nil || fi.Size() == 0 {
			return "", err
		}
		return "", errors.New("los cambios pasan de 20 MB: revisalos en la copia")
	}
	return run(append(diff, "--stat=100", t.Base)...)
}

// checkSubmodules refuses to lose work: Git does not compare what is inside a submodule's folder,
// which is empty in a new copy.
func checkSubmodules(run func(...string) (string, error), copyDir string) error {
	list, err := run("ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	for _, l := range strings.Split(list, "\x00") {
		if _, name, ok := strings.Cut(l, "\t"); ok && strings.HasPrefix(l, "160000 ") {
			if ents, _ := os.ReadDir(filepath.Join(copyDir, filepath.FromSlash(name))); len(ents) > 0 {
				return errors.New("hay archivos nuevos dentro de un submódulo: revisalos en la copia")
			}
		}
	}
	return nil
}

// tidy deletes the links to folders (junctions included) in the copy, so that Git does not read
// what they point to, and the .git of any repository made inside it, whose settings can name
// programs: its files count as the copy's. WalkDir does not follow links.
func tidy(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") && filepath.Dir(p) != root {
			if err := os.RemoveAll(p); err != nil || !d.IsDir() {
				return err
			}
			return fs.SkipDir
		}
		if d.Type()&(fs.ModeIrregular|fs.ModeSymlink) == 0 {
			return nil
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return nil // a link to a file: Git stores the link, not the content
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil // Git stores it as a link too
		}
		return os.Remove(p)
	})
}

// restoreGitFile puts back the copy's .git, in case Codex replaced it: opening that folder with Git
// or an editor must not run what it left there.
func restoreGitFile(copyDir, gitDir string) error {
	p := filepath.Join(copyDir, ".git")
	if err := os.RemoveAll(p); err != nil {
		return err
	}
	return os.WriteFile(p, []byte("gitdir: "+filepath.ToSlash(gitDir)+"\n"), 0o600)
}
