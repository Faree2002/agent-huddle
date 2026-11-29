package proc

import "errors"

// Errors returned by Focus.
var (
	// ErrUnsupported: this OS cannot bring another program's window to the front (only Windows).
	ErrUnsupported = errors.New("ir a la ventana de la sesión solo está disponible en Windows")
	// ErrGone: the process no longer exists.
	ErrGone = errors.New("el proceso de la sesión ya no existe")
	// ErrNoWindow: the process is running but no window of it or of its parents was found
	// (for example a session started from Claude Desktop, the web or a phone).
	ErrNoWindow = errors.New("no se encontró la ventana de la sesión")
)
