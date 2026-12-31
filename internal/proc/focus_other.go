//go:build !windows && !darwin

package proc

// FocusSupported reports whether Focus can work on this OS.
const FocusSupported = false

// Focus is only implemented on Windows.
func Focus(int, string) error { return ErrUnsupported }
