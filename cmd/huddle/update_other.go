//go:build !windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
)

// Outside Windows there is no Setup.exe: these keep update-apply buildable and testable.

func runWait(ctx context.Context, exe string, args ...string) error {
	return exec.CommandContext(ctx, exe, args...).Run()
}

func launchDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func installDir() string {
	exe, _ := os.Executable()
	return filepath.Dir(exe)
}

func installedAppArgs() []string { return []string{"app"} }

func restoreInstalledVersion(dir, ver string) error { return nil }

func setRecoverAtSignIn(cfg *config.Config, dir string, on bool) error { return nil }

// closeApp: there is no tray app to close outside Windows.
func closeApp(dir string, timeout time.Duration, logf func(string, ...any)) error { return nil }
