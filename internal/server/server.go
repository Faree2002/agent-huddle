// Package server exposes the ingest endpoint, the JSON API, the live SSE stream and the embedded UI.
package server

import (
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/gemini"
	"github.com/Faree2002/agent-huddle/internal/nanobanana"
	"github.com/Faree2002/agent-huddle/internal/pipeline"
	"github.com/Faree2002/agent-huddle/internal/proc"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/sanitize"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/internal/tasks"
)

const maxBody = pipeline.MaxPayload + 64<<10

// Server wires everything together.
type Server struct {
	Cfg     *config.Config
	Store   *store.Store
	Token   string
	Static  fs.FS
	Version string
	Log     *log.Logger

	hub        *hub
	uiMu       sync.Mutex
	codexAsk   sync.Mutex // one query to Codex at a time
	logMu      sync.Mutex
	rejectSeen map[string]int
	stopOnce   sync.Once
	stop       chan struct{}
	// LAN is nil unless network access was explicitly enabled (serve --lan).
	LAN *LAN
	// Updates is set by the Windows app before Run; nil = no update notice in the UI.
	Updates Updates
	// OpenFeedback opens the report page of that kind (feedbackKinds) in the browser, and
	// ExportDiagnostics writes the support zip and returns its path. nil = not available.
	OpenFeedback      func(kind string) error
	ExportDiagnostics func() (string, error)
	// Doctor reviews the installation and Repair runs one confirmed repair (repairKinds), returning
	// what it did. RestoreBackup closes the app, restores that copy and opens it again; only the
	// Windows app sets it, because it owns the database. LastRestore is how that went.
	Doctor func() []DoctorItem
	Repair func(kind string) string
	// ChangeHooks connects a provider or, with remove, disconnects it; without apply it only
	// describes the change.
	ChangeHooks   func(provider string, remove, apply bool) (string, error)
	RestoreBackup func(path string) error
	LastRestore   *RestoreNote
	repairMu      sync.Mutex // one repair at a time
	// Tasks are the ones Claude proposes for other AIs; only the Windows app sets it (before Run),
	// because the approval is a dialog of the app.
	Tasks *tasks.Manager
	// Gemini turns Google's program on and off as a worker of the tasks; nil when not available.
	Gemini *gemini.Tool
	// NanoBanana makes images with the user's key; nil when not available.
	NanoBanana *nanobanana.Tool
	// Command is how to run huddle from a terminal; the UI shows it in its instructions.
	Command string
	// MCPCommand is what the user runs once to connect Claude with the tasks.
	MCPCommand string
	// Notify shows a desktop notification; only the Windows app sets it (before Run). It must not block.
	Notify  func(Notice)
	notices noticeState
	// lanAddrs lists the PC's private addresses for the pairing QR (LANAddrs; replaced in tests).
	lanAddrs func() []string
	// LostGrace: a session is only marked lost if its process is gone AND it was quiet this long.
	LostGrace time.Duration

	// ingestFn stores one spooled envelope (s.ingest; replaced in tests).
	ingestFn func(core.Envelope, string) error
	// drainMu keeps spool drains from overlapping; spoolFails counts failures per file (under drainMu).
	drainMu    sync.Mutex
	spoolDirs  []string // see Config.SpoolDirs; looked up again every spoolLookup (under drainMu)
	spoolLook  time.Time
	spoolFails map[string]int
}

// maxSpoolAttempts: a spooled file that fails this many times for its own reasons (not a
// storage outage) is moved to spool/bad so it cannot hold up the files behind it.
const maxSpoolAttempts = 3

func init() {
	// Go's mime table does not know the web app manifest extension.
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

func New(cfg *config.Config, st *store.Store, token string, static fs.FS, version string, lg *log.Logger) *Server {
	if lg == nil {
		lg = log.New(os.Stderr, "huddle ", log.LstdFlags)
	}
	s := &Server{Cfg: cfg, Store: st, Token: token, Static: static, Version: version, Log: lg,
		hub: newHub(), stop: make(chan struct{}), LostGrace: 20 * time.Second, rejectSeen: map[string]int{},
		spoolFails: map[string]int{}}
	s.ingestFn = s.ingest
	s.notices = newNoticeState()
	s.lanAddrs = LANAddrs
	return s
}

// Handler builds the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/ingest", s.handleIngest)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("GET /api/stream", s.handleStream)
	mux.HandleFunc("POST /api/agents/label", s.handleLabel)
	mux.HandleFunc("POST /api/sessions/focus", s.handleFocus)
	mux.HandleFunc("GET /api/ui", s.handleUIGet)
	mux.HandleFunc("POST /api/ui", s.handleUISet)
	mux.HandleFunc("GET /api/providers", s.handleProviders)
	mux.HandleFunc("GET /api/diagnostics", s.handleDiagnostics)
	mux.HandleFunc("GET /api/hooks", s.handleHooks)
	mux.HandleFunc("POST /api/hooks", s.handleHooksChange)
	mux.HandleFunc("GET /api/limits", s.handleLimits)
	mux.HandleFunc("POST /api/limits/codex", s.handleCodexLimits)
	mux.HandleFunc("GET /api/tasks", s.handleTasks)
	mux.HandleFunc("POST /api/tasks", s.handleTaskAction)
	mux.HandleFunc("GET /api/tasks/{id}/patch", s.handleTaskPatch)
	mux.HandleFunc("POST /api/tasks/enable", s.handleTasksEnable)
	mux.HandleFunc("POST /api/tasks/new", s.handleTaskNew)
	mux.HandleFunc("POST /api/tasks/kinds", s.handleTaskKinds)
	mux.HandleFunc("POST /api/tasks/gemini", s.handleGemini)
	mux.HandleFunc("POST /api/tasks/nanobanana", s.handleNanoBanana)
	mux.HandleFunc("GET /api/tasks/{id}/image", s.handleTaskImage)
	mux.HandleFunc("POST /api/tasks/propose", s.handleTaskPropose)
	mux.HandleFunc("GET /api/tasks/{id}/result", s.handleTaskResult)
	mux.HandleFunc("POST /api/backup", s.handleBackup)
	mux.HandleFunc("GET /api/backups", s.handleBackups)
	mux.HandleFunc("POST /api/restore", s.handleRestore)
	mux.HandleFunc("GET /api/notify", s.handleNotifyGet)
	mux.HandleFunc("POST /api/notify", s.handleNotifySet)
	mux.HandleFunc("POST /api/doctor", s.handleDoctor)
	mux.HandleFunc("POST /api/doctor/fix", s.handleDoctorFix)
	mux.HandleFunc("POST /api/feedback", s.handleFeedback)
	mux.HandleFunc("POST /api/diagnostics/export", s.handleDiagnosticsExport)
	mux.HandleFunc("GET /api/update", s.handleUpdateGet)
	mux.HandleFunc("POST /api/update", s.handleUpdatePost)
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("GET /api/lan", s.handleLANState)
	mux.HandleFunc("POST /api/lan/rotate", s.handleLANRotate)
	mux.HandleFunc("POST /api/lan/revoke", s.handleLANRevoke)
	mux.HandleFunc("POST /api/lan/pair", s.handleLANPair)
	mux.HandleFunc("GET /pair", s.handlePair)
	if s.Static != nil {
		static, err := newStaticFS(s.Static)
		if err != nil {
			s.Log.Printf("interfaz: %v", err)
		} else {
			mux.Handle("GET /", static)
		}
	}
	return s.guard(mux)
}

// guard blocks DNS-rebinding (Host check) and sets defensive headers.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			http.Error(w, "host no permitido", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if !isLoopback(r) && !s.lanGate(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(host string) bool {
	h, port, err := net.SplitHostPort(host)
	if err != nil {
		h, port = host, ""
	}
	if port != "" && port != strconv.Itoa(s.Cfg.Port) {
		return false
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	switch h {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	// With LAN access on, the phone uses the PC's private IP as Host. A literal private IP is
	// safe against DNS rebinding (that attack needs a domain name in Host).
	if s.LAN != nil {
		if ip := net.ParseIP(h); ip != nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			return true
		}
	}
	return false
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]any{"ok": true, "app": "agent-huddle", "version": s.Version,
		// The UI shows "Ir a la sesión" only where it can work: on this PC (not a phone) on Windows.
		"can_focus": proc.FocusSupported && isLoopback(r),
		// local: this PC, not a phone; PC-only actions such as the backup button depend on it.
		"local": isLoopback(r)})
}

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	got := r.Header.Get("X-Huddle-Token")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) != 1 {
		http.Error(w, "token inválido", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		http.Error(w, "lectura", http.StatusBadRequest)
		return
	}
	var env core.Envelope
	if err := json.Unmarshal(body, &env); err != nil || len(env.Payload) == 0 {
		http.Error(w, "envelope inválido", http.StatusBadRequest)
		return
	}
	if err := s.ingest(env, core.OriginLive); err != nil {
		// Storage failure: answer an error so the hook spools the event for a later retry.
		s.Log.Printf("ingesta: %v", err)
		http.Error(w, "error interno", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ingest runs the envelope through the pipeline. Rejected envelopes are recorded (metadata only)
// and are NOT an error: retrying them would not help. Only storage failures return an error.
func (s *Server) ingest(env core.Envelope, origin string) error {
	now := time.Now().UnixNano()
	events, rej := pipeline.Process(providers.Registry{}, env, origin, now)
	if rej != nil {
		s.rejectLog(rej)
		return s.Store.RecordReject(rej.Provider, rej.Reason, rej.Detail, rej.ProviderEvent, rej.Size, origin, now)
	}
	for i := range events {
		e := &events[i]
		id, dup, err := s.Store.Apply(e)
		if err != nil {
			return fmt.Errorf("aplicando %s/%s: %w", e.Provider, e.ProviderEvent, err)
		}
		if !dup {
			s.broadcastSession(e.SessionID, id)
			if origin == core.OriginLive {
				s.watchRequests(e.SessionID, s.notices.delay)
				if e.StillWaiting {
					s.announceWaiting(e.SessionID)
				}
			}
		}
	}
	return nil
}

// rejectLog prints the first rejects of each kind, then stays quiet (no log flooding).
func (s *Server) rejectLog(r *pipeline.Reject) {
	key := r.Provider + "/" + r.Reason
	s.logMu.Lock()
	n := s.rejectSeen[key]
	s.rejectSeen[key] = n + 1
	s.logMu.Unlock()
	if n < 3 {
		s.Log.Printf("evento rechazado (%s, %s): %s", r.Provider, r.Reason, r.Detail)
	}
}

func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		core.ProviderInfo
		Delivery     core.Delivery      `json:"delivery"`
		Capabilities core.CapabilitySet `json:"capabilities"`
	}
	out := []entry{}
	for _, a := range providers.All() {
		out = append(out, entry{a.Info(), a.Delivery(), a.Capabilities()})
	}
	writeJSON(w, r, map[string]any{"schema_version": core.SchemaVersion, "envelope_version": core.EnvelopeVersion,
		"control_enabled": core.ControlEnabled, "capability_keys": core.AllCapabilityKeys, "providers": out, "command": s.Command})
}

func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	rej, err := s.Store.RejectStats(time.Now().Add(-24 * time.Hour).UnixNano())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, map[string]any{"rejects_24h": rej})
}

func (s *Server) broadcastSession(sessionID string, eventID int64) {
	if s.hub.count() == 0 {
		return
	}
	msg := map[string]any{"type": "update"}
	if eventID > 0 {
		if row, err := s.Store.EventByID(eventID); err == nil {
			msg["event"] = row
		}
	}
	sess, agents, reqs, err := s.Store.SessionView(sessionID)
	if err != nil || sess == nil {
		s.Log.Printf("broadcast %s: sesión no disponible: %v", short(sessionID), err)
		return
	}
	msg["session"], msg["agents"], msg["requests"] = sess, agents, reqs
	if p, err := s.Store.ProjectOf(sessionID); err == nil && p != nil {
		msg["project"] = p
	}
	b, err := json.Marshal(msg)
	if err != nil {
		s.Log.Printf("broadcast %s: %v", short(sessionID), err)
		return
	}
	s.hub.publish(b)
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := s.Store.Snapshot(24 * time.Hour)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, snap)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.EventFilter{SessionID: q.Get("session"), AgentID: q.Get("agent")}
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.ErrorsOnly = q.Get("errors") == "1"
	rows, err := s.Store.Events(f)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, rows)
}

// handleLabel stores Huddle-only alias/role metadata. Requires a same-origin JSON request.
func (s *Server) handleLabel(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	var in struct {
		SessionID string `json:"session_id"`
		AgentID   string `json:"agent_id"`
		Alias     string `json:"alias"`
		Role      string `json:"role"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&in); err != nil || in.SessionID == "" || in.AgentID == "" {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	in.Alias = sanitize.Trunc(strings.TrimSpace(in.Alias), 60)
	in.Role = sanitize.Trunc(strings.TrimSpace(in.Role), 60)
	if err := s.Store.SetAgentLabel(in.SessionID, in.AgentID, in.Alias, in.Role); err != nil {
		http.Error(w, "agente no encontrado", http.StatusNotFound)
		return
	}
	s.broadcastSession(in.SessionID, 0)
	w.WriteHeader(http.StatusNoContent)
}

// focusFn brings the window of a session, given its pid and folder, to the front (replaced in tests).
var focusFn = proc.Focus

// handleFocus takes the user to a live session (the Claude app, its terminal, VS Code…). Only from
// this PC: a phone on the LAN must not move windows on the desktop.
func (s *Server) handleFocus(w http.ResponseWriter, r *http.Request) {
	if !isLoopback(r) || !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	var in struct {
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil || in.SessionID == "" {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	sess, _, _, err := s.Store.SessionView(in.SessionID)
	if err != nil || sess == nil {
		http.Error(w, "sesión no encontrada", http.StatusNotFound)
		return
	}
	res := func(code int, reason string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": code == http.StatusOK, "reason": reason})
	}
	if sess.EndedAt != nil || sess.ClaudePID <= 0 {
		res(http.StatusConflict, "ended")
		return
	}
	switch err := goToSession(sess); {
	case err == nil:
		res(http.StatusOK, "")
	case errors.Is(err, proc.ErrUnsure):
		res(http.StatusOK, "unsure")
	case errors.Is(err, proc.ErrUnsupported):
		res(http.StatusNotImplemented, "unsupported")
	case errors.Is(err, proc.ErrGone):
		res(http.StatusConflict, "ended")
	default:
		res(http.StatusConflict, "no_window")
	}
}

// uiPrefs returns the saved interface preferences without provider ids this build does not
// register (a typo in config.json, or a provider removed in a later version), so a stale id can
// never make a later POST fail. The caller holds uiMu.
func (s *Server) uiPrefs() config.UIPrefs {
	u := s.Cfg.UIPrefs()
	known := make([]string, 0, len(u.HiddenProviders))
	for _, id := range u.HiddenProviders {
		if _, ok := providers.Get(id); ok {
			known = append(known, id)
		}
	}
	u.HiddenProviders = known
	return u
}

// handleBackup copies the database to backups\ (the "Copia de seguridad" button). Only from this
// PC: a phone on the LAN must not write files on it.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	p, err := s.Store.BackupTo(s.Cfg.BackupDir())
	if err != nil {
		s.Log.Printf("copia de seguridad: %v", err)
		http.Error(w, "no se pudo hacer la copia de seguridad", http.StatusInternalServerError)
		return
	}
	s.Log.Printf("copia de seguridad de la base en %s", p)
	writeJSON(w, r, map[string]string{"path": p, "name": filepath.Base(p)})
}

func (s *Server) handleUIGet(w http.ResponseWriter, r *http.Request) {
	s.uiMu.Lock()
	u := s.uiPrefs()
	s.uiMu.Unlock()
	writeJSON(w, r, u)
}

// handleUISet saves the layout chosen in Ajustes into config.json ("ui" section).
func (s *Server) handleUISet(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "origen no permitido", http.StatusForbidden)
		return
	}
	var in config.UIPrefs
	dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if err := in.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	for _, id := range in.HiddenProviders {
		if _, ok := providers.Get(id); !ok {
			http.Error(w, "proveedor desconocido", http.StatusBadRequest)
			return
		}
	}
	s.uiMu.Lock()
	if in.HiddenProviders == nil {
		// A client that predates hidden_providers did not send it: keep what was saved.
		in.HiddenProviders = s.uiPrefs().HiddenProviders
	}
	err := s.Cfg.SaveUI(in)
	u := s.uiPrefs()
	s.uiMu.Unlock()
	if err != nil {
		s.Log.Printf("no se pudo guardar la configuración de la interfaz: %v", err)
		http.Error(w, "no se pudo guardar config.json", http.StatusInternalServerError)
		return
	}
	writeJSON(w, r, u)
}

func (s *Server) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	o = strings.TrimPrefix(strings.TrimPrefix(o, "http://"), "https://")
	return s.hostAllowed(o) && strings.EqualFold(o, r.Host)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming no soportado", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	// A LAN device whose access is revoked loses its live stream at once.
	var revoked <-chan struct{}
	if s.LAN != nil && !isLoopback(r) {
		revoked = s.LAN.revoked()
		if !s.LAN.authed(r) {
			return
		}
	}
	ch := s.hub.subscribe()
	defer s.hub.unsubscribe(ch)
	fmt.Fprintf(w, "retry: 2000\nevent: hello\ndata: {\"version\":%q}\n\n", s.Version)
	fl.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case <-revoked:
			revoked = s.LAN.revoked() // before the check, so a revocation right after it is not missed
			if !s.LAN.authed(r) {
				return
			}
		case <-ping.C:
			if revoked != nil && !s.LAN.authed(r) { // safety net for non-loopback streams
				return
			}
			fmt.Fprint(w, "event: ping\ndata: 1\n\n") // an event, so the page can tell a dead connection
			fl.Flush()
		case msg, ok := <-ch:
			if !ok {
				return // dropped as slow consumer; the browser reconnects and resyncs
			}
			fmt.Fprintf(w, "data: %s\n\n", msg)
			fl.Flush()
		}
	}
}

// ---- background loops ----

// Run starts the background loops and serves HTTP until the listener fails.
func (s *Server) Run(ln net.Listener) error {
	// 1 s: spool-first providers (synchronous hooks) depend on the spool for live updates.
	go s.loop(time.Second, s.drainSpool)
	go s.loop(15*time.Second, s.checkLiveness)
	go s.loop(6*time.Hour, s.prune)
	// In the background: a large spool or a long prune must not delay the UI and the hooks.
	go func() {
		s.drainSpool()
		s.prune()
	}()
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	err := srv.Serve(ln)
	s.Stop()
	return err
}

func (s *Server) Stop() { s.stopOnce.Do(func() { close(s.stop) }) }

func (s *Server) loop(every time.Duration, f func()) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			f()
		}
	}
}

// spoolLookup is how often the drain looks for new spool folders.
const spoolLookup = 30 * time.Second

// drainSpool ingests events the hook could not deliver (Huddle was closed or busy).
func (s *Server) drainSpool() {
	if !s.drainMu.TryLock() {
		return // a drain is already running; the next tick picks up what is left
	}
	defer s.drainMu.Unlock()
	if s.spoolDirs == nil || time.Since(s.spoolLook) > spoolLookup {
		s.spoolDirs, s.spoolLook = s.Cfg.SpoolDirs(), time.Now()
	}
	var paths []string
	for _, dir := range s.spoolDirs {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
				paths = append(paths, filepath.Join(dir, e.Name()))
			}
		}
	}
	// File names start with the zero-padded hook timestamp: oldest first, whatever the folder.
	sort.Slice(paths, func(i, j int) bool { return filepath.Base(paths[i]) < filepath.Base(paths[j]) })
	for _, p := range paths {
		n := filepath.Base(p)
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var env core.Envelope
		if err := json.Unmarshal(b, &env); err != nil { // same rule as SpoolEntryValid
			s.quarantine(p, n)
			continue
		}
		// Tools that wait for their hooks always deliver through the spool: that alone is not late.
		origin := core.OriginDeferred
		if ad, ok := providers.Get(env.Provider); ok && ad.Delivery() == core.DeliverySpoolFirst && time.Since(time.Unix(0, env.HookTS)) < 10*time.Second {
			origin = core.OriginLive
		}
		if err := s.ingestFn(env, origin); err != nil {
			if store.IsTransient(err) {
				// Storage outage (disk full, locked…): keep everything and retry on the next cycle.
				s.Log.Printf("spool %s: %v (se reintentará)", n, err)
				return
			}
			// A problem with this file: skip it so it does not block the rest; after a few
			// attempts, set it aside.
			s.spoolFails[n]++
			if s.spoolFails[n] >= maxSpoolAttempts {
				delete(s.spoolFails, n)
				s.quarantine(p, n)
				s.Log.Printf("spool %s: %v; falló %d veces, se apartó en spool/bad", n, err, maxSpoolAttempts)
			} else {
				s.Log.Printf("spool %s: %v (intento %d de %d)", n, err, s.spoolFails[n], maxSpoolAttempts)
			}
			continue
		}
		delete(s.spoolFails, n)
		_ = os.Remove(p)
	}
}

// prune applies the retention policy to the database and to quarantined spool files.
func (s *Server) prune() {
	days := s.Cfg.RetentionDays
	if days <= 0 {
		days = 30
	}
	cut := time.Now().AddDate(0, 0, -days)
	if n, err := s.Store.Prune(cut); err != nil {
		s.Log.Printf("retención: %v", err)
	} else if n["events"]+n["sessions"] > 0 {
		s.Log.Printf("retención (%d días): %d eventos y %d sesiones eliminadas", days, n["events"], n["sessions"])
	}
	if s.Tasks != nil {
		s.Tasks.Prune(context.Background(), cut)
	}
	for _, dir := range s.Cfg.SpoolDirs() {
		bad := filepath.Join(dir, "bad")
		ents, _ := os.ReadDir(bad)
		for _, e := range ents {
			if info, err := e.Info(); err == nil && info.ModTime().Before(cut) {
				_ = os.Remove(filepath.Join(bad, e.Name()))
			}
		}
	}
}

func (s *Server) quarantine(p, n string) { _ = QuarantineSpool(filepath.Dir(p), n) }

// SpoolEntryValid reports whether b is a spool file the drain can read. A file that is not is
// moved to spool/bad on the next drain (and by huddle doctor --fix).
func SpoolEntryValid(b []byte) bool {
	var env core.Envelope
	return json.Unmarshal(b, &env) == nil
}

// QuarantineSpool moves spoolDir/name to spoolDir/bad/name. It never deletes the file: prune
// removes quarantined files only after the retention period.
func QuarantineSpool(spoolDir, name string) error {
	bad := filepath.Join(spoolDir, "bad")
	if err := os.MkdirAll(bad, 0o700); err != nil {
		return err
	}
	return os.Rename(filepath.Join(spoolDir, name), filepath.Join(bad, name))
}

// checkLiveness asks the OS whether each live session's Claude process still exists.
func (s *Server) checkLiveness() {
	live, err := s.Store.LiveSessionsWithPID()
	if err != nil {
		return
	}
	now := time.Now()
	for id, ls := range live {
		if now.UnixNano()-ls.LastEventAt < s.LostGrace.Nanoseconds() {
			continue
		}
		if proc.Check(ls.PID) == proc.Gone || proc.StartedAfter(ls.PID, time.Unix(0, ls.LastEventAt)) {
			if err := s.Store.MarkLost(id, now); err == nil {
				s.Log.Printf("sesión %s: el proceso %d ya no existe (sin SessionEnd)", short(id), ls.PID)
				s.broadcastSession(id, 0)
			}
		}
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// writeJSON sends v as JSON, gzipped when the client accepts it and the body is large enough to
// benefit (the snapshot of a busy day is tens of KB).
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Accept-Encoding")
	body, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "error interno", http.StatusInternalServerError)
		return
	}
	if len(body) > 1024 && acceptsGzip(r) {
		h.Set("Content-Encoding", "gzip")
		zw, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		_, _ = zw.Write(body)
		_ = zw.Close()
		return
	}
	_, _ = w.Write(body)
}

// ---- SSE hub ----

type hub struct {
	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

func newHub() *hub { return &hub{subs: map[chan []byte]struct{}{}} }

func (h *hub) subscribe() chan []byte {
	ch := make(chan []byte, 256)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *hub) publish(b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- b:
		default: // slow consumer: drop it, it will reconnect and fetch a fresh snapshot
			delete(h.subs, ch)
			close(ch)
		}
	}
}
