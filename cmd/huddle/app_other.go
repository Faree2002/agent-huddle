//go:build !windows

package main

// runApp outside Windows has no native window: it serves and opens the browser.
func runApp(args []string) error {
	return serve(append([]string{"--open"}, args...))
}

// guiConfirm is only used on Windows (install-hooks --gui).
func guiConfirm(title, text string) bool { return false }

// guiInfo is only used on Windows.
func guiInfo(title, text string) {}
