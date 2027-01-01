package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/proc"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// openLinkFn opens a link with the program registered for it (replaced in tests).
var openLinkFn = proc.OpenLink

// The id ends up in a link handed to the system: nothing else is accepted.
var desktopSessionID = regexp.MustCompile(`^local_[A-Za-z0-9-]{1,64}$`)

// desktopLink returns the link that opens sess in the Claude desktop app, or "" when the session
// does not run there (a terminal, VS Code…). The app shows every session in one window, so bringing
// that window to the front would leave the user on whatever session was open.
//
// Claude Code records where it runs in sessions/<pid>.json. Neither that file nor this link, the
// one the app itself gives for a session, is documented: whatever is not as expected returns "".
func desktopLink(sess *store.Session) string {
	if sess.Provider != "claude-code" {
		return ""
	}
	dir, err := config.ClaudeDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "sessions", strconv.Itoa(sess.ClaudePID)+".json"))
	if err != nil {
		return ""
	}
	var rec struct {
		SessionID     string `json:"sessionId"`
		Entrypoint    string `json:"entrypoint"`
		HostSessionID string `json:"hostSessionId"`
	}
	if json.Unmarshal(b, &rec) != nil || rec.Entrypoint != "claude-desktop" ||
		rec.SessionID != sess.ProviderSessionID || // left by another process with the same pid
		!desktopSessionID.MatchString(rec.HostSessionID) {
		return ""
	}
	return "claude://claude.ai/epitaxy/" + rec.HostSessionID
}

// goToSession shows a live session: in the Claude desktop app, that session, where its pending
// request is; anywhere else, or if the link cannot be opened, its window.
func goToSession(sess *store.Session) error {
	if link := desktopLink(sess); link != "" && proc.Check(sess.ClaudePID) != proc.Gone && openLinkFn(link) == nil {
		return nil
	}
	return focusFn(sess.ClaudePID, sess.Cwd)
}
