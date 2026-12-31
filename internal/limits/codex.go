package limits

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// CodexCommand builds the process that answers Codex's local protocol; replaced in tests.
var CodexCommand = func(ctx context.Context) (*exec.Cmd, error) {
	exe, err := exec.LookPath("codex")
	if err != nil {
		return nil, errors.New("no se encontró el programa codex")
	}
	return exec.CommandContext(ctx, exe, "app-server"), nil
}

// ErrNoLimits means that Codex answered but its account reports no limits.
var ErrNoLimits = errors.New("la cuenta de Codex no informa límites")

// Codex asks the installed Codex for its account's limits. Codex makes one request to OpenAI with
// the user's own session; it starts no conversation and spends no tokens.
func Codex(ctx context.Context, now func() time.Time) (*Reading, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd, err := CodexCommand(ctx)
	if err != nil {
		return nil, err
	}
	cmd.Dir = os.TempDir() // no project configuration
	hideWindow(cmd)
	cmd.WaitDelay = 2 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = in.Close() // Codex exits when its input ends
		cancel()
		_ = cmd.Wait()
	}()
	rd := bufio.NewReaderSize(io.LimitReader(out, 4<<20), 64<<10)
	if _, err := io.WriteString(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"agent-huddle","version":"1"}}}`+"\n"); err != nil {
		return nil, err
	}
	if _, err := answer(rd, 1); err != nil {
		return nil, err
	}
	if _, err := io.WriteString(in, `{"method":"initialized"}`+"\n"+`{"id":2,"method":"account/rateLimits/read"}`+"\n"); err != nil {
		return nil, err
	}
	res, err := answer(rd, 2)
	if err != nil {
		return nil, err
	}
	return parseCodex(res, now())
}

// answer skips notifications until the reply with that id.
func answer(rd *bufio.Reader, id int) (json.RawMessage, error) {
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil {
			return nil, errors.New("codex no respondió")
		}
		var m struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &m) != nil || m.ID == nil || *m.ID != id || m.Method != "" {
			continue
		}
		if len(m.Error) > 0 && string(m.Error) != "null" {
			// Its text may name the account, so it is not repeated.
			return nil, errors.New("codex no pudo leer los límites (¿iniciaste sesión en Codex?)")
		}
		return m.Result, nil
	}
}

func parseCodex(b []byte, now time.Time) (*Reading, error) {
	type window struct {
		Used    *float64 `json:"usedPercent"`
		Minutes int      `json:"windowDurationMins"`
		Resets  int64    `json:"resetsAt"`
	}
	var in struct {
		Limits struct {
			Primary   *window `json:"primary"`
			Secondary *window `json:"secondary"`
			Reached   string  `json:"rateLimitReachedType"`
		} `json:"rateLimits"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, errors.New("codex respondió algo inesperado")
	}
	r := Reading{ReadAt: now.UnixNano(), Reached: in.Limits.Reached != ""}
	for _, w := range []*window{in.Limits.Primary, in.Limits.Secondary} {
		if w != nil && w.Used != nil && valid(*w.Used) {
			r.Windows = append(r.Windows, Window{w.Minutes, *w.Used, w.Resets})
		}
	}
	if len(r.Windows) == 0 && !r.Reached {
		return nil, ErrNoLimits
	}
	return &r, nil
}
