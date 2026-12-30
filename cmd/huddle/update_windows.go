//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/Faree2002/agent-huddle/internal/config"
)

// uninstKey is where Setup.exe records the installation (installer/agent-huddle.nsi UNINSTKEY).
const uninstKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\AgentHuddle`

const (
	createNoWindow        = 0x08000000
	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200
)

// runWait runs a program without a console window and waits for it (a non-zero exit is an
// error). ctx ends it when its time is up.
func runWait(ctx context.Context, exe string, args ...string) error {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Run()
}

// launchDetached starts a program that outlives this process (the app, update-apply).
func launchDetached(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | createNewProcessGroup}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// installDir is the folder Setup.exe installs to: the one it recorded, or its default.
func installDir() string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("InstallLocation"); err == nil && v != "" {
			return v
		}
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return filepath.Join(v, "Programs", "AgentHuddle")
	}
	exe, _ := os.Executable()
	return filepath.Dir(exe)
}

// installedAppArgs opens the app the way its shortcut does (with --lan if phone access is on).
func installedAppArgs() []string {
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if v, _, err := k.GetStringValue("LanAccess"); err == nil && v == "1" {
			return []string{"app", "--lan"}
		}
	}
	return []string{"app"}
}

// runOnceKey holds what Windows runs once at the next sign-in of this user. The "!" keeps the
// entry until the program ended, so a rescue that is cut too runs again.
var runOnceKey = `Software\Microsoft\Windows\CurrentVersion\RunOnce` // replaced in tests

const runOnceName = "!AgentHuddleUpdate"

// setRecoverAtSignIn registers (or removes) update-recover for the next sign-in, for a cut that
// leaves no program to open.
func setRecoverAtSignIn(cfg *config.Config, dir string, on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runOnceKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue(runOnceName, recoverCommand(helperPath(cfg, "huddlew.exe"), dir))
	}
	if err := k.DeleteValue(runOnceName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// recoverCommand is the command line of the rescue, quoted for Windows.
func recoverCommand(helper, dir string) string {
	return windows.ComposeCommandLine([]string{helper, "update-recover", "--install-dir", dir})
}

// restoreInstalledVersion writes back the version shown in "Aplicaciones instaladas" after a
// rollback, so it matches the program in place. Only for the installation in dir.
func restoreInstalledVersion(dir, ver string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil // not installed with Setup.exe: nothing recorded
	}
	defer k.Close()
	loc, _, err := k.GetStringValue("InstallLocation")
	if err != nil || !strings.EqualFold(filepath.Clean(longPath(loc)), filepath.Clean(longPath(dir))) {
		return nil
	}
	return k.SetStringValue("DisplayVersion", ver)
}
