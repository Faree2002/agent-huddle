//go:build windows

package setup

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

// ShortcutName is the file name (without .lnk) on the Desktop and in the Start menu.
const ShortcutName = "Agent Huddle"

// psQuote returns s as a single-quoted PowerShell literal.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// runPS runs a PowerShell script without showing a window. The script is passed with
// -EncodedCommand so paths with spaces or quotes cannot break it.
func runPS(script string) (string, error) {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("powershell: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// CreateShortcuts writes "Agent Huddle.lnk" on the Desktop (the real one, which may live in
// OneDrive: [Environment]::GetFolderPath('Desktop') resolves it) and in the Start menu.
// It returns the paths written.
func CreateShortcuts(exe, args, workDir string) ([]string, error) {
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$ws = New-Object -ComObject WScript.Shell
foreach ($dir in @([Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs'))) {
  if (-not $dir) { continue }
  $p = Join-Path $dir (%s + '.lnk')
  $s = $ws.CreateShortcut($p)
  $s.TargetPath = %s
  $s.Arguments = %s
  $s.WorkingDirectory = %s
  $s.IconLocation = %s + ',0'
  $s.Description = 'Agent Huddle: consola local de agentes de IA'
  $s.Save()
  Write-Output $p
}`, psQuote(ShortcutName), psQuote(exe), psQuote(args), psQuote(workDir), psQuote(exe))
	out, err := runPS(script)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			paths = append(paths, l)
		}
	}
	return paths, nil
}

// RemoveShortcuts deletes the shortcuts created by CreateShortcuts, if present.
func RemoveShortcuts() ([]string, error) {
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
foreach ($dir in @([Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs'))) {
  if (-not $dir) { continue }
  $p = Join-Path $dir (%s + '.lnk')
  if (Test-Path -LiteralPath $p) { Remove-Item -LiteralPath $p; Write-Output $p }
}`, psQuote(ShortcutName))
	out, err := runPS(script)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			paths = append(paths, l)
		}
	}
	return paths, nil
}

// ShortcutsSupported reports whether this OS gets shortcuts.
const ShortcutsSupported = true
