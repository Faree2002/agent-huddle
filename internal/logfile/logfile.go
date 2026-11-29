// Package logfile writes Agent Huddle's own log to a size-rotated file, so the Windows app
// (huddlew.exe, which has no console) leaves a trace that can be read when something fails.
//
// Only system messages go here (startup, errors, retention, rejects). Callers must never log
// prompts, commands or file contents.
package logfile

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

const (
	// DefaultMaxSize is the size at which the current file is rotated.
	DefaultMaxSize = 1 << 20
	// DefaultKeep is the number of files kept, the current one included.
	DefaultKeep = 5
	// Name is the current log file inside the log directory.
	Name = "huddle.log"
)

// Writer is an io.Writer that appends to dir/<name> and rotates it to <name>.1 …
// <name>.(keep-1) when it would exceed maxSize. It is safe for concurrent use.
type Writer struct {
	mu      sync.Mutex
	dir     string
	name    string
	maxSize int64
	keep    int
	f       *os.File
	size    int64
}

// Open creates dir if needed and opens dir/huddle.log for appending.
func Open(dir string, maxSize int64, keep int) (*Writer, error) {
	return OpenNamed(dir, Name, maxSize, keep)
}

// OpenNamed is Open for another log file in the same directory (for example update.log), with
// the same rotation. name must be a plain file name.
func OpenNamed(dir, name string, maxSize int64, keep int) (*Writer, error) {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return nil, fmt.Errorf("nombre de log inválido: %q", name)
	}
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	if keep < 1 {
		keep = DefaultKeep
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	w := &Writer{dir: dir, name: name, maxSize: maxSize, keep: keep}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) path(i int) string {
	if i == 0 {
		return filepath.Join(w.dir, w.name)
	}
	return filepath.Join(w.dir, fmt.Sprintf("%s.%d", w.name, i))
}

func (w *Writer) open() error {
	f, err := os.OpenFile(w.path(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, info.Size()
	return nil
}

// Write appends p, rotating first if p would push the file past the size limit. A failed
// rotation keeps writing to the current file: losing the log must never break the app.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		if err := w.open(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxSize {
		w.rotate()
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *Writer) rotate() {
	if err := w.f.Close(); err != nil {
		return
	}
	w.f = nil
	_ = os.Remove(w.path(w.keep - 1))
	for i := w.keep - 2; i >= 0; i-- {
		_ = os.Rename(w.path(i), w.path(i+1))
	}
	if err := w.open(); err != nil {
		w.f = nil
	}
}

// Close closes the current file.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
