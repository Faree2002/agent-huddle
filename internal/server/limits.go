package server

import (
	"net/http"
	"time"

	"github.com/Faree2002/agent-huddle/internal/limits"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/providers/codex"
)

// handleLimits returns, per provider, the last limits it reported and the last time a session was
// stopped by one. A provider with neither is left out: "no data" is never a number.
func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		Reading *limits.Reading `json:"reading,omitempty"`
		HitAt   int64           `json:"hit_at,omitempty"`
		HitOver bool            `json:"hit_over,omitempty"` // the provider finished a turn afterwards
	}
	hits, err := s.Store.LimitHits()
	if err != nil {
		s.Log.Printf("límites: %v", err)
		http.Error(w, "no se pudieron leer los límites", http.StatusInternalServerError)
		return
	}
	out := map[string]entry{}
	for _, a := range providers.All() {
		id := a.Info().ID
		rd, err := limits.Load(s.Cfg.DataDir, id)
		if err != nil {
			s.Log.Printf("%v", err)
		}
		if h := hits[id]; rd != nil || h.At > 0 {
			out[id] = entry{rd, h.At, h.Over}
		}
	}
	writeJSON(w, r, out)
}

// handleCodexLimits asks Codex now. Only when the user presses the button on this PC: it makes a
// request to OpenAI with the user's session.
func (s *Server) handleCodexLimits(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	if !s.codexAsk.TryLock() {
		http.Error(w, "ya hay una consulta en curso", http.StatusConflict)
		return
	}
	defer s.codexAsk.Unlock()
	rd, err := limits.Codex(r.Context(), time.Now)
	if err == nil {
		err = limits.Save(s.Cfg.DataDir, codex.ID, *rd)
	}
	if err != nil {
		s.Log.Printf("límites de Codex: %v", err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, r, rd)
}
