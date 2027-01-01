package web

import (
	"encoding/json"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Languages the UI ships. Every file must have exactly the same keys as es.json.
var langs = []string{"es", "en"}

func loadDict(t *testing.T, lang string) map[string]string {
	t.Helper()
	b, err := fs.ReadFile(Files, "i18n/"+lang+".json")
	if err != nil {
		t.Fatalf("%s.json: %v", lang, err)
	}
	d := map[string]string{}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("%s.json is not a flat string map: %v", lang, err)
	}
	return d
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(s string) string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

func TestI18nFilesHaveSameKeysAndPlaceholders(t *testing.T) {
	base := loadDict(t, "es")
	for _, lang := range langs[1:] {
		d := loadDict(t, lang)
		for k, v := range base {
			other, ok := d[k]
			if !ok {
				t.Errorf("%s.json: missing key %q", lang, k)
				continue
			}
			if placeholders(v) != placeholders(other) {
				t.Errorf("%s.json: key %q has placeholders {%s}, es.json has {%s}", lang, k, placeholders(other), placeholders(v))
			}
			if strings.TrimSpace(other) == "" && strings.TrimSpace(v) != "" {
				t.Errorf("%s.json: key %q is empty", lang, k)
			}
		}
		for k := range d {
			if _, ok := base[k]; !ok {
				t.Errorf("%s.json: extra key %q (not in es.json)", lang, k)
			}
		}
	}
}

// Keys written literally in the UI (data-i18n* attributes, t('key') calls) must exist.
func TestI18nKeysUsedByUIExist(t *testing.T) {
	es := loadDict(t, "es")
	html, _ := fs.ReadFile(Files, "index.html")
	js, _ := fs.ReadFile(Files, "app.js")
	demo, _ := fs.ReadFile(Files, "demo.js")
	js = append(js, demo...)
	var used []string
	for _, m := range regexp.MustCompile(`data-i18n(?:-[a-z-]+)?="([^"]+)"`).FindAllStringSubmatch(string(html), -1) {
		used = append(used, m[1])
	}
	for _, m := range regexp.MustCompile(`\bt\(\s*'([a-z0-9_.]+)'\s*[,)]`).FindAllStringSubmatch(string(js), -1) {
		used = append(used, m[1])
	}
	if len(used) < 20 {
		t.Fatalf("found only %d keys: the scan is broken", len(used))
	}
	for _, k := range used {
		if _, ok := es[k]; !ok {
			t.Errorf("key %q is used by the UI but missing from es.json", k)
		}
	}
}

// translatableAttrs are the attributes a user can see or hear (screen readers).
var translatableAttrs = []string{"aria-label", "title", "alt", "placeholder", "content"}

// brandText may appear literally: it is the same in every language.
var brandText = map[string]bool{"Agent Huddle": true, "?": true}

// TestHTMLHasNoHardcodedText: in index.html every visible text node sits directly inside an
// element with data-i18n (its content is replaced at startup), and every visible attribute has a
// matching data-i18n-<attr>. Only the brand name and symbols may be literal.
func TestHTMLHasNoHardcodedText(t *testing.T) {
	b, err := fs.ReadFile(Files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	src := regexp.MustCompile(`(?s)<!--.*?-->`).ReplaceAllString(string(b), "")
	tok := regexp.MustCompile(`<[^>]+>|[^<]+`)
	attr := func(tag, name string) (string, bool) {
		m := regexp.MustCompile(`\s` + regexp.QuoteMeta(name) + `="([^"]*)"`).FindStringSubmatch(tag)
		if m == nil {
			return "", false
		}
		return m[1], true
	}
	prev := ""
	for _, tk := range tok.FindAllString(src, -1) {
		if strings.HasPrefix(tk, "<") {
			prev = tk
			if strings.HasPrefix(tk, "</") || strings.HasPrefix(tk, "<!") {
				continue
			}
			for _, a := range translatableAttrs {
				v, ok := attr(tk, a)
				if !ok || !visibleText(v) || brandText[v] {
					continue
				}
				if a == "content" {
					if name, _ := attr(tk, "name"); name != "description" {
						continue // theme-color, color-scheme, viewport…: not text
					}
				}
				if _, ok := attr(tk, "data-i18n-"+a); !ok {
					t.Errorf("hardcoded %s=%q (add data-i18n-%s) in %s", a, v, a, tk)
				}
			}
			continue
		}
		text := strings.TrimSpace(tk)
		if !visibleText(text) || brandText[text] {
			continue
		}
		opening := strings.HasPrefix(prev, "<") && !strings.HasPrefix(prev, "</")
		if _, ok := attr(prev, "data-i18n"); opening && ok {
			continue
		}
		if strings.HasPrefix(prev, "<title") {
			t.Errorf("hardcoded <title> text %q", text)
			continue
		}
		t.Errorf("hardcoded text %q after %s (wrap it in an element with data-i18n)", text, prev)
	}
}

// visibleText reports whether s has letters (symbols and whitespace are language-neutral).
func visibleText(s string) bool {
	return regexp.MustCompile(`\pL`).MatchString(s)
}

// spanishHint is the heuristic for JavaScript string literals: accented letters or inverted
// marks, or a common Spanish UI word that is not also an English word or an identifier used in
// app.js ("error", "todo"). UI text in app.js must come from t('key').
var spanishHint = regexp.MustCompile(`(?i)[áéíóúñ¿¡]|\b(el|la|los|las|del|que|para|con|sin|una|por|cerrar|ayuda|guardar|cancelar|errores|sesi[oó]n(es)?|actividad|detalle|filtro|mostrar|cerradas|esperando|trabajando|listo|hace)\b`)

func TestSpanishHintHeuristic(t *testing.T) {
	for _, s := range []string{"Cerrar", "Sesión cerrada", "¿Seguro?", "Ver detalle", "esperando hace 5 min"} {
		if !spanishHint.MatchString(s) {
			t.Errorf("heuristic misses %q", s)
		}
	}
	for _, s := range []string{"error", "todo", "focus.error", "tool.failed", "Close", "api/events?session="} {
		if spanishHint.MatchString(s) {
			t.Errorf("heuristic flags %q", s)
		}
	}
}

func TestJSHasNoHardcodedSpanish(t *testing.T) {
	b, err := fs.ReadFile(Files, "app.js")
	if err != nil {
		t.Fatal(err)
	}
	src := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(b), "")
	src = regexp.MustCompile(`(?m)(^|[^:'"\\])//.*$`).ReplaceAllString(src, "$1")
	lit := regexp.MustCompile("'(?:[^'\\\\\\n]|\\\\.)*'|\"(?:[^\"\\\\\\n]|\\\\.)*\"|`(?:[^`\\\\]|\\\\.)*`")
	n := 0
	for _, s := range lit.FindAllString(src, -1) {
		n++
		body := s[1 : len(s)-1]
		if routeLiteral.MatchString(body) {
			continue // a hash route such as '#/sesiones' is part of the URL, not UI text
		}
		body = regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(body, " ")
		if spanishHint.MatchString(body) {
			t.Errorf("app.js: string literal looks like Spanish UI text, use t('key'): %s", s)
		}
	}
	if n < 100 {
		t.Fatalf("found only %d string literals: the scan is broken", n)
	}
}

// routeLiteral matches a hash route written in app.js ('#/sesiones', '#/ajustes/proveedores').
var routeLiteral = regexp.MustCompile(`^#/[a-z0-9/_-]*$`)

func TestRouteLiteralIsNarrow(t *testing.T) {
	for _, s := range []string{"#/sesiones", "#/ajustes/proveedores", "#/inicio"} {
		if !routeLiteral.MatchString(s) {
			t.Errorf("route %q not recognized", s)
		}
	}
	for _, s := range []string{"Ver las sesiones", "#/sesiones abiertas", "#Sesiones", "sesiones"} {
		if routeLiteral.MatchString(s) {
			t.Errorf("%q must not count as a route", s)
		}
	}
}

// Screens and navigation (S2): every screen has a heading that can take the focus when the route
// changes, every nav link is a real hash link, and app.js routes on hashchange and marks the
// current item with aria-current.
func TestScreensAndNavigation(t *testing.T) {
	b, _ := fs.ReadFile(Files, "index.html")
	html := string(b)
	screens := regexp.MustCompile(`(?s)<section class="screen" data-screen="([a-z]+)"(.*?)</h1>`).FindAllStringSubmatch(html, -1)
	want := map[string]bool{"home": false, "sessions": false, "session": false, "activity": false, "tasks": false, "settings": false}
	for _, m := range screens {
		if _, ok := want[m[1]]; !ok {
			t.Errorf("unexpected screen %q", m[1])
			continue
		}
		want[m[1]] = true
		if !regexp.MustCompile(`<h1 class="screen-title[^"]*" id="[a-z-]+" tabindex="-1"`).MatchString(m[2]) {
			t.Errorf("screen %q: its <h1> needs class screen-title, an id and tabindex=\"-1\"", m[1])
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("index.html lacks the %q screen", name)
		}
	}
	nav := regexp.MustCompile(`(?s)<nav class="nav"[^>]*>(.*?)</nav>`).FindStringSubmatch(html)
	if nav == nil {
		t.Fatal("index.html lacks <nav class=\"nav\">")
	}
	links := regexp.MustCompile(`<a class="nav-item" href="([^"]+)" data-route="([a-z]+)"`).FindAllStringSubmatch(nav[1], -1)
	if len(links) != 5 {
		t.Errorf("nav has %d items, want 5 (Inicio, Sesiones, Actividad, Tareas, Ajustes)", len(links))
	}
	for _, l := range links {
		if !routeLiteral.MatchString(l[1]) {
			t.Errorf("nav item %q: href %q is not a hash route", l[2], l[1])
		}
	}
	sections := regexp.MustCompile(`<section class="settings-section" data-section="([a-z]+)" data-kind="([a-z]+)"[^>]*>\s*<h2 class="section-title" id="[a-z-]+" tabindex="-1"`).FindAllStringSubmatch(html, -1)
	if len(sections) != 8 {
		t.Errorf("Ajustes has %d well-formed sections, want 8 (each with data-kind and a focusable h2)", len(sections))
	}
	for _, s := range sections {
		if !strings.Contains(html, `href="#/ajustes/`+s[1]+`" data-section-link="`+s[1]+`"`) {
			t.Errorf("Ajustes section %q has no link in the section list", s[1])
		}
	}
	js, _ := fs.ReadFile(Files, "app.js")
	for _, w := range []string{"'hashchange'", "'aria-current'", "'#providers'", "'#/ajustes/proveedores'"} {
		if !strings.Contains(string(js), w) {
			t.Errorf("app.js lacks %s (hash routing)", w)
		}
	}
}

// The phone QR is drawn with DOM APIs from the module matrix, never from server HTML (S4).
func TestQRIsDrawnWithDOM(t *testing.T) {
	js, _ := fs.ReadFile(Files, "app.js")
	src := string(js)
	for _, w := range []string{"createElementNS", "'api/lan/pair'", "crispEdges"} {
		if !strings.Contains(src, w) {
			t.Errorf("app.js lacks %s", w)
		}
	}
	if strings.Contains(src, "innerHTML") || strings.Contains(src, "insertAdjacentHTML") {
		t.Error("app.js must not build markup from strings (innerHTML / insertAdjacentHTML)")
	}
}

// Sesiones separates what is working from what waits and what finished, and the session detail
// keeps what the finished subagents did apart from who is still working.
func TestSessionFilterAndFinishedSubagents(t *testing.T) {
	b, _ := fs.ReadFile(Files, "index.html")
	html := string(b)
	for _, f := range []string{"working", "waiting", "ended", "all"} {
		if !regexp.MustCompile(`<button type="button" class="seg-btn[^"]*" data-sfilter="` + f + `" aria-pressed="(true|false)"`).MatchString(html) {
			t.Errorf("Sesiones lacks the %q filter button", f)
		}
	}
	if strings.Contains(html, `id="show-ended"`) {
		t.Error("the old \"show closed\" checkbox is still there")
	}
	js, _ := fs.ReadFile(Files, "app.js")
	for _, w := range []string{"'huddle.sfilter'", "function sessionBucket(", "t('detail.subagents_done'", "'card.helpers_done_one'", "'card.helpers_done'"} {
		if !strings.Contains(string(js), w) {
			t.Errorf("app.js lacks %s", w)
		}
	}
}
