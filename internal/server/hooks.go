package server

import (
	"net/http"
	"path/filepath"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
)

// handleHooks tells the UI whether Claude Code will send events: hooks installed, incomplete,
// missing or disabled with disableAllHooks. It only reads settings.json and returns event names
// and counts, never paths.
func (s *Server) handleHooks(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"state": "unknown", "installed": 0, "missing": []string{}, "disabled": false}
	dir, err := config.ClaudeDir()
	if err == nil {
		var inst, missing []string
		var disabled bool
		inst, missing, disabled, err = install.Status(filepath.Join(dir, "settings.json"))
		if err == nil {
			state := "ok"
			switch {
			case len(inst) == 0:
				state = "missing"
			case len(missing) > 0:
				state = "partial"
			}
			if missing == nil {
				missing = []string{}
			}
			out = map[string]any{"state": state, "installed": len(inst), "missing": missing, "disabled": disabled}
		}
	}
	// A read error is shown in the UI as "unknown"; it is not logged because the UI polls this.
	writeJSON(w, r, out)
}
