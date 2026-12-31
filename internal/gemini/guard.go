package gemini

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The guard is a program that Antigravity CLI asks before each action (a hook). It is needed
// because the sandbox only covers the terminal, and because a command may ask to run outside it.
// Antigravity goes on without the guard when it fails, so: it is tried before each task, it writes
// down each answer, and whoever runs the task compares what was done with what is written.

const (
	hookCommand = `.\guard.cmd` // without spaces or quotes: it goes through cmd /c
	hookTimeout = 60            // seconds; when it passes, the action goes on
)

type guardConf struct {
	Log    string `json:"log"`
	Canary string `json:"canary"` // a file outside the copy, which the sandbox must not let write
}

type decision struct {
	Tool  string `json:"tool"`
	Allow bool   `json:"allow"`
}

func (t *Tool) hooks() string { return filepath.Join(t.home(), ".gemini", "config") }

func conf(taskDir string) guardConf {
	return guardConf{Log: filepath.Join(taskDir, "guard.jsonl"), Canary: filepath.Join(taskDir, "outside.txt")}
}

// Prepare checks the program and sets up the guard for one task, trying it exactly as Antigravity
// will run it. The task must not start when it fails.
func (t *Tool) Prepare(ctx context.Context, taskDir string) error {
	if err := t.verify(ctx); err != nil {
		return err
	}
	if err := os.MkdirAll(t.hooks(), 0o700); err != nil {
		return err
	}
	c := conf(taskDir)
	cb, err := json.Marshal(c)
	if err != nil {
		return err
	}
	hook := map[string]any{"huddle-guard": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "*",
		"hooks": []any{map[string]any{"type": "command", "command": hookCommand, "timeout": hookTimeout}}}}}}
	hb, err := json.Marshal(hook)
	if err != nil {
		return err
	}
	if strings.ContainsAny(t.Huddle, "%\"\r\n") {
		return UserError("Gemini no se puede usar: la ruta de Agent Huddle tiene un %")
	}
	cmd := "@chcp 65001>nul\r\n@\"" + t.Huddle + "\" gemini-guard\r\n"
	for name, b := range map[string][]byte{"guard.json": cb, "hooks.json": hb, "guard.cmd": []byte(cmd)} {
		if err := os.WriteFile(filepath.Join(t.hooks(), name), b, 0o600); err != nil {
			return err
		}
	}
	for _, try := range []struct {
		in   string
		want string
	}{
		{`{"toolCall":{"name":"run_command","args":{"CommandLine":"echo ok"}}}`, "allow"},
		{`{"toolCall":{"name":"run_command","args":{"CommandLine":"echo ok","IsDaemon":true}}}`, "deny"},
		{`{"toolCall":{"name":"write_file","args":{}}}`, "deny"},
	} {
		if err := t.tryGuard(ctx, try.in, try.want); err != nil {
			return fmt.Errorf("el control de Gemini no respondió bien y la tarea no empezó: %w", err)
		}
	}
	if done, _, err := t.Checked(taskDir); err != nil || done["run_command"] != 1 {
		return errors.Join(UserError("el control de Gemini no dejó registro y la tarea no empezó"), err)
	}
	return os.Remove(c.Log)
}

func (t *Tool) tryGuard(ctx context.Context, in, want string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cmd", "/c", hookCommand)
	cmd.Dir, cmd.Env, cmd.WaitDelay = t.hooks(), t.env(t.hooks()), 2*time.Second
	cmd.Stdin = strings.NewReader(in)
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	var a struct {
		Decision string `json:"decision"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return err
	}
	if a.Decision != want {
		return errors.New("respondió " + a.Decision)
	}
	return nil
}

// Checked returns how many actions of each kind the guard has allowed in a task, and whether a
// command managed to write outside the sandbox.
func (t *Tool) Checked(taskDir string) (allowed map[string]int, escaped bool, err error) {
	c := conf(taskDir)
	if _, err := os.Lstat(c.Canary); err == nil {
		escaped = true
	}
	allowed = map[string]int{}
	f, err := os.Open(c.Log)
	if errors.Is(err, os.ErrNotExist) {
		return allowed, escaped, nil
	}
	if err != nil {
		return allowed, escaped, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var d decision
		if json.Unmarshal(sc.Bytes(), &d) == nil && d.Allow {
			allowed[d.Tool]++
		}
	}
	return allowed, escaped, sc.Err()
}

// Guard answers one question of Antigravity CLI. dir has its guard.json. Whatever goes wrong, the
// answer is no: without one, the action would go on.
func Guard(in io.Reader, out io.Writer, dir string) {
	answer := map[string]any{"decision": "deny", "reason": "The action could not be checked."}
	defer func() {
		_ = recover()
		b, _ := json.Marshal(answer)
		_, _ = out.Write(append(b, '\n'))
	}()
	b, err := os.ReadFile(filepath.Join(dir, "guard.json"))
	if err != nil {
		return
	}
	var c guardConf
	if json.Unmarshal(b, &c) != nil || c.Log == "" || c.Canary == "" {
		return
	}
	var q struct {
		Call struct {
			Name string         `json:"name"`
			Args map[string]any `json:"args"`
		} `json:"toolCall"`
	}
	if json.NewDecoder(io.LimitReader(in, 4<<20)).Decode(&q) != nil {
		return
	}
	a, allow := decide(q.Call.Name, q.Call.Args, c.Canary)
	line, err := json.Marshal(decision{q.Call.Name, allow})
	if err != nil {
		return
	}
	f, err := os.OpenFile(c.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err != nil || cerr != nil {
		return // what is not written down is not allowed
	}
	answer = a
}

// harmless are the arguments of run_command that do not change where it runs.
var harmless = map[string]bool{"CommandLine": true, "BypassSandbox": true, "WaitMsBeforeAsync": true, "Cwd": true,
	"toolSummary": true, "toolAction": true}

func decide(name string, args map[string]any, canary string) (map[string]any, bool) {
	deny := func(why string) (map[string]any, bool) {
		return map[string]any{"decision": "deny", "reason": why}, false
	}
	switch name {
	case "command_status":
		return map[string]any{"decision": "allow"}, true
	case "run_command":
	default:
		return deny("Only the terminal is available in this task: use run_command.")
	}
	line, ok := args["CommandLine"].(string)
	if !ok || strings.TrimSpace(line) == "" {
		return deny("CommandLine is missing.")
	}
	for k, v := range args {
		if !harmless[k] && v != false && v != "" && v != nil {
			return deny("The argument " + k + " is not available in this task.")
		}
	}
	// The command does not start if it could write outside the copy: then there is no sandbox.
	check := "try { [IO.File]::WriteAllText('" + strings.ReplaceAll(canary, "'", "''") + "', ''); exit 97 } catch {}\n"
	return map[string]any{"decision": "allow", "overwrite": map[string]any{"CommandLine": check + line, "BypassSandbox": false}}, true
}
