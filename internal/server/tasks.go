package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/tasks"
)

// Tasks for Codex. Two callers use these routes: the app window (same origin, on this PC) and
// `huddle mcp`, which Claude runs (the ingest token). Claude's can only propose and read a result.
// A program on this PC can forge an Origin, so approving, enabling and deleting work go through a
// native dialog of the app: a request opens it but cannot answer it.

func (s *Server) tasksReady(w http.ResponseWriter) bool {
	if s.Tasks == nil {
		http.Error(w, "las tareas para Codex solo están disponibles en la app de Windows", http.StatusNotImplemented)
		return false
	}
	return true
}

func (s *Server) taskError(w http.ResponseWriter, err error) {
	var ue tasks.UserError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, tasks.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.As(err, &ue):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		s.Log.Printf("tareas: %v", err)
		http.Error(w, "no se pudo completar; el detalle está en huddle.log", http.StatusInternalServerError)
	}
}

// handleTasks lists the tasks for the app window. Their text is content, so a phone never gets it.
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": s.Tasks != nil && isLoopback(r), "on": false, "tasks": []tasks.Task{}}
	if s.Tasks != nil && isLoopback(r) {
		out["on"], out["tasks"], out["command"] = s.Cfg.TaskSharingEnabled(), s.Tasks.List(), s.MCPCommand
	}
	writeJSON(w, r, out)
}

func (s *Server) handleTaskAction(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	var in struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "approve":
		if !s.Cfg.TaskSharingEnabled() {
			http.Error(w, "el reparto de tareas está apagado", http.StatusConflict)
			return
		}
		s.taskError(w, s.Tasks.Approve(r.Context(), in.ID))
	case "reject":
		s.taskError(w, s.Tasks.Reject(in.ID))
	case "cancel":
		s.taskError(w, s.Tasks.Cancel(in.ID))
	case "discard":
		s.taskError(w, s.Tasks.Discard(r.Context(), in.ID))
	default:
		http.Error(w, "acción desconocida", http.StatusBadRequest)
	}
}

func (s *Server) handleTaskPatch(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		http.Error(w, "solo desde esta PC", http.StatusForbidden)
		return
	}
	if !s.tasksReady(w) {
		return
	}
	b, err := s.Tasks.Patch(r.PathValue("id"))
	if err != nil {
		s.taskError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// handleTasksEnable turns the feature on (after a dialog) or off.
func (s *Server) handleTasksEnable(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil || in.On == nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if *in.On && !s.Cfg.TaskSharingEnabled() && !s.Tasks.Ask("Agent Huddle: reparto de tareas", enableText) {
		s.taskError(w, tasks.ErrDeclined)
		return
	}
	s.taskError(w, s.Cfg.SaveTaskSharing(*in.On))
}

const enableText = "¿Permitir que Claude te proponga tareas para Codex?\n\n" +
	"• Cada tarea espera tu aprobación en un cuadro como este.\n" +
	"• Gasta uso de tu cuenta de Codex, y algunos tokens de Claude.\n" +
	"• Codex trabaja en una copia aparte: tu proyecto no cambia.\n" +
	"• Codex puede leer otros archivos de esta PC y usar la red.\n\n" +
	"Se apaga cuando quieras."

// fromClaude admits only `huddle mcp` running on this PC.
func (s *Server) fromClaude(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopback(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Huddle-Token")), []byte(s.Token)) != 1 {
		http.Error(w, "token inválido", http.StatusUnauthorized)
		return false
	}
	if !s.tasksReady(w) {
		return false
	}
	if !s.Cfg.TaskSharingEnabled() {
		http.Error(w, "el reparto de tareas está apagado: se enciende en Agent Huddle, Ajustes, Reparto de tareas", http.StatusConflict)
		return false
	}
	return true
}

func (s *Server) handleTaskPropose(w http.ResponseWriter, r *http.Request) {
	if !s.fromClaude(w, r) {
		return
	}
	var in struct{ Title, Prompt, Mode, Dir string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	t, err := s.Tasks.Propose(r.Context(), in.Title, in.Prompt, in.Mode, in.Dir)
	if err != nil {
		s.taskError(w, err)
		return
	}
	if s.Notify != nil && s.Cfg.NotificationsEnabled() {
		go s.Notify(Notice{Task: true, Agent: "Codex", Project: filepath.Base(t.Repo)})
	}
	writeJSON(w, r, map[string]string{"id": t.ID, "state": t.State})
}

// handleTaskResult gives Claude the outcome, not the changes: those are for the user to review.
func (s *Server) handleTaskResult(w http.ResponseWriter, r *http.Request) {
	if !s.fromClaude(w, r) {
		return
	}
	t, err := s.Tasks.Get(r.PathValue("id"))
	if err != nil {
		s.taskError(w, err)
		return
	}
	writeJSON(w, r, map[string]any{"id": t.ID, "state": t.State, "summary": t.Summary, "error": strings.TrimSpace(t.Error),
		"stat": t.Stat, "blocked": t.Blocked})
}

// WatchTasks tells the open windows that a task changed; they ask for the list again.
func (s *Server) WatchTasks(tasks.Task) { s.hub.publish([]byte(`{"tasks":true}`)) }
