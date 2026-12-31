package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"

	"github.com/Faree2002/agent-huddle/internal/tasks"
)

// Plans: the user writes a request in the app window and Claude splits it into tasks for Codex. Only
// the window reaches these routes, and starting a plan still takes a yes in the app's dialog.

func (s *Server) handlePlanStart(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) || !s.sharingOn(w) {
		return
	}
	var in struct{ Prompt, Dir string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	_, err := s.Tasks.StartPlan(r.Context(), in.Prompt, in.Dir)
	s.taskError(w, err)
}

func (s *Server) handlePlanAction(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	var in struct {
		ID, Action string
		Rev        int
		Items      []tasks.Item
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 512<<10)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "edit":
		s.taskError(w, s.Tasks.EditPlan(in.ID, in.Rev, in.Items))
	case "approve":
		if s.sharingOn(w) {
			s.taskError(w, s.Tasks.ApprovePlan(r.Context(), in.ID, in.Rev))
		}
	case "reject":
		s.taskError(w, s.Tasks.RejectPlan(in.ID))
	case "cancel":
		s.taskError(w, s.Tasks.CancelPlan(in.ID))
	case "discard":
		s.taskError(w, s.Tasks.DiscardPlan(in.ID))
	default:
		http.Error(w, "acción desconocida", http.StatusBadRequest)
	}
}

func (s *Server) sharingOn(w http.ResponseWriter) bool {
	if !s.Cfg.TaskSharingEnabled() {
		http.Error(w, "el reparto de tareas está apagado", http.StatusConflict)
		return false
	}
	return true
}

// AnnouncePlan tells the user that a plan waits for them or has ended.
func (s *Server) AnnouncePlan(p tasks.Plan) {
	if s.Notify != nil && s.Cfg.NotificationsEnabled() {
		s.Notify(Notice{Task: true, Plan: p.State, Agent: "Claude", Project: filepath.Base(p.Repo)})
	}
}
