//go:build windows

package main

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/update"
)

// startInstaller runs the downloaded Setup.exe in update mode: silent, keeps the user's choices,
// closes this app, replaces the files and opens the new version.
func startInstaller(path string) error {
	cmd := exec.Command(path, "/S", "/UPDATE")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200} // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	return cmd.Start()
}

// checkAndInstall looks for a newer release and, when there is one, downloads it, verifies it
// and starts the installer. It returns the version being installed.
func checkAndInstall(cfg *config.Config) (string, error) {
	ctx := context.Background()
	c, closeLog := newUpdateClient(cfg)
	defer closeLog()
	rel, err := c.Latest(ctx, version)
	if err != nil {
		return "", err
	}
	if rel == nil {
		return "", errUpToDate
	}
	path, err := c.Download(ctx, rel, cfg.UpdatesDir())
	if err != nil {
		return "", err
	}
	c.Log.Printf("instalación: se inicia %s", filepath.Base(path))
	return rel.Version, startInstaller(path)
}

// autoUpdate checks 30 s after start and then every 6 h. When an update starts, onInstall is
// called so the app can close and let the installer replace it. Errors (offline, private
// repository…) are ignored: the next check tries again.
func autoUpdate(cfg *config.Config, onInstall func(ver string)) {
	cleanUpdates(cfg.UpdatesDir())
	if !cfg.AutoUpdateEnabled() {
		return
	}
	wait := 30 * time.Second
	for {
		time.Sleep(wait)
		wait = 6 * time.Hour
		ver, err := checkAndInstall(cfg)
		if err == nil {
			onInstall(ver)
			return
		}
		if errors.Is(err, update.ErrDevBuild) {
			return
		}
	}
}
