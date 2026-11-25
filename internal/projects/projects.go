// Package projects groups sessions by Git repository root (worktrees together) or by directory.
// It runs the local `git` binary; no network, no model.
package projects

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Info describes where a working directory belongs.
type Info struct {
	ProjectID    string `json:"project_id"`
	Root         string `json:"root"`          // repository main root, or the directory itself
	Name         string `json:"name"`          // last path element of Root
	Kind         string `json:"kind"`          // "git" | "dir"
	WorktreeRoot string `json:"worktree_root"` // top level of the checkout the cwd is in
	Branch       string `json:"branch,omitempty"`
	IsWorktree   bool   `json:"is_worktree"` // a linked worktree (not the main checkout)
}

// Resolver caches results per cwd.
type Resolver struct {
	mu    sync.Mutex
	cache map[string]cached
	// Git lets tests inject a fake. It returns stdout of `git -C dir args...`.
	Git func(ctx context.Context, dir string, args ...string) (string, error)
}

type cached struct {
	info Info
	at   time.Time
}

func NewResolver() *Resolver {
	return &Resolver{cache: map[string]cached{}, Git: runGit}
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	// The directory comes from hook payloads (a project Claude worked in). Keep git strictly
	// read-only and non-interactive there: no fsmonitor daemon, no optional index locks, no prompts.
	base := []string{"-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-C", dir}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// Resolve never fails: on any git problem it falls back to grouping by directory.
func (r *Resolver) Resolve(cwd string) Info {
	if cwd == "" {
		return dirInfo("(desconocido)")
	}
	key := normPath(cwd)
	r.mu.Lock()
	if c, ok := r.cache[key]; ok && time.Since(c.at) < 10*time.Minute {
		r.mu.Unlock()
		return c.info
	}
	r.mu.Unlock()

	info := r.resolveGit(cwd)
	r.mu.Lock()
	r.cache[key] = cached{info: info, at: time.Now()}
	r.mu.Unlock()
	return info
}

func (r *Resolver) resolveGit(cwd string) Info {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := r.Git(ctx, cwd, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--abbrev-ref", "HEAD")
	if err != nil {
		return dirInfo(cwd)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n")), "\n")
	if len(lines) < 2 {
		return dirInfo(cwd)
	}
	top := filepath.Clean(strings.TrimSpace(lines[0]))
	common := filepath.Clean(strings.TrimSpace(lines[1]))
	branch := ""
	if len(lines) >= 3 {
		branch = strings.TrimSpace(lines[2])
	}
	root := top
	// For linked worktrees the common dir is <main>/.git; the project is the main checkout.
	if strings.EqualFold(filepath.Base(common), ".git") {
		root = filepath.Dir(common)
	}
	return Info{
		ProjectID:    id(root),
		Root:         root,
		Name:         filepath.Base(root),
		Kind:         "git",
		WorktreeRoot: top,
		Branch:       branch,
		IsWorktree:   normPath(top) != normPath(root),
	}
}

func dirInfo(dir string) Info {
	d := filepath.Clean(dir)
	return Info{ProjectID: id(d), Root: d, Name: filepath.Base(d), Kind: "dir", WorktreeRoot: d}
}

func normPath(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

func id(root string) string {
	h := sha1.Sum([]byte(normPath(root)))
	return hex.EncodeToString(h[:6])
}
