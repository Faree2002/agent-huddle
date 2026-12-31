package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

func claudeCommand(ctx context.Context, args ...string) (*exec.Cmd, error) {
	exe, err := exec.LookPath("claude")
	if err != nil {
		return nil, UserError("no se encontró el programa claude en esta PC. La app de escritorio de Claude no alcanza: hace falta Claude Code")
	}
	return exec.CommandContext(ctx, exe, args...), nil
}

// claudeEnv is the environment for Claude: like Codex's, and without anything that would make it
// use another account, another server or another way of paying than the session the user started.
func claudeEnv(env []string) []string {
	return without(codexEnv(env), func(k string) bool {
		return (strings.HasPrefix(k, "CLAUDE") && k != "CLAUDE_CONFIG_DIR") || strings.HasPrefix(k, "ANTHROPIC_")
	})
}

// ClaudeLogin fails unless the installed Claude Code has a session, without reading its credentials.
func ClaudeLogin(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd, err := claudeCommand(ctx, "auth", "status", "--json")
	if err != nil {
		return err
	}
	cmd.Dir, cmd.Env = os.TempDir(), claudeEnv(os.Environ())
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, _ := cmd.Output() // it exits with an error when there is no session
	var st struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if json.Unmarshal(out, &st) != nil || !st.LoggedIn {
		return UserError("Claude Code no tiene la sesión iniciada en la terminal (la de la app de escritorio es otra). Abrí una terminal y ejecutá: claude auth login")
	}
	return nil
}

// claudeArgs lets Claude read the current folder and nothing else. Measured with Claude Code
// 2.1.325: --restricted refuses paths outside it and, with --safe-mode, ignores the settings, hooks,
// plugins and servers of the user and of the project.
func claudeArgs(schema string) []string {
	args := []string{"-p", "--restricted", "--safe-mode", "--strict-mcp-config", "--disable-slash-commands", "--no-session-persistence",
		"--permission-mode", "dontAsk", "--permission-prompts", "none", "--output-format", "stream-json", "--verbose"}
	if schema == "" {
		return append(args, "--tools", "")
	}
	return append(args, "--tools", "Read,Grep,Glob", "--json-schema", schema)
}

type answer struct {
	text       string
	structured json.RawMessage
	usage      *Usage
}

// askAdmin runs Claude once in dir. With a schema it may read the folder and answers in that form.
func (m *Manager) askAdmin(ctx context.Context, dir, prompt, schema string) (answer, error) {
	cmd, err := m.Admin(ctx, claudeArgs(schema)...)
	if err != nil {
		return answer{}, err
	}
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(prompt)
	if cmd.Env == nil {
		cmd.Env = claudeEnv(os.Environ())
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return answer{}, err
	}
	errTail := &tail{max: 2000}
	cmd.Stderr, cmd.WaitDelay = errTail, 5*time.Second
	end, err := startTree(cmd)
	if err != nil {
		return answer{}, err
	}
	a, ok, rerr := readClaude(out)
	if ok || rerr != nil {
		end() // it has answered: nothing it started may outlive it
	}
	werr := cmd.Wait()
	if !ok && rerr == nil {
		end()
		msg := strings.TrimSpace(errTail.String())
		if msg == "" && werr != nil {
			msg = werr.Error()
		}
		return a, errors.New("Claude terminó antes de responder: " + msg)
	}
	if rerr == nil && schema != "" && len(a.structured) == 0 {
		rerr = UserError("Claude no devolvió un plan válido")
	}
	return a, rerr
}

// readClaude reads the JSON lines of `claude -p` until its result. Unknown ones are skipped.
func readClaude(r io.Reader) (a answer, ok bool, err error) {
	rd := bufio.NewReaderSize(r, 64<<10)
	limited := false
	for {
		line, rerr := readLine(rd, 8<<20)
		var e struct {
			Type       string          `json:"type"`
			IsError    bool            `json:"is_error"`
			Result     string          `json:"result"`
			Errors     []string        `json:"errors"`
			Subtype    string          `json:"subtype"`
			Structured json.RawMessage `json:"structured_output"`
			Usage      *struct {
				Input  int64 `json:"input_tokens"`
				Create int64 `json:"cache_creation_input_tokens"`
				Read   int64 `json:"cache_read_input_tokens"`
				Output int64 `json:"output_tokens"`
			} `json:"usage"`
			Limit struct {
				Status string `json:"status"`
			} `json:"rate_limit_info"`
		}
		if json.Unmarshal(line, &e) == nil {
			switch e.Type {
			case "rate_limit_event":
				limited = e.Limit.Status == "rejected"
			case "result":
				if u := e.Usage; u != nil { // as Codex counts: the input includes what came from the cache
					a.usage = &Usage{Input: u.Input + u.Create + u.Read, Cached: u.Read, Output: u.Output}
				}
				if e.IsError || e.Subtype != "success" {
					if limited {
						return a, true, errClaudeLimit
					}
					msg := e.Result
					if msg == "" {
						msg = strings.Join(append(e.Errors, e.Subtype), ": ")
					}
					return a, true, errors.New("Claude informó un error: " + msg)
				}
				a.text, a.structured = e.Result, e.Structured
				return a, true, nil
			}
		}
		if rerr != nil {
			return a, false, nil
		}
	}
}

func (u *Usage) plus(o *Usage) *Usage {
	switch {
	case o == nil:
		return u
	case u == nil:
		return o
	}
	return &Usage{u.Input + o.Input, u.Cached + o.Cached, u.Output + o.Output, u.Reasoning + o.Reasoning}
}
