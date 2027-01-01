package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/hookcli"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/providers/codex"
	"github.com/Faree2002/agent-huddle/internal/providers/copilot"
	"github.com/Faree2002/agent-huddle/internal/providers/gemini"
)

// Target is a provider whose hooks Agent Huddle can register: where its hooks file is, which
// events are observed and how one entry is written.
type Target struct {
	Provider string
	Name     string
	Events   []string
	Path     func() (string, error)
	entry    func(exe, event string) (map[string]any, error)
	ownFile  bool // the hooks file holds nothing but Huddle's hooks
}

// Claude is the Claude Code target.
var Claude = Target{
	Provider: claudecode.ID, Name: "Claude Code", Events: claudecode.HookEvents,
	Path:  func() (string, error) { return fileIn(config.ClaudeDir, "settings.json") },
	entry: func(exe, _ string) (map[string]any, error) { return entry(exe, claudecode.ID), nil },
}

// Codex is the OpenAI Codex target. It is opt-in: nothing registers it unless the user asks.
var Codex = Target{
	Provider: codex.ID, Name: "Codex", Events: codex.HookEvents,
	Path:  func() (string, error) { return fileIn(config.CodexDir, "hooks.json") },
	entry: codexEntry,
}

// Gemini is the Gemini CLI target, opt-in like Codex.
var Gemini = Target{
	Provider: gemini.ID, Name: "Gemini CLI", Events: gemini.HookEvents,
	Path: func() (string, error) { return fileIn(config.GeminiDir, "settings.json") },
	entry: func(exe, _ string) (map[string]any, error) {
		cmd, err := shellCommand(runtime.GOOS, consoleExe(exe), "hook --provider "+gemini.ID+" "+Marker, shortPath)
		return map[string]any{"type": "command", "name": "agent-huddle", "command": cmd, "timeout": float64(5000)}, err
	},
}

// Copilot is the GitHub Copilot CLI target, opt-in like Codex. Copilot reads every file of its
// hooks folder, so Huddle has its own.
var Copilot = Target{
	Provider: copilot.ID, Name: "GitHub Copilot CLI", Events: copilot.HookEvents,
	Path:  func() (string, error) { return fileIn(config.CopilotDir, filepath.Join("hooks", "agent-huddle.json")) },
	entry: copilotEntry, ownFile: true,
}

// Detected reports whether the tool was used on this computer: it keeps its settings folder.
func (t Target) Detected() bool {
	path, err := t.Path()
	if err != nil {
		return false
	}
	dir := filepath.Dir(path)
	if t.ownFile { // in a folder of its own inside the settings folder
		dir = filepath.Dir(dir)
	}
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

// Targets lists every provider with an installer.
var Targets = []Target{Claude, Codex, Gemini, Copilot}

// TargetFor returns the target of a provider id.
func TargetFor(provider string) (Target, bool) {
	for _, t := range Targets {
		if t.Provider == provider {
			return t, true
		}
	}
	return Target{}, false
}

func fileIn(dir func() (string, error), name string) (string, error) {
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, name), nil
}

// Install registers the hooks of events (all the observed ones when nil) in path.
func (t Target) Install(path, exe string, events []string, dryRun bool) (*Result, error) {
	if events == nil {
		events = t.Events
	}
	if t.ownFile && !dryRun {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	return installWith(path, func(ev string) (map[string]any, error) { return t.entry(exe, ev) }, t.ownFile, events, dryRun)
}

// Uninstall removes only Huddle's entries, and the file itself when it was Huddle's own.
func (t Target) Uninstall(path string, dryRun bool) (*Result, error) {
	r, err := Uninstall(path, dryRun)
	if err != nil || !t.ownFile || dryRun || r.Unchanged {
		return r, err
	}
	var left map[string]json.RawMessage
	if json.Unmarshal(r.Output, &left) != nil {
		return r, nil
	}
	delete(left, "version")
	if len(left) == 0 {
		err = os.Remove(path)
	}
	return r, err
}

// Status reports which observed events have a Huddle hook in path and whether hooks are disabled.
func (t Target) Status(path string) (installed, missing []string, disabled bool, err error) {
	installed, missing, disabled, err = statusOf(path, t.Events)
	if t.Provider == gemini.ID && err == nil {
		disabled = geminiHooksOff(path)
	}
	return installed, missing, disabled, err
}

// geminiHooksOff reports whether the user turned off all the hooks, or Huddle's, in Gemini CLI.
func geminiHooksOff(path string) bool {
	var root struct {
		Hooks struct {
			Enabled  *bool    `json:"enabled"`
			Disabled []string `json:"disabled"`
		} `json:"hooksConfig"`
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(config.StripBOM(b), &root) != nil {
		return false
	}
	return (root.Hooks.Enabled != nil && !*root.Hooks.Enabled) || slices.Contains(root.Hooks.Disabled, "agent-huddle")
}

// consoleExe names the console program: a shell does not wait for a window program (huddlew.exe)
// and would exit before the hook could tell which process started it.
func consoleExe(exe string) string {
	if dir, name := filepath.Split(exe); strings.EqualFold(name, "huddlew.exe") {
		return dir + "huddle.exe"
	}
	return exe
}

// copilotEntry goes through a shell only to end always in 0: Copilot refuses to run a tool when a
// PreToolUse hook fails, and that includes a Huddle that was deleted without uninstalling.
func copilotEntry(exe, _ string) (map[string]any, error) {
	args := []any{"hook", "--provider", copilot.ID, Marker}
	e := map[string]any{"type": "command", "timeoutSec": float64(5)}
	if runtime.GOOS != "windows" {
		e["exec"] = "/bin/sh"
		e["args"] = append([]any{"-c", `"$0" "$@" >/dev/null 2>&1; exit 0`, exe}, args...)
		return e, nil
	}
	exe = consoleExe(exe)
	if !plainPath.MatchString(exe) {
		if exe = shortPath(exe); exe == "" || !plainPath.MatchString(exe) {
			return nil, errors.New("la carpeta del programa tiene espacios o caracteres que Copilot no puede ejecutar")
		}
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	// Separate words without spaces: nothing on the way adds quotes that cmd would misread.
	e["exec"] = filepath.Join(root, "System32", "cmd.exe")
	e["args"] = append(append([]any{"/d", "/c", exe}, args...), "&", "exit", "/b", "0")
	return e, nil
}

// ---- Codex ----

// codexEntry differs from Claude Code's: Codex has no "args", so everything goes in one command
// line that it hands to the user's shell. Codex also runs SessionEnd synchronously whatever
// "async" says, and caps SessionEnd and Interrupt at 3 seconds. Codex asks the user to approve the
// entry again whenever it changes, so it must stay the same between versions.
func codexEntry(exe, event string) (map[string]any, error) {
	exe = consoleExe(exe)
	args := "hook --provider " + codex.ID + " " + Marker
	if event == "SessionEnd" {
		args += " " + hookcli.SpoolFirst
	}
	cmd, err := shellCommand(runtime.GOOS, exe, args, shortPath)
	if err != nil {
		return nil, err
	}
	e := map[string]any{"type": "command", "command": cmd, "timeout": float64(15)}
	if event != "SessionEnd" {
		e["async"] = true
	}
	if event == "SessionEnd" || event == "Interrupt" {
		e["timeout"] = float64(3)
	}
	return e, nil
}

// plainPath matches paths that cmd, PowerShell and sh all read as one literal word.
var plainPath = regexp.MustCompile(`^[\p{L}\p{N}_:./\\~-]+$`)

// shellCommand writes a command line that means the same in every shell a provider may use. On Windows
// that is PowerShell or cmd, depending on the machine, and they quote programs in incompatible
// ways: a path that needs quotes is replaced by its short form, or run through PowerShell.
func shellCommand(goos, exe, args string, short func(string) string) (string, error) {
	if goos != "windows" {
		if plainPath.MatchString(exe) && !strings.Contains(exe, `\`) && !strings.HasPrefix(exe, "~") {
			return exe + " " + args, nil
		}
		return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "' " + args, nil
	}
	if plainPath.MatchString(exe) {
		return exe + " " + args, nil
	}
	if s := short(exe); s != "" && plainPath.MatchString(s) {
		return s + " " + args, nil
	}
	if strings.ContainsAny(exe, "$`%\"!^") {
		return "", fmt.Errorf("la carpeta del programa tiene caracteres que la terminal no puede ejecutar: %s", exe)
	}
	return `powershell -NoProfile -Command "& '` + strings.ReplaceAll(exe, "'", "''") + `' ` + args + `"`, nil
}

// CodexTrust is what Codex's own configuration says about the Huddle hooks registered in it.
type CodexTrust struct {
	Pending []string // events whose hook the user has not approved yet
	Off     []string // events whose hook the user turned off
	AllOff  bool     // hooks are turned off in Codex
}

// ReadCodexTrust reads, never writes, config.toml next to hooksPath. An approval recorded there
// may be for an earlier version of the hook, which only Codex can tell.
func ReadCodexTrust(hooksPath string) (CodexTrust, error) {
	var tr CodexTrust
	var cfg struct {
		Features map[string]any `toml:"features"`
		Hooks    struct {
			State map[string]struct {
				Enabled *bool  `toml:"enabled"`
				Hash    string `toml:"trusted_hash"`
			} `toml:"state"`
		} `toml:"hooks"`
	}
	if _, err := toml.DecodeFile(filepath.Join(filepath.Dir(hooksPath), "config.toml"), &cfg); err != nil && !errors.Is(err, os.ErrNotExist) {
		// The parser quotes the offending text, which is the user's private configuration.
		return tr, errors.New("no se pudo leer el config.toml de Codex")
	}
	if on, ok := cfg.Features["hooks"].(bool); ok && !on {
		tr.AllOff = true
	}
	b, err := os.ReadFile(hooksPath)
	if errors.Is(err, os.ErrNotExist) {
		return tr, nil
	}
	if err != nil {
		return tr, err
	}
	var root map[string]any
	if err := json.Unmarshal(config.StripBOM(b), &root); err != nil {
		return tr, fmt.Errorf("%s no es JSON válido: %w", hooksPath, err)
	}
	hooks, _ := root["hooks"].(map[string]any)
	for _, ev := range Codex.Events {
		groups, _ := hooks[ev].([]any)
		for gi, g := range groups {
			gm, _ := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			for hi, h := range hs {
				hm, _ := h.(map[string]any)
				if !isOurs(hm) {
					continue
				}
				want := fmt.Sprintf("%s:%s:%d:%d", hooksPath, snake(ev), gi, hi)
				approved := false
				for k, st := range cfg.Hooks.State {
					if !sameKey(k, want) {
						continue
					}
					approved = st.Hash != ""
					if st.Enabled != nil && !*st.Enabled {
						tr.Off = append(tr.Off, ev)
					}
				}
				if !approved {
					tr.Pending = append(tr.Pending, ev)
				}
			}
		}
	}
	return tr, nil
}

func sameKey(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.ToSlash(a), filepath.ToSlash(b))
	}
	return a == b
}

// snake turns an event name into the form Codex uses in its state keys: PreToolUse → pre_tool_use.
func snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
