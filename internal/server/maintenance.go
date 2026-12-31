package server

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"

	"github.com/Faree2002/agent-huddle/internal/store"
)

// DoctorItem is one line of the review in Ajustes → Revisar y reparar.
type DoctorItem struct {
	Level string `json:"level"` // ok, info or fail
	Area  string `json:"area"`
	Text  string `json:"text"`
	Hint  string `json:"hint,omitempty"` // what to do by hand, when there is no repair
	// Repair is what POST /api/doctor/fix accepts to fix it ("" = nothing automatic), and Preview
	// says exactly what would change.
	Repair  string `json:"repair,omitempty"`
	Preview string `json:"preview,omitempty"`
}

// repairKinds are the repairs the UI can ask for, one at a time.
var repairKinds = map[string]bool{"hooks": true, "disabled": true, "spool": true}

// RestoreNote is the outcome of the restore that made the app start again.
type RestoreNote struct {
	Name  string `json:"name"`
	Error string `json:"error,omitempty"`
}

// handleBackups lists the copies that can be restored. Only for this PC.
func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	l, err := store.ListBackups(s.Cfg.BackupDir())
	if err != nil {
		s.Log.Printf("copias de seguridad: %v", err)
		http.Error(w, "no se pudieron leer las copias", http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, map[string]any{"backups": l, "can_restore": s.RestoreBackup != nil, "last": s.LastRestore})
}

// handleRestore checks the chosen copy while the app is still open and then asks the app to close,
// restore it and open again. The request only names a copy from handleBackups, never a path.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	if s.RestoreBackup == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	l, err := store.ListBackups(s.Cfg.BackupDir())
	if err != nil {
		http.Error(w, "no se pudieron leer las copias", http.StatusInternalServerError)
		return
	}
	for _, b := range l {
		if b.Name != in.Name {
			continue
		}
		p := filepath.Join(s.Cfg.BackupDir(), b.Name)
		if err := store.CheckBackup(p); err != nil {
			s.Log.Printf("restaurar %s: %v", b.Name, err)
			http.Error(w, "la copia no se puede usar", http.StatusUnprocessableEntity)
			return
		}
		if err := s.RestoreBackup(p); err != nil {
			s.Log.Printf("restaurar %s: %v", b.Name, err)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	http.Error(w, "copia desconocida", http.StatusNotFound)
}

// handleDoctor reviews the installation ("huddle doctor"). It changes nothing.
func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	if s.Doctor == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	writeJSON(w, r, map[string]any{"items": s.Doctor()})
}

// handleDoctorFix runs the one repair the user confirmed and reviews again.
func (s *Server) handleDoctorFix(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	var in struct {
		Repair string `json:"repair"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256)).Decode(&in); err != nil || !repairKinds[in.Repair] {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if s.Doctor == nil || s.Repair == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	s.repairMu.Lock()
	out := s.Repair(in.Repair)
	s.repairMu.Unlock()
	s.Log.Printf("reparar (%s): %s", in.Repair, out)
	writeJSON(w, r, map[string]any{"output": out, "items": s.Doctor()})
}
