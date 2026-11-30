package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"

	"github.com/Faree2002/agent-huddle/web"
)

// Pages rendered by the server (the LAN login page) use the same dictionaries as the UI
// (web/i18n/<lang>.json), so every text lives in one place.

// requestLang picks the language from Accept-Language with the same rule as the UI: English
// when the first preference is "en*", Spanish otherwise (also without the header).
func requestLang(r *http.Request) string {
	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	first = strings.ToLower(strings.TrimSpace(first))
	if strings.HasPrefix(first, "en") {
		return "en"
	}
	return "es"
}

// dict loads a UI dictionary. It reads the files the server serves (s.Static) and falls back to
// the embedded copy; an unknown or broken language falls back to Spanish.
func (s *Server) dict(lang string) map[string]string {
	fsys := s.Static
	if fsys == nil {
		fsys = web.Files
	}
	for _, l := range []string{lang, "es"} {
		b, err := fs.ReadFile(fsys, "i18n/"+l+".json")
		if err != nil {
			continue
		}
		d := map[string]string{}
		if json.Unmarshal(b, &d) == nil {
			return d
		}
	}
	return map[string]string{}
}
