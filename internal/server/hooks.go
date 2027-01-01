package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
)

// optionalHooks is the same report for a provider that needs no approval after installing.
func optionalHooks(t install.Target) map[string]any {
	out := map[string]any{"state": "unknown", "installed": 0, "missing": []string{}, "disabled": false}
	path, err := t.Path()
	if err != nil {
		return out
	}
	inst, missing, disabled, err := t.Status(path)
	if err != nil {
		return out
	}
	out["installed"] = len(inst)
	if missing != nil {
		out["missing"] = missing
	}
	switch {
	case len(inst) == 0:
		out["state"] = "missing"
		return out
	case len(missing) > 0:
		out["state"] = "partial"
	default:
		out["state"] = "ok"
	}
	out["disabled"] = disabled
	return out
}

// codexHooks is the same report for Codex, whose hooks are optional. "review" means that Codex will
// not run them until the user approves them.
func codexHooks() map[string]any {
	out := map[string]any{"state": "unknown", "installed": 0, "missing": []string{}, "disabled": false}
	path, err := install.Codex.Path()
	if err != nil {
		return out
	}
	inst, missing, _, err := install.Codex.Status(path)
	if err != nil {
		return out
	}
	out["installed"] = len(inst)
	if missing != nil {
		out["missing"] = missing
	}
	if len(inst) == 0 {
		out["state"] = "missing"
		return out
	}
	if len(missing) > 0 {
		out["state"] = "partial"
		return out
	}
	trust, err := install.ReadCodexTrust(path)
	if err != nil {
		return out
	}
	out["state"] = "ok"
	if len(trust.Pending) > 0 {
		out["state"] = "review"
	}
	out["disabled"] = trust.AllOff || len(trust.Off) > 0
	return out
}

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
	out["codex"] = codexHooks()
	for _, t := range []install.Target{install.Gemini, install.Copilot} {
		out[t.Provider] = optionalHooks(t)
	}
	detected := map[string]bool{}
	for _, t := range install.Targets {
		detected[t.Provider] = t.Detected()
	}
	out["detected"] = detected
	// A read error is shown in the UI as "unknown"; it is not logged because the UI polls this.
	writeJSON(w, r, out)
}

// handleHooksChange connects or disconnects one provider from Ajustes → Proveedores. Without
// "apply" it only says what would change, which is what the user confirms.
func (s *Server) handleHooksChange(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	var in struct {
		Provider string `json:"provider"`
		Remove   bool   `json:"remove"`
		Apply    bool   `json:"apply"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if _, ok := install.TargetFor(in.Provider); !ok {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if s.ChangeHooks == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	s.repairMu.Lock()
	text, err := s.ChangeHooks(in.Provider, in.Remove, in.Apply)
	s.repairMu.Unlock()
	if err != nil {
		s.Log.Printf("hooks de %s: %v", in.Provider, err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if in.Apply {
		s.Log.Printf("hooks de %s: %s", in.Provider, text)
	}
	writeJSON(w, r, map[string]any{"text": text})
}
