//go:build !windows && !darwin

package setup

import "errors"

const ShortcutName = "Agent Huddle"

// ShortcutsSupported reports whether this OS gets shortcuts (Windows and macOS).
const ShortcutsSupported = false

func CreateShortcuts(exe, args, workDir string) ([]string, error) {
	return nil, errors.New("los accesos directos solo se crean en Windows y macOS")
}

func RemoveShortcuts() ([]string, error) { return nil, nil }
