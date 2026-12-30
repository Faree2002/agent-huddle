package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrStatusLineTaken means that the user already has a status line of their own.
var ErrStatusLineTaken = errors.New("ya tenés una barra de estado propia en Claude Code; Agent Huddle no la cambia")

const statusLineArgs = "statusline " + Marker

func ourStatusLine(raw json.RawMessage) bool {
	var s struct {
		Command string `json:"command"`
	}
	return json.Unmarshal(raw, &s) == nil && strings.HasSuffix(s.Command, " "+statusLineArgs)
}

// SetStatusLine makes Claude Code hand its status line data, which includes the plan's limits, to
// Huddle. It only takes a free status line, and only removes its own.
func SetStatusLine(settingsPath, exe string, on, dryRun bool) (*Result, error) {
	return modifyRoot(settingsPath, dryRun, func(root, _ *ordered, r *Result) error {
		cur, has := root.vals["statusLine"]
		if has && string(bytes.TrimSpace(cur)) == "null" {
			has = false
		}
		if !on {
			if has && ourStatusLine(cur) {
				root.delete("statusLine")
				r.Removed = append(r.Removed, "statusLine")
			}
			return nil
		}
		if has && !ourStatusLine(cur) {
			return ErrStatusLineTaken
		}
		if dir, name := filepath.Split(exe); strings.EqualFold(name, "huddlew.exe") {
			exe = dir + "huddle.exe" // its output is the text of the bar
		}
		// Claude Code uses Git Bash or PowerShell; forward slashes work in both.
		cmd, err := shellCommand(runtime.GOOS, exe, statusLineArgs, shortPath)
		if err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			cmd = strings.ReplaceAll(cmd, `\`, "/")
		}
		want, err := json.Marshal(map[string]string{"type": "command", "command": cmd})
		if err != nil {
			return err
		}
		if has && bytes.Equal(compact(cur), want) {
			return nil
		}
		root.set("statusLine", want)
		if has {
			r.Updated = append(r.Updated, "statusLine")
		} else {
			r.Added = append(r.Added, "statusLine")
		}
		return nil
	})
}

func compact(raw json.RawMessage) []byte {
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	b, _ := json.Marshal(m)
	return b
}
