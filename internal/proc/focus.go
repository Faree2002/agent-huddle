package proc

import (
	"errors"
	"strings"
)

// Errors returned by Focus.
var (
	// ErrUnsupported: this OS cannot bring another program's window to the front (only Windows and macOS).
	ErrUnsupported = errors.New("ir a la ventana de la sesión solo está disponible en Windows y macOS")
	// ErrGone: the process no longer exists.
	ErrGone = errors.New("el proceso de la sesión ya no existe")
	// ErrNoWindow: the process is running but no window of it or of its parents was found
	// (for example a session started from Claude Desktop, the web or a phone).
	ErrNoWindow = errors.New("no se encontró la ventana de la sesión")
	// ErrUnsure: a window of the session's program was brought to the front, but the program has
	// several and nothing tells which one is the session's.
	ErrUnsure = errors.New("el programa de la sesión tiene varias ventanas y no se sabe cuál es")
)

// appOf returns the macOS app (its .app folder) that pid or the closest of its ancestors belongs
// to, or "" when there is none, as in a session opened through SSH.
func appOf(pid int, table map[int]process) string {
	seen := map[int]bool{}
	for i := 0; i < maxAncestorDepth && pid > 1 && !seen[pid]; i++ {
		seen[pid] = true
		p, ok := table[pid]
		if !ok {
			return ""
		}
		// The first one: helpers live in an app inside the app the user sees.
		if j := strings.Index(p.name, ".app/Contents/"); j > 0 && strings.HasPrefix(p.name, "/") {
			return p.name[:j+len(".app")]
		}
		pid = p.parent
	}
	return ""
}
