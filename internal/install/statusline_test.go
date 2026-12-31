package install

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStatusLineOnlyTakesAFreeOne(t *testing.T) {
	p := filepath.Join(t.TempDir(), "settings.json")
	write := func(s string) {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string { b, _ := os.ReadFile(p); return string(b) }
	const own = `{"statusLine":{"type":"command","command":"mine.sh"}}`
	write(own)
	if _, err := SetStatusLine(p, testExe(), true, false); !errors.Is(err, ErrStatusLineTaken) || read() != own {
		t.Errorf("tocó una barra ajena: %v %s", err, read())
	}
	if r, err := SetStatusLine(p, "", false, false); err != nil || !r.Unchanged || read() != own {
		t.Errorf("quitó una barra ajena: %v", err)
	}
	if r, err := Uninstall(p, false); err != nil || !r.Unchanged {
		t.Errorf("desinstalar tocó una barra ajena: %v", err)
	}
	for _, off := range []func() error{
		func() error { _, err := SetStatusLine(p, "", false, false); return err },
		func() error { _, err := Uninstall(p, false); return err },
	} {
		write(`{"model":"opus"}`)
		if _, err := SetStatusLine(p, testExe(), true, false); err != nil {
			t.Fatal(err)
		}
		if s := read(); strings.Contains(s, `\\`) || strings.Contains(s, "huddlew") || !strings.Contains(s, statusLineArgs) {
			t.Errorf("barra = %s", s)
		}
		if r, err := SetStatusLine(p, testExe(), true, false); err != nil || !r.Unchanged {
			t.Errorf("repetir cambió algo: %v", err)
		}
		if err := off(); err != nil || strings.Contains(read(), "statusLine") || !strings.Contains(read(), "opus") {
			t.Errorf("no quedó como estaba: %v %s", err, read())
		}
	}
}
