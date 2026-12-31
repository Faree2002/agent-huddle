package limits

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestFromStatusLine(t *testing.T) {
	now := time.Unix(100, 0)
	r, err := FromStatusLine([]byte(`{"session_id":"x","rate_limits":{"five_hour":{"used_percentage":23.5,"resets_at":1738425600},"seven_day":{"used_percentage":100,"resets_at":1738857600}}}`), now)
	if err != nil || r == nil || len(r.Windows) != 2 || !r.Reached || r.Windows[0] != (Window{300, 23.5, 1738425600}) || r.Windows[1].Minutes != 10080 {
		t.Fatalf("%+v %v", r, err)
	}
	// Missing data is never shown as 0 %.
	for _, s := range []string{`{}`, `{"rate_limits":{}}`, `{"rate_limits":{"five_hour":null}}`, `{"rate_limits":{"five_hour":{"resets_at":5}}}`} {
		if r, err := FromStatusLine([]byte(s), now); r != nil || err != nil {
			t.Errorf("%s: %+v %v", s, r, err)
		}
	}
	if _, err := FromStatusLine([]byte(`no`), now); err == nil {
		t.Error("acepta algo que no es JSON")
	}
}

func TestMergeKeepsTheHighestOfTheSameWindow(t *testing.T) {
	old := &Reading{Windows: []Window{{300, 60, 10}, {10080, 90, 20}}}
	got := Merge(old, Reading{Windows: []Window{{300, 40, 10}, {10080, 1, 21}}})
	if got.Windows[0].UsedPercent != 60 || got.Windows[1].UsedPercent != 1 {
		t.Errorf("%+v", got)
	}
}

func TestSaveAndLoad(t *testing.T) {
	dir := t.TempDir()
	if r, err := Load(dir, "codex"); r != nil || err != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if err := Save(dir, "codex", Reading{Windows: []Window{{300, 5, 9}}, ReadAt: 7}); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(dir, "codex"); err != nil || r.ReadAt != 7 || r.Windows[0].UsedPercent != 5 {
		t.Fatalf("%+v %v", r, err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("quedaron temporales: %v", ents)
	}
}

// TestMain doubles as a fake "codex app-server".
func TestMain(m *testing.M) {
	reply, ok := os.LookupEnv("FAKE_CODEX")
	if !ok {
		os.Exit(m.Run())
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if strings.Contains(sc.Text(), `"initialize"`) {
			fmt.Println(`{"method":"remoteControl/status/changed","params":{}}`)
			fmt.Println(`{"id":1,"result":{}}`)
		}
		if strings.Contains(sc.Text(), "rateLimits") {
			fmt.Println(reply)
		}
	}
}

func TestCodex(t *testing.T) {
	old := CodexCommand
	t.Cleanup(func() { CodexCommand = old })
	ask := func(reply string) (*Reading, error) {
		CodexCommand = func(ctx context.Context) (*exec.Cmd, error) {
			c := exec.CommandContext(ctx, os.Args[0])
			c.Env = append(os.Environ(), "FAKE_CODEX="+reply)
			return c, nil
		}
		return Codex(context.Background(), time.Now)
	}
	r, err := ask(`{"id":2,"result":{"accountId":"private","rateLimits":{"primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":1800000000},"secondary":null,"rateLimitReachedType":null}}}`)
	if err != nil || len(r.Windows) != 1 || r.Windows[0] != (Window{300, 12, 1800000000}) || r.Reached {
		t.Errorf("%+v %v", r, err)
	}
	if _, err := ask(`{"id":2,"result":{"rateLimits":{"primary":null}}}`); !errors.Is(err, ErrNoLimits) {
		t.Errorf("sin límites: %v", err)
	}
	if _, err := ask(`{"id":2,"error":{"message":"someone@example.com"}}`); err == nil || strings.Contains(err.Error(), "@") {
		t.Errorf("error: %v", err)
	}
}
