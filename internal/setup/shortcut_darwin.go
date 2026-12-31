//go:build darwin

package setup

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Faree2002/agent-huddle/web"
)

const (
	ShortcutName = "Agent Huddle"
	bundleID     = "com.github.faree2002.agent-huddle"
)

// ShortcutsSupported reports whether this OS gets shortcuts.
const ShortcutsSupported = true

// appScript is the whole macOS app: it stays in the Dock while Huddle runs, opens the browser when
// it is opened again and stops Huddle with "Quit". It never stops a Huddle that it did not start.
const appScript = `global huddlePID

on launchHuddle()
	return do shell script %[1]s & " >/dev/null 2>&1 </dev/null & echo $!"
end launchHuddle

on isRunning()
	try
		return (do shell script "ps -o command= -p " & huddlePID) contains %[2]s
	on error
		return false
	end try
end isRunning

on run
	set huddlePID to "0"
	set huddlePID to launchHuddle()
end run

on reopen
	launchHuddle()
end reopen

on idle
	if not isRunning() then quit
	return 3
end idle

on quit
	if isRunning() then do shell script "kill " & huddlePID
	continue quit
end quit
`

// appPath is a variable of the user's home: no administrator permission is needed.
func appPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Applications", ShortcutName+".app"), nil
}

// CreateShortcuts builds the app in ~/Applications. It is made on this computer with the tools of
// macOS, so it is not a download that the system has to approve.
func CreateShortcuts(exe, args, workDir string) ([]string, error) {
	app, err := appPath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(app); err == nil && !isOurApp(app) {
		return nil, fmt.Errorf("ya hay otro programa en %s", app)
	}
	if err := os.MkdirAll(filepath.Dir(app), 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(app), ".agent-huddle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	built := filepath.Join(tmp, ShortcutName+".app")
	src := filepath.Join(tmp, "app.applescript")
	script := fmt.Sprintf(appScript, appleString(shellQuote(exe)+" "+args), appleString(exe))
	if err := os.WriteFile(src, []byte(script), 0o600); err != nil {
		return nil, err
	}
	if err := tool("osacompile", "-s", "-o", built, src); err != nil {
		return nil, err
	}
	plist := filepath.Join(built, "Contents", "Info.plist")
	if err := tool("plutil", "-replace", "CFBundleIdentifier", "-string", bundleID, plist); err != nil {
		return nil, err
	}
	_ = tool("plutil", "-remove", "CFBundleIconName", plist) // only in recent versions; it hides applet.icns
	res := filepath.Join(built, "Contents", "Resources")
	if icon, err := icns(); err == nil {
		_ = os.WriteFile(filepath.Join(res, "applet.icns"), icon, 0o644)
	}
	// The app would save its variables in its own script, which breaks its signature.
	if err := os.Chmod(filepath.Join(res, "Scripts", "main.scpt"), 0o444); err != nil {
		return nil, err
	}
	if err := tool("codesign", "--force", "--sign", "-", built); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(app); err != nil {
		return nil, err
	}
	if err := os.Rename(built, app); err != nil {
		return nil, err
	}
	return []string{app}, nil
}

// RemoveShortcuts deletes the app, only when Huddle made it.
func RemoveShortcuts() ([]string, error) {
	app, err := appPath()
	if err != nil {
		return nil, err
	}
	if !isOurApp(app) {
		return nil, nil
	}
	if err := os.RemoveAll(app); err != nil {
		return nil, err
	}
	return []string{app}, nil
}

// QuitApp closes the app if it is open, as "Quit" in the Dock does.
func QuitApp() error {
	app, err := appPath()
	if err != nil || !isOurApp(app) {
		return err
	}
	return tool("osascript", "-e", `if application id "`+bundleID+`" is running then tell application id "`+bundleID+`" to quit`)
}

func isOurApp(app string) bool {
	out, err := exec.Command("plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	return err == nil && strings.TrimSpace(string(out)) == bundleID
}

func tool(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, bytes.TrimSpace(out))
	}
	return nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// icns wraps the app's PNG icon in the format of macOS, which accepts PNG images as they are.
func icns() ([]byte, error) {
	png, err := web.Files.ReadFile("icon-512.png")
	if err != nil {
		return nil, err
	}
	if len(png) == 0 {
		return nil, errors.New("sin ícono")
	}
	var b bytes.Buffer
	b.WriteString("icns")
	_ = binary.Write(&b, binary.BigEndian, uint32(16+len(png)))
	b.WriteString("ic09") // 512×512
	_ = binary.Write(&b, binary.BigEndian, uint32(8+len(png)))
	b.Write(png)
	return b.Bytes(), nil
}
