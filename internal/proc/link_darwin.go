//go:build darwin

package proc

import "os/exec"

// OpenLink opens a link with the program registered for it. It fails when there is none.
func OpenLink(link string) error { return exec.Command("open", link).Run() }
