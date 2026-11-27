//go:build !windows

package setup

import "errors"

const ShortcutName = "Agent Huddle"

// ShortcutsSupported reports whether this OS gets shortcuts (only Windows for now).
const ShortcutsSupported = false

func CreateShortcuts(exe, args, workDir string) ([]string, error) {
	return nil, errors.New("los accesos directos solo se crean en Windows")
}

func RemoveShortcuts() ([]string, error) { return nil, nil }
