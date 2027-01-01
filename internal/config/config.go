// Package config resolves Agent Huddle's local paths, port and ingest token.
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	DefaultPort = 7357
	appDirName  = "AgentHuddle"
)

// Config holds everything both the server and the hook forwarder need.
type Config struct {
	DataDir string `json:"-"`
	Port    int    `json:"port"`
	// Listen is the bind address. Default is loopback only.
	Listen string `json:"listen"`
	// RetentionDays: events and ended sessions older than this are deleted (default 30).
	RetentionDays int `json:"retention_days"`
	// UI holds the interface layout chosen in the web UI (Ajustes). nil = defaults.
	UI *UIPrefs `json:"ui,omitempty"`
	// AutoUpdate: the Windows app installs new releases by itself. nil = on; false turns it off.
	AutoUpdate *bool `json:"auto_update,omitempty"`
	// Notifications: the Windows app announces the agents that wait for the user. nil = on.
	Notifications *bool `json:"notifications,omitempty"`
	// TaskSharing: Claude may propose tasks for other AIs. Off unless the user turns it on.
	TaskSharing bool `json:"task_sharing,omitempty"`
	// GeminiWorker: Gemini may get tasks too. Off unless the user turns it on.
	GeminiWorker bool `json:"gemini_worker,omitempty"`
	// NanoBanana: Google's paid API may make images. Off unless the user turns it on. The key is not here.
	NanoBanana bool `json:"nano_banana,omitempty"`
	// TaskWorkers: who does each kind of work (code, text, image). Without one, the default of the
	// tasks applies.
	TaskWorkers map[string]string `json:"task_workers,omitempty"`
	// UpdateChannel: "stable" (final versions only) or "beta" (also prereleases). Empty = deduced
	// from the installed version, as before: a prerelease install stays in beta.
	UpdateChannel string `json:"update_channel,omitempty"`
}

// AutoUpdateEnabled reports whether the app should look for updates by itself (default: yes).
func (c *Config) AutoUpdateEnabled() bool {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.AutoUpdate == nil || *c.AutoUpdate
}

// SaveAutoUpdate writes "auto_update" into config.json (keeping every other key) and applies it.
func (c *Config) SaveAutoUpdate(on bool) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("auto_update", on); err != nil {
		return err
	}
	c.AutoUpdate = &on
	return nil
}

// NotificationsEnabled reports whether to announce the agents that wait for the user (default: yes).
func (c *Config) NotificationsEnabled() bool {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.Notifications == nil || *c.Notifications
}

// SaveNotifications writes "notifications" into config.json (keeping every other key) and applies it.
func (c *Config) SaveNotifications(on bool) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("notifications", on); err != nil {
		return err
	}
	c.Notifications = &on
	return nil
}

// TaskSharingEnabled reports whether Claude may propose tasks for other AIs (default: no).
func (c *Config) TaskSharingEnabled() bool {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.TaskSharing
}

// SaveTaskSharing writes "task_sharing" into config.json (keeping every other key) and applies it.
func (c *Config) SaveTaskSharing(on bool) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("task_sharing", on); err != nil {
		return err
	}
	c.TaskSharing = on
	return nil
}

// GeminiWorkerEnabled reports whether Gemini may get tasks (default: no).
func (c *Config) GeminiWorkerEnabled() bool {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.GeminiWorker
}

// SaveGeminiWorker writes "gemini_worker" into config.json (keeping every other key) and applies it.
func (c *Config) SaveGeminiWorker(on bool) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("gemini_worker", on); err != nil {
		return err
	}
	c.GeminiWorker = on
	return nil
}

// NanoBananaEnabled reports whether Nano Banana may get tasks (default: no).
func (c *Config) NanoBananaEnabled() bool {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.NanoBanana
}

// SaveNanoBanana writes "nano_banana" into config.json (keeping every other key) and applies it.
func (c *Config) SaveNanoBanana(on bool) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("nano_banana", on); err != nil {
		return err
	}
	c.NanoBanana = on
	return nil
}

// NanoBananaKey is the file with the user's Google key, encrypted by Windows.
func (c *Config) NanoBananaKey() string { return filepath.Join(c.DataDir, "nanobanana.key") }

// TaskWorker returns who the user chose for a kind of work, empty when they have not.
func (c *Config) TaskWorker(kind string) string {
	saveMu.Lock()
	defer saveMu.Unlock()
	return c.TaskWorkers[kind]
}

// SaveTaskWorker writes who does a kind of work into config.json (keeping every other key) and
// applies it. The caller checks the values.
func (c *Config) SaveTaskWorker(kind, worker string) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	next := map[string]string{kind: worker}
	for k, v := range c.TaskWorkers {
		if k != kind {
			next[k] = v
		}
	}
	if err := c.saveKey("task_workers", next); err != nil {
		return err
	}
	c.TaskWorkers = next
	return nil
}

// GeminiWorkerDir is where Google's program for Gemini and everything it keeps live.
func (c *Config) GeminiWorkerDir() string { return filepath.Join(c.DataDir, "gemini") }

// TasksDir is where the tasks and their copies of the projects are kept.
func (c *Config) TasksDir() string { return filepath.Join(c.DataDir, "tasks") }

// UpdatesDir is where downloaded installers are kept until they run.
func (c *Config) UpdatesDir() string { return filepath.Join(c.DataDir, "updates") }

// DataDir returns the per-user data directory.
// Windows: %LOCALAPPDATA%\AgentHuddle. Others: $XDG_DATA_HOME/agent-huddle or ~/.local/share/agent-huddle.
// AGENT_HUDDLE_HOME overrides everything (used by tests and portable installs).
func DataDir() (string, error) {
	if v := os.Getenv("AGENT_HUDDLE_HOME"); v != "" {
		return v, nil
	}
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return filepath.Join(v, appDirName), nil
		}
	}
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return filepath.Join(v, "agent-huddle"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "agent-huddle"), nil
}

// ClaudeDir returns Claude Code's config dir ($CLAUDE_CONFIG_DIR or ~/.claude).
func ClaudeDir() (string, error) {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude"), nil
}

// GeminiDir returns Gemini CLI's config dir (.gemini in $GEMINI_CLI_HOME or in the home).
func GeminiDir() (string, error) {
	home := os.Getenv("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		if home, err = os.UserHomeDir(); err != nil {
			return "", err
		}
	}
	return filepath.Join(home, ".gemini"), nil
}

// CopilotDir returns Copilot CLI's config dir ($COPILOT_HOME or ~/.copilot).
func CopilotDir() (string, error) {
	if v := os.Getenv("COPILOT_HOME"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".copilot"), nil
}

// CodexDir returns Codex's config dir ($CODEX_HOME or ~/.codex).
func CodexDir() (string, error) {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}

// Load reads config.json from the data dir, falling back to defaults. It never fails because the
// file is missing; the hook forwarder must stay cheap and silent.
func Load() (*Config, error) {
	dir, err := DataDir()
	if err != nil {
		return nil, err
	}
	c := &Config{DataDir: dir, Port: DefaultPort, Listen: "127.0.0.1"}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err == nil {
		if err := json.Unmarshal(StripBOM(b), c); err != nil {
			return nil, fmt.Errorf("config.json inválido: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if v := os.Getenv("AGENT_HUDDLE_PORT"); v != "" {
		var p int
		if _, err := fmt.Sscanf(v, "%d", &p); err == nil && p > 0 && p < 65536 {
			c.Port = p
		}
	}
	if c.Port <= 0 || c.Port > 65535 {
		c.Port = DefaultPort
	}
	if c.RetentionDays <= 0 {
		c.RetentionDays = 30
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1"
	}
	return c, nil
}

func (c *Config) DBPath() string   { return filepath.Join(c.DataDir, "huddle.db") }
func (c *Config) SpoolDir() string { return filepath.Join(c.DataDir, "spool") }

// SpoolDirs returns every folder where the hooks may have left events: SpoolDir and, on Windows,
// its private copies. Windows redirects what a packaged app (such as the Claude desktop app) and
// the programs it runs write in %LOCALAPPDATA% to a folder of that app, so a hook that believes it
// writes in SpoolDir leaves the event there.
func (c *Config) SpoolDirs() []string {
	dirs := []string{c.SpoolDir()}
	local := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || local == "" || !strings.EqualFold(filepath.Clean(c.DataDir), filepath.Join(local, appDirName)) {
		return dirs
	}
	apps, _ := os.ReadDir(filepath.Join(local, "Packages"))
	for _, a := range apps {
		d := filepath.Join(local, "Packages", a.Name(), "LocalCache", "Local", appDirName, "spool")
		if fi, err := os.Lstat(d); err == nil && fi.IsDir() {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func (c *Config) LogDir() string    { return filepath.Join(c.DataDir, "logs") }
func (c *Config) BackupDir() string { return filepath.Join(c.DataDir, "backups") }
func (c *Config) TokenPath() string { return filepath.Join(c.DataDir, "token") }
func (c *Config) IngestURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/api/ingest", c.Port)
}

// StripBOM removes the mark that Windows PowerShell and Notepad may put at the start of a UTF-8 file.
// JSON does not allow it.
func StripBOM(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }

// EnsureDirs creates the data and spool directories with user-only permissions.
func (c *Config) EnsureDirs() error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return err
	}
	return os.MkdirAll(c.SpoolDir(), 0o700)
}

// Token returns the ingest token, creating it on first use (server side).
func (c *Config) Token(create bool) (string, error) {
	b, err := os.ReadFile(c.TokenPath())
	if err == nil {
		t := strings.TrimSpace(string(b))
		if len(t) >= 32 {
			return t, nil
		}
	}
	if !create {
		if err == nil {
			err = errors.New("token inválido")
		}
		return "", err
	}
	if err := c.EnsureDirs(); err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	t := hex.EncodeToString(raw)
	if err := os.WriteFile(c.TokenPath(), []byte(t), 0o600); err != nil {
		return "", err
	}
	return t, nil
}
