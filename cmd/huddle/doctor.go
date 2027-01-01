package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/hookcli"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/server"
	"github.com/Faree2002/agent-huddle/internal/setup"
	"github.com/Faree2002/agent-huddle/internal/store"
)

// webview2Link is Microsoft's Evergreen Bootstrapper for the WebView2 Runtime.
const webview2Link = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

// spoolLimit is the hook's spool cap (a variable for tests).
var spoolLimit = hookcli.SpoolLimit

// doctorEnv is what doctor needs from the machine, injectable so tests never touch the real one.
type doctorEnv struct {
	hookExe  string            // the program the hooks should run (the installed huddlew.exe)
	webview2 func() error      // nil: not applicable on this system
	confirm  func(string) bool // asks before changing settings.json
}

type level int

const (
	lvOK level = iota
	lvInfo
	lvFail
)

type repair int

const (
	repairNone repair = iota
	repairHooks
	repairSpool
	repairDisabled
	repairWebView2
)

type finding struct {
	level  level
	area   string
	msg    string
	hint   string
	repair repair
}

func runDoctor(args []string) error {
	fsg := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fix := fsg.Bool("fix", false, "intentar reparar lo que se encuentre (pide confirmación antes de tocar settings.json)")
	yes := fsg.Bool("yes", false, "con --fix: no preguntar")
	if err := fsg.Parse(args); err != nil {
		return err
	}
	env := defaultDoctorEnv(*yes)
	n, err := doctor(os.Stdout, env, *fix)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("doctor encontró %d problema(s)", n)
	}
	return nil
}

func defaultDoctorEnv(yes bool) doctorEnv {
	env := doctorEnv{webview2: webview2Check, confirm: func(q string) bool { return yes || ask(q, false) }}
	// The hooks should run the installed copy; without one, the copy next to this program.
	if dir, err := setup.DefaultDir(); err == nil && fileExists(setup.MainExe(dir)) {
		env.hookExe = setup.HookExe(dir)
	} else if self, err := selfPath(); err == nil {
		env.hookExe = setup.HookExe(filepath.Dir(self))
	}
	return env
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// doctor prints the status report, then its own checks. With fix it repairs what it can and
// checks again. It returns how many problems remain.
func doctor(w io.Writer, env doctorEnv, fix bool) (int, error) {
	cfg, err := config.Load()
	if err != nil {
		return 0, err
	}
	printStatus(w, cfg)
	fs := doctorChecks(cfg, env)
	fmt.Fprintln(w, "\nRevisión:")
	printFindings(w, fs)
	n := countProblems(fs)
	if !fix || n == 0 {
		printSummary(w, n, fix)
		return n, nil
	}
	fmt.Fprintln(w, "\nReparaciones:")
	done := map[repair]bool{}
	for _, f := range fs {
		if f.level != lvFail || done[f.repair] {
			continue
		}
		done[f.repair] = true
		applyRepair(w, cfg, env, f.repair)
	}
	fs = doctorChecks(cfg, env)
	n = countProblems(fs)
	if n > 0 {
		fmt.Fprintln(w, "\nDespués de reparar:")
		printFindings(w, fs)
	}
	printSummary(w, n, true)
	return n, nil
}

func countProblems(fs []finding) int {
	n := 0
	for _, f := range fs {
		if f.level == lvFail {
			n++
		}
	}
	return n
}

func printFindings(w io.Writer, fs []finding) {
	for _, f := range fs {
		mark := "[ok]"
		switch f.level {
		case lvInfo:
			mark = "[i] "
		case lvFail:
			mark = "[!!]"
		}
		fmt.Fprintf(w, "  %s %s: %s\n", mark, f.area, f.msg)
		if f.hint != "" && f.level != lvOK {
			fmt.Fprintf(w, "       → %s\n", f.hint)
		}
	}
}

func printSummary(w io.Writer, n int, fixed bool) {
	switch {
	case n == 0:
		fmt.Fprintln(w, "\nTodo en orden.")
	case fixed:
		fmt.Fprintf(w, "\nQuedan %d problema(s) que hay que resolver a mano (ver arriba).\n", n)
	default:
		fmt.Fprintf(w, "\nSe encontraron %d problema(s). Para intentar repararlos: %s doctor --fix\n", n, cmdName)
	}
}

func doctorChecks(cfg *config.Config, env doctorEnv) []finding {
	var fs []finding
	fs = append(fs, checkHooks(env)...)
	fs = append(fs, checkCodexHooks(env)...)
	fs = append(fs, checkOptionalHooks(env, install.Gemini)...)
	fs = append(fs, checkOptionalHooks(env, install.Copilot)...)
	if env.webview2 != nil {
		fs = append(fs, checkWebView2(env.webview2))
	}
	fs = append(fs, checkToken(cfg), checkDatabase(cfg))
	fs = append(fs, checkSpool(cfg)...)
	fs = append(fs, checkPort(cfg.Port))
	return fs
}

// hookEntry is one Agent Huddle hook in settings.json.
type hookEntry struct {
	Event   string
	Command string
	Args    []string
	Async   bool
}

// readHookEntries returns the Agent Huddle hooks (those carrying install.Marker) in settings.json.
func readHookEntries(path string) ([]hookEntry, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Loose decoding, like install.Status: entries of other shapes are not ours and are skipped.
	var root map[string]any
	if err := json.Unmarshal(config.StripBOM(b), &root); err != nil {
		return nil, fmt.Errorf("%s no es JSON válido: %w", path, err)
	}
	hooks, _ := root["hooks"].(map[string]any)
	var out []hookEntry
	for _, ev := range install.ObservedEvents {
		groups, _ := hooks[ev].([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			for _, h := range hs {
				hm, _ := h.(map[string]any)
				e := hookEntry{Event: ev}
				e.Command, _ = hm["command"].(string)
				e.Async, _ = hm["async"].(bool)
				args, _ := hm["args"].([]any)
				ours := false
				for _, a := range args {
					s, _ := a.(string)
					e.Args = append(e.Args, s)
					ours = ours || s == install.Marker
				}
				if ours {
					out = append(out, e)
				}
			}
		}
	}
	return out, nil
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func checkHooks(env doctorEnv) []finding {
	const area = "Hooks"
	sp, err := claudeSettingsPath()
	if err != nil {
		return []finding{{level: lvFail, area: area, msg: err.Error()}}
	}
	_, missing, disabled, err := install.Status(sp)
	if err != nil {
		return []finding{{level: lvFail, area: area, msg: err.Error(), hint: "corregí el archivo a mano; doctor no lo reescribe si no es JSON válido"}}
	}
	ents, err := readHookEntries(sp)
	if err != nil {
		return []finding{{level: lvFail, area: area, msg: err.Error()}}
	}
	var fs []finding
	reinstall := cmdName + " doctor --fix los vuelve a registrar (pide confirmación)"
	if len(missing) > 0 {
		msg := "faltan " + strings.Join(missing, ", ")
		if len(ents) == 0 {
			msg = "no están instalados"
		}
		fs = append(fs, finding{level: lvFail, area: area, msg: msg, hint: reinstall, repair: repairHooks})
	}
	wantArgs := strings.Join([]string{"hook", "--provider", claudecode.ID, install.Marker}, " ")
	var gone, other, badArgs, sync []string
	for _, e := range ents {
		switch {
		case !fileExists(e.Command):
			gone = appendOnce(gone, e.Command)
		case env.hookExe != "" && !samePath(e.Command, env.hookExe):
			other = appendOnce(other, e.Command)
		}
		if strings.Join(e.Args, " ") != wantArgs {
			badArgs = append(badArgs, e.Event)
		}
		if !e.Async {
			sync = append(sync, e.Event)
		}
	}
	if len(gone) > 0 {
		fs = append(fs, finding{level: lvFail, area: area, msg: "el programa que ejecutan no existe: " + strings.Join(gone, ", "), hint: reinstall, repair: repairHooks})
	}
	if len(other) > 0 {
		fs = append(fs, finding{level: lvFail, area: area, msg: fmt.Sprintf("ejecutan %s, pero el programa instalado es %s", strings.Join(other, ", "), env.hookExe), hint: reinstall, repair: repairHooks})
	}
	if len(badArgs) > 0 {
		fs = append(fs, finding{level: lvFail, area: area, msg: "argumentos (args) distintos de los esperados en " + strings.Join(badArgs, ", "), hint: reinstall, repair: repairHooks})
	}
	if len(sync) > 0 {
		fs = append(fs, finding{level: lvFail, area: area, msg: "no son asíncronos (async) en " + strings.Join(sync, ", ") + ": podrían demorar a Claude", hint: reinstall, repair: repairHooks})
	}
	if disabled {
		fs = append(fs, finding{level: lvFail, area: area, msg: "disableAllHooks=true en settings.json: Claude Code no ejecuta ningún hook", hint: disabledHint(sp), repair: repairDisabled})
	}
	if len(fs) == 0 {
		fs = append(fs, finding{level: lvOK, area: area, msg: fmt.Sprintf("%d eventos, ejecutan %s (async)", len(ents), ents[0].Command)})
	}
	return fs
}

// checkCodexHooks can tell that an approval is stored, not that it is still valid: Codex drops it when
// the hook changes and only Codex knows. It reports nothing when the user never registered the Codex hooks: they are optional.
func checkCodexHooks(env doctorEnv) []finding {
	const area = "Hooks de Codex"
	reinstall := cmdName + " install-hooks --provider codex"
	fail := func(msg, hint string) []finding {
		return []finding{{level: lvFail, area: area, msg: msg, hint: hint}}
	}
	p, err := install.Codex.Path()
	if err != nil {
		return nil
	}
	inst, missing, _, err := install.Codex.Status(p)
	if err != nil {
		return fail(err.Error(), "corregí el archivo a mano; doctor no lo reescribe si no es JSON válido")
	}
	if len(inst) == 0 {
		return nil
	}
	if len(missing) > 0 {
		return fail("faltan "+strings.Join(missing, ", "), reinstall)
	}
	if env.hookExe != "" {
		if res, err := install.Codex.Install(p, env.hookExe, nil, true); err != nil || !res.Unchanged {
			return fail("no ejecutan el programa instalado", reinstall+" y después aprobalos en Codex ("+codexHooksWhere+")")
		}
	}
	trust, err := install.ReadCodexTrust(p)
	switch {
	case err != nil:
		return fail(err.Error(), "revisá ese archivo; Agent Huddle no lo modifica")
	case trust.AllOff || len(trust.Off) > 0:
		return fail("están desactivados en Codex", "activalos en Codex ("+codexHooksWhere+")")
	case len(trust.Pending) > 0:
		return fail("Codex todavía no los ejecuta: falta aprobarlos", "aprobá los de Agent Huddle en Codex ("+codexHooksWhere+")")
	}
	return []finding{{level: lvOK, area: area, msg: fmt.Sprintf("%d eventos, con una aprobación guardada en Codex (si no ves sus sesiones, revisala: %s)", len(inst), codexHooksWhere)}}
}

// checkOptionalHooks reports nothing when the user never registered the hooks of t.
func checkOptionalHooks(env doctorEnv, t install.Target) []finding {
	area := "Hooks de " + t.Name
	reinstall := cmdName + " install-hooks --provider " + t.Provider
	fail := func(msg, hint string) []finding {
		return []finding{{level: lvFail, area: area, msg: msg, hint: hint}}
	}
	p, err := t.Path()
	if err != nil {
		return nil
	}
	inst, missing, disabled, err := t.Status(p)
	if err != nil {
		if b, _ := os.ReadFile(p); !strings.Contains(string(b), install.Marker) {
			return nil
		}
		return fail(err.Error(), "corregí el archivo a mano; doctor no lo reescribe si no es JSON válido")
	}
	if len(inst) == 0 {
		return nil
	}
	if len(missing) > 0 {
		return fail("faltan "+strings.Join(missing, ", "), reinstall)
	}
	if env.hookExe != "" {
		if res, err := t.Install(p, env.hookExe, nil, true); err != nil || !res.Unchanged {
			return fail("no ejecutan el programa instalado", reinstall)
		}
	}
	if disabled {
		return fail("están desactivados en "+t.Name, "activalos de nuevo en su configuración de hooks")
	}
	return []finding{{level: lvOK, area: area, msg: fmt.Sprintf("%d eventos", len(inst))}}
}

func disabledHint(sp string) string {
	return fmt.Sprintf(`abrí %s y cambiá "disableAllHooks": true por "disableAllHooks": false (o borrá esa línea), o corré %s doctor --fix; esa opción apaga también los hooks de otros programas`, sp, cmdName)
}

func appendOnce(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

func checkWebView2(check func() error) finding {
	if err := check(); err != nil {
		return finding{level: lvFail, area: "WebView2", msg: "no está instalado (la ventana de Agent Huddle no puede abrirse)",
			hint: "instalalo desde Windows Update o desde " + webview2Link, repair: repairWebView2}
	}
	return finding{level: lvOK, area: "WebView2", msg: "instalado"}
}

func checkToken(cfg *config.Config) finding {
	if _, err := os.Stat(cfg.TokenPath()); errors.Is(err, os.ErrNotExist) {
		return finding{level: lvInfo, area: "Token", msg: "todavía no existe", hint: "se crea al abrir Agent Huddle"}
	}
	if _, err := cfg.Token(false); err != nil {
		return finding{level: lvFail, area: "Token", msg: "inválido o ilegible (" + errorKind(err) + ")",
			hint: "cerrá y volvé a abrir Agent Huddle: se crea uno nuevo"}
	}
	return finding{level: lvOK, area: "Token", msg: "presente"}
}

// errorKind describes err without echoing file contents.
func errorKind(err error) string {
	if errors.Is(err, os.ErrPermission) {
		return "sin permiso"
	}
	return "formato"
}

func checkDatabase(cfg *config.Config) finding {
	const area = "Base de datos"
	if _, err := os.Stat(cfg.DBPath()); errors.Is(err, os.ErrNotExist) {
		return finding{level: lvInfo, area: area, msg: "todavía no existe", hint: "se crea al abrir Agent Huddle"}
	}
	restore := "al abrir Agent Huddle se aparta la base dañada y se crea una nueva; podés recuperar una copia con: " + cmdName + " restore <archivo>"
	st, err := store.OpenReadOnly(cfg.DBPath())
	if err != nil {
		return finding{level: lvFail, area: area, msg: "no se pudo abrir: " + err.Error(), hint: restore}
	}
	defer st.Close()
	if v := st.SchemaVersion(); v > store.SchemaVersion {
		return finding{level: lvFail, area: area, msg: fmt.Sprintf("esquema %d, más nuevo que el de esta versión (%d)", v, store.SchemaVersion),
			hint: "instalá la versión más reciente de Agent Huddle"}
	}
	res, err := st.QuickCheck()
	if err != nil {
		return finding{level: lvFail, area: area, msg: "quick_check falló: " + err.Error(), hint: restore}
	}
	if res != "ok" {
		return finding{level: lvFail, area: area, msg: "quick_check: " + res, hint: restore}
	}
	return finding{level: lvOK, area: area, msg: "quick_check ok"}
}

type spoolInfo struct {
	pending int
	fullest int // pending events of the fullest folder: each has its own cap
	bytes   int64
	corrupt []string // full paths
	bad     int
}

// scanSpool skips the names already in seen: a program run by a packaged app sees the files of its
// private copy in our folder as well.
func scanSpool(dir string, seen map[string]bool) (spoolInfo, error) {
	var si spoolInfo
	ents, err := os.ReadDir(dir)
	if err != nil {
		return si, err
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") || seen[e.Name()] {
			continue
		}
		seen[e.Name()] = true
		si.pending++
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		si.bytes += int64(len(b))
		if !server.SpoolEntryValid(b) {
			si.corrupt = append(si.corrupt, filepath.Join(dir, e.Name()))
		}
	}
	if bad, err := os.ReadDir(filepath.Join(dir, "bad")); err == nil {
		for _, e := range bad {
			if n := filepath.Join("bad", e.Name()); !seen[n] {
				seen[n] = true
				si.bad++
			}
		}
	}
	return si, nil
}

// scanSpools adds up every spool folder. The error is about ours: the others are optional.
func scanSpools(cfg *config.Config) (spoolInfo, error) {
	var sum spoolInfo
	var first error
	seen := map[string]bool{}
	for i, dir := range cfg.SpoolDirs() {
		si, err := scanSpool(dir, seen)
		if i == 0 {
			first = err
		}
		sum.pending += si.pending
		sum.fullest = max(sum.fullest, si.pending)
		sum.bytes += si.bytes
		sum.corrupt = append(sum.corrupt, si.corrupt...)
		sum.bad += si.bad
	}
	if errors.Is(first, os.ErrNotExist) && sum.pending+sum.bad > 0 {
		first = nil
	}
	return sum, first
}

func checkSpool(cfg *config.Config) []finding {
	const area = "Spool"
	si, err := scanSpools(cfg)
	if errors.Is(err, os.ErrNotExist) {
		return []finding{{level: lvOK, area: area, msg: "vacío"}}
	}
	if err != nil {
		return []finding{{level: lvFail, area: area, msg: err.Error()}}
	}
	limit := spoolLimit()
	var fs []finding
	size := fmt.Sprintf("%d eventos pendientes (%.1f MB, tope %d)", si.pending, float64(si.bytes)/(1<<20), limit)
	switch {
	case si.fullest >= limit:
		fs = append(fs, finding{level: lvFail, area: area, msg: size + ": llegó al tope y los eventos nuevos se pierden",
			hint: "abrí Agent Huddle para que los ingiera"})
	case si.fullest*5 >= limit*4:
		fs = append(fs, finding{level: lvInfo, area: area, msg: size + ": cerca del tope", hint: "abrí Agent Huddle para que los ingiera"})
	default:
		fs = append(fs, finding{level: lvOK, area: area, msg: size})
	}
	if len(si.corrupt) > 0 {
		fs = append(fs, finding{level: lvFail, area: area, msg: fmt.Sprintf("%d dañado(s) que no se pueden leer", len(si.corrupt)),
			hint: cmdName + " doctor --fix los aparta en spool\\bad (no los borra)", repair: repairSpool})
	}
	if si.bad > 0 {
		fs = append(fs, finding{level: lvInfo, area: area, msg: fmt.Sprintf("%d archivo(s) apartados en spool\\bad", si.bad),
			hint: "se borran solos al vencer la retención"})
	}
	return fs
}

func checkPort(port int) finding {
	const area = "Puerto"
	if h, answered := probeServer(port); answered && healthy(port) {
		return finding{level: lvOK, area: area, msg: fmt.Sprintf("%d: lo usa Agent Huddle (versión %v)", port, h["version"])}
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return finding{level: lvFail, area: area, msg: fmt.Sprintf("%d: ocupado por otro programa", port),
			hint: `cerrá ese programa o elegí otro puerto con "port" en config.json`}
	}
	ln.Close()
	return finding{level: lvOK, area: area, msg: fmt.Sprintf("%d: libre", port)}
}

func applyRepair(w io.Writer, cfg *config.Config, env doctorEnv, r repair) {
	switch r {
	case repairHooks:
		repairHookEntries(w, env)
	case repairSpool:
		si, err := scanSpools(cfg)
		if err != nil {
			fmt.Fprintln(w, "  Spool:", err)
			return
		}
		moved := 0
		for _, p := range si.corrupt {
			if err := server.QuarantineSpool(filepath.Dir(p), filepath.Base(p)); err != nil {
				fmt.Fprintf(w, "  Spool: no se pudo apartar %s: %v\n", p, err)
				continue
			}
			moved++
		}
		fmt.Fprintf(w, "  Spool: %d archivo(s) dañado(s) apartados en spool%cbad\n", moved, filepath.Separator)
	case repairDisabled:
		repairDisableAll(w, env)
	case repairWebView2:
		fmt.Fprintln(w, "  WebView2: Agent Huddle no lo instala. Descargalo de Microsoft:", webview2Link)
	}
}

// repairDisableAll removes "disableAllHooks": true after the user confirms. The switch silences
// every program's hooks, so the question says that turning it off re-enables them all.
func repairDisableAll(w io.Writer, env doctorEnv) {
	sp, err := claudeSettingsPath()
	if err != nil {
		fmt.Fprintln(w, "  Hooks:", err)
		return
	}
	fmt.Fprintln(w, "  Archivo:", sp)
	if !env.confirm(`  ¿Quitar "disableAllHooks": true? Vuelven a correr los hooks de Agent Huddle y también los de otros programas (antes se guarda una copia de settings.json)`) {
		fmt.Fprintln(w, "  Hooks: no se modificó nada;", disabledHint(sp))
		return
	}
	res, err := install.EnableHooks(sp, false)
	if err != nil {
		fmt.Fprintln(w, "  Hooks:", err)
		return
	}
	fmt.Fprintln(w, "  Hooks: se quitó disableAllHooks; Claude Code vuelve a ejecutar los hooks.")
	if res.BackupPath != "" {
		fmt.Fprintln(w, "  Backup:", res.BackupPath)
	}
}

func repairHookEntries(w io.Writer, env doctorEnv) {
	sp, err := claudeSettingsPath()
	if err != nil {
		fmt.Fprintln(w, "  Hooks:", err)
		return
	}
	if env.hookExe == "" || !fileExists(env.hookExe) {
		fmt.Fprintln(w, "  Hooks: no se encontró el programa instalado; reinstalá Agent Huddle (Setup.exe o huddle setup).")
		return
	}
	preview, err := install.Install(sp, env.hookExe, true)
	if err != nil {
		fmt.Fprintln(w, "  Hooks:", err)
		return
	}
	if preview.Unchanged {
		fmt.Fprintln(w, "  Hooks: no hay nada que cambiar.")
		return
	}
	fmt.Fprintln(w, "  Archivo:", sp)
	fmt.Fprintln(w, "  Programa que ejecutará Claude:", env.hookExe)
	for _, l := range strings.Split(preview.DescribeChanges(), "\n") {
		fmt.Fprintln(w, "  "+l)
	}
	if !env.confirm("  ¿Volver a registrar los hooks? (antes se guarda una copia de settings.json)") {
		fmt.Fprintln(w, "  Hooks: no se modificó nada.")
		return
	}
	res, err := install.Install(sp, env.hookExe, false)
	if err != nil {
		fmt.Fprintln(w, "  Hooks:", err)
		return
	}
	fmt.Fprintln(w, "  Hooks: registrados de nuevo.")
	if res.BackupPath != "" {
		fmt.Fprintln(w, "  Backup:", res.BackupPath)
	}
}
