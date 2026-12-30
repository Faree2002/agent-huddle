// Package install adds or removes Agent Huddle's observation hooks in a JSON settings file that
// uses the Claude Code hooks layout. The engine is provider-independent: callers pass the events
// and the provider id written into each entry (`huddle hook --provider <id> --agent-huddle`).
//
// Guarantees: idempotent, preserves every other setting and every other hook, keeps the user's
// top-level key order, writes a timestamped backup and replaces the file atomically.
package install

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
)

// Marker is the extra argument that identifies hooks owned by Agent Huddle.
const Marker = "--agent-huddle"

// ObservedEvents are the Claude Code events registered by Install (async, observation only).
var ObservedEvents = claudecode.HookEvents

// Result describes what Apply did (or would do in dry-run).
type Result struct {
	SettingsPath string
	BackupPath   string
	Added        []string // events where a Huddle hook was added
	Updated      []string // events where an existing Huddle hook was refreshed (e.g. new exe path)
	Removed      []string
	Unchanged    bool
	Output       []byte
}

// Install registers the Claude Code observation hooks (kept for compatibility).
func Install(settingsPath, exe string, dryRun bool) (*Result, error) {
	return InstallFor(settingsPath, exe, claudecode.ID, ObservedEvents, dryRun)
}

// InstallFor registers `exe hook --provider <provider> --agent-huddle` for every event. Existing
// Agent Huddle entries (including pre-multi-provider ones without --provider) are refreshed in
// place, never duplicated.
func InstallFor(settingsPath, exe, provider string, events []string, dryRun bool) (*Result, error) {
	return installWith(settingsPath, func(string) (map[string]any, error) { return entry(exe, provider), nil }, false, events, dryRun)
}

func installWith(settingsPath string, entryFor func(event string) (map[string]any, error), versioned bool, events []string, dryRun bool) (*Result, error) {
	return modifyRoot(settingsPath, dryRun, func(root, hooks *ordered, r *Result) error {
		if _, ok := root.vals["version"]; versioned && !ok {
			root.set("version", json.RawMessage("1"))
		}
		for _, ev := range events {
			want, err := entryFor(ev)
			if err != nil {
				return err
			}
			groups, err := hooks.array(ev)
			if err != nil {
				return err
			}
			found, updated := false, false
			var keepGroups []map[string]any
			for _, g := range groups {
				hs, _ := g["hooks"].([]any)
				var out []any
				hadOurs := false
				for _, h := range hs {
					hm, ok := h.(map[string]any)
					if !ok || !isOurs(hm) {
						out = append(out, h)
						continue
					}
					hadOurs = true
					if found { // duplicate Huddle entry: drop it
						updated = true
						continue
					}
					found = true
					if !sameEntry(hm, want) {
						updated = true
					}
					out = append(out, want)
				}
				if hadOurs && len(out) == 0 {
					continue
				}
				g["hooks"] = out
				keepGroups = append(keepGroups, g)
			}
			groups = keepGroups
			if updated {
				r.Updated = append(r.Updated, ev)
			}
			if !found {
				groups = append(groups, map[string]any{"hooks": []any{want}})
				r.Added = append(r.Added, ev)
			}
			if err := hooks.setArray(ev, groups); err != nil {
				return err
			}
		}
		return nil
	})
}

// Uninstall removes only Huddle's entries; everything else is left untouched.
func Uninstall(settingsPath string, dryRun bool) (*Result, error) {
	return modifyRoot(settingsPath, dryRun, func(root, hooks *ordered, r *Result) error {
		if cur, ok := root.vals["statusLine"]; ok && ourStatusLine(cur) {
			root.delete("statusLine")
			r.Removed = append(r.Removed, "statusLine")
		}
		for _, ev := range append([]string(nil), hooks.keys...) {
			groups, err := hooks.array(ev)
			if err != nil {
				continue // not an array: not ours, leave as is
			}
			changed := false
			var keep []map[string]any
			for _, g := range groups {
				hs, _ := g["hooks"].([]any)
				var rest []any
				for _, h := range hs {
					if hm, ok := h.(map[string]any); ok && isOurs(hm) {
						changed = true
						continue
					}
					rest = append(rest, h)
				}
				if len(rest) == 0 && len(hs) > 0 {
					continue
				}
				g["hooks"] = rest
				keep = append(keep, g)
			}
			if !changed {
				continue
			}
			r.Removed = append(r.Removed, ev)
			if len(keep) == 0 {
				hooks.delete(ev)
			} else if err := hooks.setArray(ev, keep); err != nil {
				return err
			}
		}
		return nil
	})
}

// Status reports which observed events currently have a Huddle hook and whether hooks are disabled.
func Status(settingsPath string) (installed []string, missing []string, disabled bool, err error) {
	return statusOf(settingsPath, ObservedEvents)
}

func statusOf(settingsPath string, events []string) (installed []string, missing []string, disabled bool, err error) {
	b, err := os.ReadFile(settingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, events, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		return nil, nil, false, fmt.Errorf("%s no es JSON válido: %w", settingsPath, err)
	}
	disabled, _ = root["disableAllHooks"].(bool)
	hooks, _ := root["hooks"].(map[string]any)
	for _, ev := range events {
		ok := false
		groups, _ := hooks[ev].([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			for _, h := range hs {
				if hm, isMap := h.(map[string]any); isMap && isOurs(hm) {
					ok = true
				}
			}
		}
		if ok {
			installed = append(installed, ev)
		} else {
			missing = append(missing, ev)
		}
	}
	return installed, missing, disabled, nil
}

func entry(exe, provider string) map[string]any {
	return map[string]any{
		"type":    "command",
		"command": exe,
		"args":    []any{"hook", "--provider", provider, Marker},
		"async":   true,
		"timeout": float64(15),
	}
}

func isOurs(h map[string]any) bool {
	args, _ := h["args"].([]any)
	for _, a := range args {
		if s, _ := a.(string); s == Marker {
			return true
		}
	}
	// Providers without "args" carry the whole command line in "command".
	c, _ := h["command"].(string)
	return slices.Contains(strings.Fields(c), Marker) || strings.HasSuffix(c, " "+Marker+`"`)
}

func sameEntry(a, b map[string]any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return bytes.Equal(ja, jb)
}

// EnableHooks removes "disableAllHooks": true from settings.json (with a backup), so Claude Code
// runs hooks again. That switch also silences other programs' hooks, so callers must ask first.
func EnableHooks(settingsPath string, dryRun bool) (*Result, error) {
	return modifyRoot(settingsPath, dryRun, func(root, _ *ordered, r *Result) error {
		if raw, ok := root.vals["disableAllHooks"]; ok && string(bytes.TrimSpace(raw)) == "true" {
			root.delete("disableAllHooks")
			r.Updated = append(r.Updated, "disableAllHooks")
		}
		return nil
	})
}

func modify(settingsPath string, dryRun bool, f func(*ordered, *Result) error) (*Result, error) {
	return modifyRoot(settingsPath, dryRun, func(_, hooks *ordered, r *Result) error { return f(hooks, r) })
}

// modifyRoot is modify with access to the top-level settings object as well as "hooks".
func modifyRoot(settingsPath string, dryRun bool, f func(root, hooks *ordered, r *Result) error) (*Result, error) {
	// If settings.json is a symlink (dotfile managers), edit the real file so the link survives.
	if real, err := filepath.EvalSymlinks(settingsPath); err == nil {
		settingsPath = real
	}
	r := &Result{SettingsPath: settingsPath}
	orig, err := os.ReadFile(settingsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	root := &ordered{vals: map[string]json.RawMessage{}}
	if len(bytes.TrimSpace(orig)) > 0 {
		if root, err = parseOrdered(orig); err != nil {
			return nil, fmt.Errorf("%s no es JSON válido (no se modificó nada): %w", settingsPath, err)
		}
	}
	hooks := &ordered{vals: map[string]json.RawMessage{}}
	if raw, ok := root.vals["hooks"]; ok {
		if hooks, err = parseOrdered(raw); err != nil {
			return nil, fmt.Errorf(`"hooks" no es un objeto: %w`, err)
		}
	}
	if err := f(root, hooks, r); err != nil {
		return nil, err
	}
	if len(hooks.keys) == 0 {
		root.delete("hooks")
	} else {
		hb, err := hooks.marshal()
		if err != nil {
			return nil, err
		}
		root.set("hooks", hb)
	}
	out, err := root.marshal()
	if err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, out, "", "  "); err != nil {
		return nil, err
	}
	pretty.WriteByte('\n')
	r.Output = pretty.Bytes()
	if len(r.Added)+len(r.Updated)+len(r.Removed) == 0 {
		r.Unchanged = true
		return r, nil
	}
	if dryRun {
		return r, nil
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return nil, err
	}
	if len(orig) > 0 {
		// O_EXCL: never overwrite an earlier backup (two changes within the same second).
		base := settingsPath + ".bak-huddle-" + time.Now().Format("20060102-150405")
		var f *os.File
		var err error
		for i := 0; i < 100; i++ {
			r.BackupPath = base
			if i > 0 {
				r.BackupPath = fmt.Sprintf("%s-%d", base, i)
			}
			f, err = os.OpenFile(r.BackupPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if !errors.Is(err, os.ErrExist) {
				break
			}
		}
		if err != nil {
			return nil, fmt.Errorf("no se pudo crear el backup: %w", err)
		}
		_, err = f.Write(orig)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("no se pudo crear el backup: %w", err)
		}
	}
	tmp := settingsPath + ".huddle-tmp"
	if err := os.WriteFile(tmp, r.Output, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, settingsPath); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return r, nil
}

// ---- ordered JSON object (keeps the user's key order) ----

type ordered struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseOrdered(b []byte) (*ordered, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errors.New("se esperaba un objeto JSON")
	}
	o := &ordered{vals: map[string]json.RawMessage{}}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		k, _ := kt.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if _, dup := o.vals[k]; !dup {
			o.keys = append(o.keys, k)
		}
		o.vals[k] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return o, nil
}

func (o *ordered) set(k string, v json.RawMessage) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *ordered) delete(k string) {
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, kk := range o.keys {
		if kk == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

func (o *ordered) array(k string) ([]map[string]any, error) {
	raw, ok := o.vals[k]
	if !ok {
		return nil, nil
	}
	var arr []map[string]any
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, fmt.Errorf("hooks.%s tiene un formato inesperado: %w", k, err)
	}
	return arr, nil
}

func (o *ordered) setArray(k string, arr []map[string]any) error {
	b, err := json.Marshal(arr)
	if err != nil {
		return err
	}
	o.set(k, b)
	return nil
}

func (o *ordered) marshal() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(o.vals[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// DescribeChanges is a human summary in Spanish.
func (r *Result) DescribeChanges() string {
	var b strings.Builder
	if r.Unchanged {
		return "Sin cambios: los hooks de Agent Huddle ya estaban configurados así."
	}
	if len(r.Added) > 0 {
		fmt.Fprintf(&b, "Agregados (%d): %s\n", len(r.Added), strings.Join(r.Added, ", "))
	}
	if len(r.Updated) > 0 {
		fmt.Fprintf(&b, "Actualizados (%d): %s\n", len(r.Updated), strings.Join(r.Updated, ", "))
	}
	if len(r.Removed) > 0 {
		fmt.Fprintf(&b, "Quitados (%d): %s\n", len(r.Removed), strings.Join(r.Removed, ", "))
	}
	return strings.TrimRight(b.String(), "\n")
}

// ForeignHooks lists the commands of hooks that do NOT belong to Agent Huddle (other tools), so
// the installer can show the user they will be preserved. Missing settings → nil, nil.
func ForeignHooks(settingsPath string) ([]string, error) {
	b, err := os.ReadFile(settingsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Hooks map[string][]struct {
			Hooks []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%s no es JSON válido: %w", settingsPath, err)
	}
	seen := map[string]bool{}
	var out []string
	for _, groups := range doc.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if isOurs(h) {
					continue
				}
				c, _ := h["command"].(string)
				if c == "" {
					c, _ = h["url"].(string)
				}
				if c == "" {
					c, _ = h["type"].(string)
				}
				if c != "" && !seen[c] {
					seen[c] = true
					out = append(out, c)
				}
			}
		}
	}
	sort.Strings(out)
	return out, nil
}
