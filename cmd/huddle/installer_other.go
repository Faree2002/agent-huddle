//go:build !darwin

package main

import "errors"

// The installer with dialogs is only an app on macOS; Windows has its own Setup.exe.
func inInstallerApp() bool { return false }

func runInstallerApp([]string) error { return errors.New("solo disponible en macOS") }
