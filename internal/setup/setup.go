// Package setup implements the pieces of `huddle setup`: where the program is installed, copying
// the executables there, choosing which one the hooks run, and the Windows shortcuts.
package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

// Executable names. huddlew.exe is the same program built as a Windows GUI-subsystem binary:
// Windows does not open a console window for it, so hooks never flash a window.
const (
	ConsoleExe = "huddle.exe"
	SilentExe  = "huddlew.exe"
	unixExe    = "huddle"
)

// DefaultDir is where setup installs the program: a per-user folder outside OneDrive.
// Windows: %LOCALAPPDATA%\Programs\AgentHuddle. Others: ~/.local/share/agent-huddle/bin.
func DefaultDir() (string, error) {
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return filepath.Join(v, "Programs", "AgentHuddle"), nil
		}
		return "", errors.New("LOCALAPPDATA no está definido")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "agent-huddle", "bin"), nil
}

// MainExe is the console executable inside dir.
func MainExe(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, ConsoleExe)
	}
	return filepath.Join(dir, unixExe)
}

// HookExe is the executable the hooks should run from dir: huddlew.exe on Windows when present
// (no console window), otherwise the console one.
func HookExe(dir string) string {
	if runtime.GOOS == "windows" {
		w := filepath.Join(dir, SilentExe)
		if st, err := os.Stat(w); err == nil && st.Mode().IsRegular() {
			return w
		}
	}
	return MainExe(dir)
}

// Command is how to run the program self from a terminal. The installer does not add it to the PATH,
// so the short name only works when the terminal finds this same program.
func Command(self string) string {
	exe := MainExe(filepath.Dir(self))
	if !fileExists(exe) {
		exe = self
	}
	if p, err := exec.LookPath("huddle"); err == nil {
		a, errA := os.Stat(p)
		b, errB := os.Stat(exe)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			return "huddle"
		}
	}
	return terminalPath(exe, runtime.GOOS == "windows")
}

// terminalPath writes exe so that it can be pasted in a terminal. On Windows the same text has to
// work in cmd and in PowerShell, which does not run a quoted path: "cmd /c" does in both.
func terminalPath(exe string, windows bool) string {
	plain := strings.IndexFunc(exe, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(`/\:._-`, r)
	}) < 0
	switch {
	case windows && plain:
		return exe
	case windows:
		return `cmd /c "` + exe + `"`
	case plain && !strings.Contains(exe, `\`):
		return exe
	}
	return "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'"
}

// Install copies the running executable (and huddlew.exe if it sits next to it) into dir.
// It returns the files it wrote. When src is already inside dir nothing is copied.
func Install(src, dir string) ([]string, error) {
	srcDir := filepath.Dir(src)
	if SameDir(srcDir, dir) {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	pairs := [][2]string{{src, MainExe(dir)}}
	if runtime.GOOS == "windows" {
		if w := filepath.Join(srcDir, SilentExe); fileExists(w) {
			pairs = append(pairs, [2]string{w, filepath.Join(dir, SilentExe)})
		}
	}
	var wrote []string
	for _, p := range pairs {
		if err := copyFile(p[0], p[1]); err != nil {
			return wrote, err
		}
		wrote = append(wrote, p[1])
	}
	return wrote, nil
}

// copyFile writes dst atomically (temp file + rename). On Windows a running executable cannot be
// replaced, which is reported with a hint instead of a raw error.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".huddle-*.tmp")
	if err != nil {
		return err
	}
	_, cerr := io.Copy(tmp, in)
	if err := tmp.Close(); cerr == nil {
		cerr = err
	}
	if cerr == nil {
		cerr = os.Chmod(tmp.Name(), 0o755)
	}
	if cerr == nil {
		cerr = os.Rename(tmp.Name(), dst)
	}
	if cerr != nil {
		os.Remove(tmp.Name())
		if runtime.GOOS == "windows" {
			return fmt.Errorf("no se pudo reemplazar %s (¿Agent Huddle está abierto? Cerrá su ventana y volvé a intentar): %w", dst, cerr)
		}
		return cerr
	}
	return nil
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// SameDir reports whether a and b are the same folder.
func SameDir(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// AppArgs are the arguments the shortcut passes to huddlew.exe: the app window with tray icon.
func AppArgs(lan bool) string {
	if lan {
		return "app --lan"
	}
	return "app"
}
