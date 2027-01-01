package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
)

// feedbackKinds are the pages "Enviar comentarios" can open, and Google's about its AIs. The request only names one: the
// address is always built here, never taken from the client.
var feedbackKinds = map[string]bool{"bug": true, "idea": true, "security": true, "gemini-terms": true,
	"nanobanana-key": true, "nanobanana-prices": true, "nanobanana-terms": true}

// localPost accepts only same-origin JSON requests from this PC: a phone on the LAN must not open
// windows nor write files on it.
func (s *Server) localPost(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopback(r) || !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return false
	}
	return true
}

// handleFeedback opens the project's report page in the browser. Nothing is sent from here: the
// user writes the report there and decides whether to send it.
func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	var in struct {
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil || !feedbackKinds[in.Kind] {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if s.OpenFeedback == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	if err := s.OpenFeedback(in.Kind); err != nil {
		s.Log.Printf("comentarios: no se pudo abrir el navegador: %v", err)
		http.Error(w, "no se pudo abrir el navegador", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDiagnosticsExport writes the support zip on this PC ("huddle diagnostics --export"). It is
// never sent or attached: the user gets its path.
func (s *Server) handleDiagnosticsExport(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	if s.ExportDiagnostics == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	p, err := s.ExportDiagnostics()
	if err != nil {
		s.Log.Printf("diagnóstico: %v", err)
		http.Error(w, "no se pudo crear el diagnóstico", http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, map[string]string{"path": p, "name": filepath.Base(p)})
}
