package server

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Faree2002/agent-huddle/internal/providers"
)

// Notice is a desktop notification: an agent waits for the user. It never says what is asked for
// (a command, a file): notifications can show on the lock screen.
type Notice struct {
	SessionID string
	Question  bool   // false: a permission
	Agent     string // the provider's name
	Project   string
	Task      bool   // Claude proposes a task for Codex
	Plan      string // state of a plan of the user: pending, done or failed
}

// noticeState belongs to the desktop notifications; it is unused when Server.Notify is nil.
type noticeState struct {
	mu       sync.Mutex
	waiting  map[string]bool // sessions with a check already scheduled
	seen     map[int64]bool  // requests already announced
	hidden   map[string]bool // sessions the user hid in the app window
	delay    time.Duration   // a request answered sooner is not announced
	tooLate  time.Duration   // nor one this old: the app was closed when it was made
	schedule func(time.Duration, func())
}

func newNoticeState() noticeState {
	return noticeState{waiting: map[string]bool{}, seen: map[int64]bool{}, hidden: map[string]bool{},
		delay: 3 * time.Second, tooLate: 5 * time.Minute, schedule: func(d time.Duration, f func()) { time.AfterFunc(d, f) }}
}

// watchRequests looks at the session's open requests a moment after a live event. It never makes
// the event wait.
func (s *Server) watchRequests(sessionID string, after time.Duration) {
	if s.Notify == nil || !s.Cfg.NotificationsEnabled() {
		return
	}
	s.notices.mu.Lock()
	defer s.notices.mu.Unlock()
	if s.notices.waiting[sessionID] {
		return
	}
	s.notices.waiting[sessionID] = true
	s.notices.schedule(after, func() { s.checkRequests(sessionID, false) })
}

// announceWaiting is for the providers that report themselves that a permission is still unanswered.
func (s *Server) announceWaiting(sessionID string) {
	if s.Notify != nil && s.Cfg.NotificationsEnabled() {
		s.notices.schedule(0, func() { s.checkRequests(sessionID, true) })
	}
}

// checkRequests announces, in a single notice, the requests that nobody answered. No provider
// reports an approval: when it can report the opposite (ReportsWaiting), a permission is announced
// only then (stillWaiting), so that a long command already approved stays quiet.
func (s *Server) checkRequests(sessionID string, stillWaiting bool) {
	s.notices.mu.Lock()
	if !stillWaiting {
		delete(s.notices.waiting, sessionID)
	}
	hidden := s.notices.hidden[sessionID]
	s.notices.mu.Unlock()
	select {
	case <-s.stop:
		return
	default:
	}
	if hidden || !s.Cfg.NotificationsEnabled() {
		return
	}
	reqs, err := s.Store.OpenRequests(sessionID)
	if err != nil || len(reqs) == 0 {
		return
	}
	sess, _, _, err := s.Store.SessionView(sessionID)
	if err != nil || sess == nil || sess.EndedAt != nil {
		return
	}
	s.uiMu.Lock()
	off := slices.Contains(s.uiPrefs().HiddenProviders, sess.Provider)
	s.uiMu.Unlock()
	if off {
		return
	}
	n := Notice{SessionID: sessionID, Agent: sess.Provider}
	reports := false
	if a, ok := providers.Get(sess.Provider); ok {
		n.Agent, reports = a.Info().Name, a.Info().ReportsWaiting
	}
	if p, err := s.Store.ProjectOf(sessionID); err == nil && p != nil {
		if n.Project = p.Alias; n.Project == "" {
			n.Project = p.Name
		}
	}
	announce := false
	for _, r := range reqs {
		if reports && r.Kind == "permission" {
			if !stillWaiting {
				continue
			}
		} else if age := time.Since(time.Unix(0, r.CreatedAt)); age < s.notices.delay {
			s.watchRequests(sessionID, s.notices.delay-max(age, 0))
			continue
		}
		s.notices.mu.Lock()
		seen := s.notices.seen[r.ID]
		s.notices.seen[r.ID] = true
		s.notices.mu.Unlock()
		if !seen && time.Since(time.Unix(0, r.CreatedAt)) < s.notices.tooLate {
			announce, n.Question = true, r.Kind == "question"
		}
	}
	if announce {
		s.Notify(n)
	}
}

// handleNotifyGet says whether this Agent Huddle can show notifications and whether they are on.
func (s *Server) handleNotifyGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, map[string]bool{"available": s.Notify != nil && isLoopback(r), "on": s.Cfg.NotificationsEnabled()})
}

// handleNotifySet turns the notifications on or off, shows a sample, or receives the sessions
// hidden in the app window (that choice lives there; see dismiss.js). Only from this PC.
func (s *Server) handleNotifySet(w http.ResponseWriter, r *http.Request) {
	if !s.localPost(w, r) {
		return
	}
	if s.Notify == nil {
		http.Error(w, "no disponible", http.StatusNotImplemented)
		return
	}
	var in struct {
		On     *bool     `json:"on"`
		Hidden *[]string `json:"hidden"`
		Sample bool      `json:"sample"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if in.On != nil {
		if err := s.Cfg.SaveNotifications(*in.On); err != nil {
			s.Log.Printf("avisos: %v", err)
			http.Error(w, "no se pudo guardar config.json", http.StatusInternalServerError)
			return
		}
	}
	if in.Hidden != nil {
		m := make(map[string]bool, len(*in.Hidden))
		for _, id := range *in.Hidden {
			m[id] = true
		}
		s.notices.mu.Lock()
		s.notices.hidden = m
		s.notices.mu.Unlock()
	}
	if in.Sample {
		s.Notify(Notice{Agent: "Agent Huddle"})
	}
	s.handleNotifyGet(w, r)
}
