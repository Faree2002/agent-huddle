package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

// dataDirLabel replaces the data directory in the diagnostics zip: paths inside it stay
// readable, paths outside it are removed.
const dataDirLabel = `%LOCALAPPDATA%\AgentHuddle`

func runDiagnostics(args []string) error {
	fsg := flag.NewFlagSet("diagnostics", flag.ContinueOnError)
	export := fsg.Bool("export", false, "armar el zip de diagnóstico")
	out := fsg.String("out", "", "archivo .zip a crear (por defecto, en la carpeta diagnostics de los datos)")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	if !*export {
		return errors.New("usá: huddle diagnostics --export [--out ARCHIVO.zip]. Arma un zip con la versión, el sistema, " +
			"el resultado de huddle doctor, los logs y config.json (sin token, eventos ni prompts). No se envía a ningún lado")
	}
	path, err := exportDiagnostics(*out, defaultDoctorEnv(false))
	if err != nil {
		return err
	}
	fmt.Println("Diagnóstico guardado en:", path)
	fmt.Println("Contiene la versión, el sistema, el resultado de huddle doctor, los logs y config.json.")
	fmt.Println("No incluye el token, ni eventos, ni prompts, y las rutas fuera de la carpeta de datos se reemplazan.")
	fmt.Println("Agent Huddle no lo envía: revisalo y compartilo vos si querés pedir ayuda.")
	return nil
}

// exportDiagnostics writes the support zip to out (default: <data>\diagnostics\…) and returns
// its path. Only an allowlist goes in: info.txt, doctor.txt, config.json and logs/*. Every entry
// passes through a sanitizer that removes the token and any path outside the data dir.
func exportDiagnostics(out string, env doctorEnv) (string, error) {
	cfg, err := config.Load()
	if err != nil {
		return "", err
	}
	env.confirm = func(string) bool { return false } // read-only: never repair from here
	if out == "" {
		out = filepath.Join(cfg.DataDir, "diagnostics", "agent-huddle-diagnostico-"+time.Now().Format("20060102-150405")+".zip")
	}
	clean := newSanitizer(cfg, env)

	var doc bytes.Buffer
	if _, err := doctor(&doc, env, false); err != nil {
		fmt.Fprintln(&doc, "doctor:", err)
	}
	entries := []struct{ name, body string }{
		{"info.txt", diagnosticsInfo()},
		{"doctor.txt", doc.String()},
	}
	if b, err := os.ReadFile(filepath.Join(cfg.DataDir, "config.json")); err == nil {
		entries = append(entries, struct{ name, body string }{"config.json", string(b)})
	}
	if ents, err := os.ReadDir(cfg.LogDir()); err == nil {
		var names []string
		for _, e := range ents {
			if e.Type().IsRegular() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			if b, err := os.ReadFile(filepath.Join(cfg.LogDir(), n)); err == nil {
				entries = append(entries, struct{ name, body string }{"logs/" + n, string(b)})
			}
		}
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return "", err
	}
	tmp := out + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Now()})
		if err == nil {
			_, err = w.Write([]byte(clean(e.body)))
		}
		if err != nil {
			zw.Close()
			f.Close()
			os.Remove(tmp)
			return "", err
		}
	}
	err = zw.Close()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, out)
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	return out, nil
}

func diagnosticsInfo() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Agent Huddle %s\n", version)
	fmt.Fprintf(&b, "Sistema: %s/%s %s\n", runtime.GOOS, runtime.GOARCH, osVersion())
	fmt.Fprintf(&b, "Go: %s\n", runtime.Version())
	fmt.Fprintf(&b, "Generado: %s\n", time.Now().Format(time.RFC3339))
	b.WriteString("\nContenido: esta información, el resultado de huddle doctor, los logs y config.json.\n")
	b.WriteString("No incluye el token, ni eventos, ni prompts. Las rutas fuera de la carpeta de datos se reemplazan por <ruta>.\n")
	return b.String()
}

// pathTail is the rest of a path after its start, up to the next separator-like character.
const pathTail = `[^\s"'<>|*?,;()]*`

// winPath matches an absolute Windows path (drive or UNC).
var winPath = regexp.MustCompile(`(?i)(\b[a-z]:[\\/]|\\\\[^\s\\/]+[\\/])` + pathTail)

// newSanitizer returns a function that removes the token and every path outside the data dir.
func newSanitizer(cfg *config.Config, env doctorEnv) func(string) string {
	// whole: the label replaces the entire path, because the rest could name the user's projects.
	type pair struct {
		from, to string
		whole    bool
	}
	var pairs []pair
	add := func(from, to string, whole bool) {
		if from == "" || from == "." || from == string(filepath.Separator) {
			return
		}
		pairs = append(pairs, pair{from, to, whole}, pair{filepath.ToSlash(from), filepath.ToSlash(to), whole})
	}
	if tok, err := cfg.Token(false); err == nil {
		pairs = append(pairs, pair{tok, "<token>", false})
	}
	// Agent Huddle's and Claude Code's own folders keep their file names (settings.json,
	// huddlew.exe, logs…); any other path is replaced entirely.
	add(cfg.DataDir, dataDirLabel, false)
	if d, err := config.ClaudeDir(); err == nil {
		add(d, "<claude>", false)
	}
	if d, err := setup.DefaultDir(); err == nil {
		add(d, "<programa>", false)
	}
	if env.hookExe != "" {
		add(filepath.Dir(env.hookExe), "<programa>", false)
	}
	if self, err := selfPath(); err == nil {
		add(filepath.Dir(self), "<programa>", false)
	}
	if h, err := os.UserHomeDir(); err == nil {
		add(h, "<ruta>", true)
	}
	add(os.TempDir(), "<ruta>", true)
	// Longest first, so a path is replaced by its most specific label.
	sort.SliceStable(pairs, func(i, j int) bool { return len(pairs[i].from) > len(pairs[j].from) })
	res := make([]*regexp.Regexp, len(pairs))
	for i, p := range pairs {
		expr := `(?i)` + regexp.QuoteMeta(p.from)
		if p.whole {
			expr += pathTail
		}
		res[i] = regexp.MustCompile(expr)
	}
	return func(s string) string {
		for i, p := range pairs {
			s = res[i].ReplaceAllLiteralString(s, p.to)
		}
		return winPath.ReplaceAllString(s, "<ruta>")
	}
}
