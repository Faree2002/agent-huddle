//lint:file-ignore U1000 the tray menu that uses these lives in app_windows.go; staticcheck runs on Linux

package main

import (
	"encoding/json"
	"io/fs"
	"strings"
	"sync"

	"github.com/Faree2002/agent-huddle/web"
)

// Texts of the tray menu and its dialogs come from the UI dictionaries (web/i18n/<lang>.json),
// in the language of Windows: English for "en*", Spanish otherwise (the same rule as the UI).

// trayLangFromTag maps a BCP 47 tag ("en-US", "es-AR") to a UI language.
func trayLangFromTag(tag string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tag)), "en") {
		return "en"
	}
	return "es"
}

// loadTrayDict reads a dictionary; an unknown language falls back to Spanish.
func loadTrayDict(lang string) map[string]string {
	for _, l := range []string{lang, "es"} {
		b, err := fs.ReadFile(web.Files, "i18n/"+l+".json")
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

// trayFormat returns d[key] with {name} placeholders replaced by the name/value pairs in kv.
// A missing key returns the key itself, like t() in the UI.
func trayFormat(d map[string]string, key string, kv ...string) string {
	s, ok := d[key]
	if !ok {
		return key
	}
	for i := 0; i+1 < len(kv); i += 2 {
		s = strings.ReplaceAll(s, "{"+kv[i]+"}", kv[i+1])
	}
	return s
}

var trayDict = sync.OnceValue(func() map[string]string { return loadTrayDict(trayLangFromTag(systemUILanguage())) })

// trayT is trayFormat with the dictionary of the system language.
func trayT(key string, kv ...string) string { return trayFormat(trayDict(), key, kv...) }

// phoneMessage is the "Phone access" dialog: addresses to open and the access code.
func phoneMessage(d map[string]string, urls []string, code string) string {
	var b strings.Builder
	b.WriteString(trayFormat(d, "phone.intro") + "\n\n")
	if len(urls) == 0 {
		b.WriteString("   " + trayFormat(d, "phone.no_ip") + "\n")
	}
	for _, u := range urls {
		b.WriteString("   " + u + "\n")
	}
	b.WriteString("\n" + trayFormat(d, "phone.code", "code", code) + "\n\n")
	b.WriteString(trayFormat(d, "phone.notes"))
	return b.String()
}
