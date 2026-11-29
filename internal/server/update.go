package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/update"
)

// Updates is the consented update flow of the Windows app (update.Manager). nil when this process
// does not update itself (huddle serve, other systems): the UI then shows nothing.
type Updates interface {
	Status() update.Status
	Install() error
	Postpone()
	SetAuto(on bool) error
}

// unsupported is reported when there is no updater, or to a device on the LAN.
var unsupported = update.Status{State: "unsupported"}

// handleUpdateGet tells the UI whether a verified new version is waiting. Only this PC sees it.
func (s *Server) handleUpdateGet(w http.ResponseWriter, r *http.Request) {
	if s.Updates == nil || !isLoopback(r) {
		writeJSON(w, r, unsupported)
		return
	}
	writeJSON(w, r, s.Updates.Status())
}

// handleUpdatePost runs "Actualizar", "Posponer" or "No buscar actualizaciones" from the UI. Only
// from this PC and the app's own origin: a phone on the LAN must not install software on the PC.
func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) || !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	if s.Updates == nil {
		http.Error(w, "esta versión no se actualiza sola", http.StatusNotFound)
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	var err error
	switch in.Action {
	case "install":
		err = s.Updates.Install()
	case "postpone":
		s.Updates.Postpone()
	case "disable":
		err = s.Updates.SetAuto(false)
	case "enable":
		err = s.Updates.SetAuto(true)
	default:
		http.Error(w, "acción desconocida", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.Log.Printf("actualización (%s): %v", in.Action, err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, r, s.Updates.Status())
}
