package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/gemini"
	"github.com/Faree2002/agent-huddle/internal/tasks"
)

// Tasks for other AIs. Two callers use these routes: the app window (same origin, on this PC) and
// `huddle mcp`, which Claude runs (the ingest token). Claude's can only propose and read a result.
// A program on this PC can forge an Origin, so approving, enabling and deleting work go through a
// native dialog of the app: a request opens it but cannot answer it.

func (s *Server) tasksReady(w http.ResponseWriter) bool {
	if s.Tasks == nil {
		http.Error(w, "las tareas solo están disponibles en la app de Windows", http.StatusNotImplemented)
		return false
	}
	return true
}

func (s *Server) taskError(w http.ResponseWriter, err error) {
	var ue tasks.UserError
	var ge gemini.UserError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, tasks.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.As(err, &ue), errors.As(err, &ge):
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

		kinds := []map[string]any{}
		for _, k := range tasks.Kinds {
			can := slices.DeleteFunc(slices.Clone(tasks.Names), func(id string) bool { return !tasks.Can(id, k) })
			kinds = append(kinds, map[string]any{"kind": k, "choice": s.Tasks.Choice(k), "can": can})
		}
		out["kinds"] = kinds
		if s.Gemini != nil {
			out["gemini"] = s.Gemini.Status()
		}
		if s.NanoBanana != nil {
			out["nanobanana"] = s.NanoBanana.Status()
		}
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
		Worker string `json:"worker"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "approve":
		if s.sharingOn(w) {
			s.taskError(w, s.Tasks.Approve(r.Context(), in.ID))
		}
	case "assign":
		s.taskError(w, s.Tasks.Assign(in.ID, in.Worker))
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

// handleTaskNew records a task written in the app window. It starts nothing: the window then asks to
// approve it, like any other.
func (s *Server) handleTaskNew(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) || !s.sharingOn(w) {
		return
	}
	var in struct{ Prompt, Mode, Dir, Worker, Kind string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	t, err := s.Tasks.Order(r.Context(), in.Prompt, in.Mode, in.Dir, in.Worker, in.Kind)
	if err != nil {
		s.taskError(w, err)
		return
	}
	writeJSON(w, r, map[string]string{"id": t.ID})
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

// handleTaskImage shows the picture Nano Banana made.
func (s *Server) handleTaskImage(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		http.Error(w, "solo desde esta PC", http.StatusForbidden)
		return
	}
	if !s.tasksReady(w) {
		return
	}
	file, err := s.Tasks.ImageFile(r.PathValue("id"))
	var b []byte
	if err == nil {
		b, err = os.ReadFile(file)
	}
	if err != nil {
		s.taskError(w, err)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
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
	if !*in.On && s.Gemini != nil {
		s.Gemini.Cancel() // a download or a sign-in nobody is waiting for
	}
	s.taskError(w, s.Cfg.SaveTaskSharing(*in.On))
}

// handleTaskKinds keeps who does a kind of work, when the request names one, and says which of the
// chosen AIs cannot start now. It starts nothing: each task still waits for the dialog, which names
// who does it.
func (s *Server) handleTaskKinds(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	var in struct{ Kind, Worker string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if in.Kind != "" || in.Worker != "" {
		err := tasks.CheckChoice(in.Kind, in.Worker)
		if err == nil {
			err = s.Cfg.SaveTaskWorker(in.Kind, in.Worker)
		}
		if err != nil {
			s.taskError(w, err)
			return
		}
	}
	writeJSON(w, r, map[string]any{"problems": s.Tasks.CheckChoices(r.Context())})
}

const enableText = "¿Activar las tareas para Codex y Gemini?\n\n" +
	"• Las escribís vos en Tareas, o las propone Claude desde sus propias sesiones: Agent Huddle no lo inicia.\n" +
	"• Cada tarea espera tu aprobación en un cuadro como este.\n" +
	"• Cada tarea gasta uso de la IA que la hace; si la propone Claude, también de su sesión.\n" +
	"• Trabajan en una copia aparte: tu proyecto no cambia.\n" +
	"• Las IAs se equivocan: revisá los cambios antes de usarlos.\n" +
	"• Codex puede leer otros archivos de esta PC y usar la red.\n" +
	"• Gemini y Nano Banana se activan por separado.\n\n" +
	"Se apaga cuando quieras."

// handleGemini turns Gemini on as a worker, or off. What downloads, signs in or deletes is first
// asked in a dialog of the app.
func (s *Server) handleGemini(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	if s.Gemini == nil {
		http.Error(w, "Gemini no está disponible", http.StatusNotImplemented)
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "start":
		if !s.sharingOn(w) {
			return
		}
		if !s.Cfg.GeminiWorkerEnabled() && !s.Tasks.Ask("Agent Huddle: usar Gemini", geminiText) {
			s.taskError(w, tasks.ErrDeclined)
			return
		}
		s.taskError(w, s.Gemini.Start())
	case "cancel":
		s.Gemini.Cancel()
		w.WriteHeader(http.StatusNoContent)
	case "off":
		s.taskError(w, s.Gemini.TurnOff())
	case "remove":
		if s.Tasks.Busy() {
			s.taskError(w, tasks.ErrBusy)
			return
		}
		if !s.Tasks.Ask("Agent Huddle: borrar Gemini", "¿Borrar de esta PC el programa de Google y cerrar su sesión?\n\n"+
			"Si usás Antigravity con la misma cuenta por fuera de Agent Huddle, puede pedirte entrar de nuevo. Las tareas que hizo quedan.") {
			s.taskError(w, tasks.ErrDeclined)
			return
		}
		s.taskError(w, s.Gemini.Remove(r.Context()))
	default:
		http.Error(w, "acción desconocida", http.StatusBadRequest)
	}
}

const geminiText = "¿Usar Gemini para algunas tareas?\n\n" +
	"• Se baja el programa oficial de Google, Antigravity CLI (337 MB), y se abre tu navegador para que inicies sesión. Agent Huddle no ve tu contraseña.\n" +
	"• Trabaja encerrado en una copia del proyecto y sin Internet, pero ese encierro es menos firme que el de Codex. Agent Huddle controla cada acción y lo corta si algo no pasó por ese control.\n" +
	"• Google recibe lo que lee del proyecto y la ruta de la carpeta, que incluye tu usuario de Windows. Según tu cuenta, su personal puede verlos y Google puede usarlos para mejorar sus productos: no lo uses con datos confidenciales. Cómo cambiarlo está en sus términos: antigravity.google/terms\n" +
	"• El cupo gratuito es chico: alcanza para pocas tareas por semana.\n" +
	"• Cada tarea sigue esperando tu aprobación.\n\n" +
	"Se apaga o se borra cuando quieras, en Ajustes."

// handleNanoBanana keeps the user's Google key and turns the images it pays for on or off. Turning them
// on is first asked in a dialog, and each image in its own. The key never goes back to the window.
func (s *Server) handleNanoBanana(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) || !s.tasksReady(w) {
		return
	}
	if s.NanoBanana == nil {
		http.Error(w, "Nano Banana no está disponible", http.StatusNotImplemented)
		return
	}
	var in struct{ Action, Key string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	switch in.Action {
	case "key", "start":
		if !s.sharingOn(w) {
			return
		}
		if !s.Tasks.Ask("Agent Huddle: usar Nano Banana", nanoBananaText) {
			s.taskError(w, tasks.ErrDeclined)
			return
		}
		if in.Action == "start" {
			s.taskError(w, s.NanoBanana.Start())
			return
		}
		s.taskError(w, s.NanoBanana.SaveKey(r.Context(), in.Key))
	case "off":
		s.taskError(w, s.Cfg.SaveNanoBanana(false))
	case "remove":
		s.taskError(w, s.NanoBanana.Remove())
	default:
		http.Error(w, "acción desconocida", http.StatusBadRequest)
	}
}

const nanoBananaText = "¿Usar Nano Banana para hacer imágenes?\n\n" +
	"• CUESTA PLATA: unos US$ 0,04 por imagen (precio de enero de 2027: puede cambiar). Google se los cobra a la cuenta de tu clave. No tiene cupo gratuito y no lo cubre ningún plan de la app Gemini, tampoco el de estudiantes.\n" +
	"• Agent Huddle no pone un tope de gasto: podés poner alertas de facturación en Google Cloud.\n" +
	"• Google recibe el texto de cada pedido, ningún archivo del proyecto.\n" +
	"• Sus términos piden ser mayor de 18 años y que el uso sea profesional o comercial, no personal: ai.google.dev/gemini-api/terms\n" +
	"• La clave queda en esta PC, cifrada con tu usuario de Windows. Otro programa abierto con tu usuario podría leerla.\n" +
	"• Cada imagen sigue esperando tu aprobación, con su costo.\n\n" +
	"Se apaga, o se borra la clave, cuando quieras en Ajustes."

func (s *Server) sharingOn(w http.ResponseWriter) bool {
	if !s.Cfg.TaskSharingEnabled() {
		http.Error(w, "el reparto de tareas está apagado", http.StatusConflict)
		return false
	}
	return true
}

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
	var in struct{ Title, Prompt, Mode, Dir, Worker, Kind string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	t, err := s.Tasks.Propose(r.Context(), in.Title, in.Prompt, in.Mode, in.Dir, in.Worker, in.Kind)
	if err != nil {
		s.taskError(w, err)
		return
	}
	if s.Notify != nil && s.Cfg.NotificationsEnabled() {
		go s.Notify(Notice{Task: true, Agent: tasks.WorkerName(t.Worker), Project: filepath.Base(t.Repo)})
	}
	writeJSON(w, r, map[string]string{"id": t.ID, "state": t.State})
}

// handleTaskResult gives Claude the outcome, not the changes: those are for the user to review.
func (s *Server) handleTaskResult(w http.ResponseWriter, r *http.Request) {
	if !s.fromClaude(w, r) {
		return
	}
	t, err := s.Tasks.Get(r.PathValue("id"))
	if err == nil && t.FromApp { // between the user and its worker
		err = tasks.ErrNotFound
	}
	if err != nil {
		s.taskError(w, err)
		return
	}
	writeJSON(w, r, map[string]any{"id": t.ID, "state": t.State, "summary": t.Summary, "error": strings.TrimSpace(t.Error),
		"stat": t.Stat, "blocked": t.Blocked, "worker": t.Worker})
}

// WatchTasks tells the open windows that a task changed; they ask for the list again.
func (s *Server) WatchTasks(tasks.Task) { s.hub.publish([]byte(`{"tasks":true}`)) }
