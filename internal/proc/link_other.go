//go:build !windows && !darwin

package proc

// OpenLink is only available where Focus is.
func OpenLink(string) error { return ErrUnsupported }
