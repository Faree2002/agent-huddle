package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestWritesToHuddleLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	w, err := Open(dir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("hola\n")); err != nil {
		t.Fatal(err)
	}
	w.Close()
	b, err := os.ReadFile(filepath.Join(dir, Name))
	if err != nil || string(b) != "hola\n" {
		t.Fatalf("got %q, %v", b, err)
	}
}

func TestAppendsAcrossOpens(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{"a\n", "b\n"} {
		w, err := Open(dir, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(s))
		w.Close()
	}
	b, _ := os.ReadFile(filepath.Join(dir, Name))
	if string(b) != "a\nb\n" {
		t.Fatalf("got %q", b)
	}
}

func TestRotatesAndKeepsLimit(t *testing.T) {
	dir := t.TempDir()
	w, err := Open(dir, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"111111\n", "222222\n", "333333\n", "444444\n", "555555\n"} {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	want := map[string]string{Name: "555555\n", Name + ".1": "444444\n", Name + ".2": "333333\n"}
	for name, content := range want {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != content {
			t.Errorf("%s = %q, %v; want %q", name, b, err, content)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, Name+".3")); !os.IsNotExist(err) {
		t.Errorf("huddle.log.3 should not exist (keep=3): %v", err)
	}
}

func TestOversizedLineIsStillWritten(t *testing.T) {
	dir := t.TempDir()
	w, _ := Open(dir, 4, 2)
	long := strings.Repeat("x", 20) + "\n"
	if n, err := w.Write([]byte(long)); err != nil || n != len(long) {
		t.Fatalf("n=%d err=%v", n, err)
	}
	w.Close()
	b, _ := os.ReadFile(filepath.Join(dir, Name))
	if string(b) != long {
		t.Fatalf("got %q", b)
	}
}

func TestConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	w, _ := Open(dir, 200, 3)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				w.Write([]byte("line\n"))
			}
		}()
	}
	wg.Wait()
	w.Close()
	for i := 0; i < 3; i++ {
		p := filepath.Join(dir, Name)
		if i > 0 {
			p += "." + string(rune('0'+i))
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.Trim(strings.ReplaceAll(string(b), "line\n", ""), "") != "" {
			t.Errorf("%s has interleaved or partial lines: %q", p, b)
		}
	}
}

// update.log lives next to huddle.log with the same rotation, and never writes into huddle.log.
func TestOpenNamedRotatesItsOwnFile(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenNamed(dir, "update.log", 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"111111\n", "222222\n", "333333\n"} {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	want := map[string]string{"update.log": "333333\n", "update.log.1": "222222\n"}
	for name, content := range want {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != content {
			t.Errorf("%s = %q, %v; want %q", name, b, err, content)
		}
	}
	for _, name := range []string{"update.log.2", Name} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s should not exist: %v", name, err)
		}
	}
	if _, err := OpenNamed(dir, "../escape.log", 0, 0); err == nil {
		t.Error("a name with a path separator was accepted")
	}
}
