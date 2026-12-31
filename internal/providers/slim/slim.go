// Package slim holds the payload reductions several adapters share. They run in the hook process.
package slim

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

const maxBytes = 256 << 10

// Invalid is what a hook sends when a payload cannot be read: its size, never its text.
func Invalid(raw []byte) ([]byte, error) {
	return json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
}

// Object reads a payload, or returns nil when it is not a JSON object.
func Object(raw []byte) map[string]any {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}

// Marshal writes the reduced payload, or an invalid mark when it is still too large.
func Marshal(out map[string]any, raw []byte) ([]byte, error) {
	b, err := json.Marshal(out)
	if err != nil || len(b) > maxBytes {
		return Invalid(raw)
	}
	return b, nil
}

// Scalars copies the listed fields that hold a plain value.
func Scalars(out, m map[string]any, keys ...string) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			out[k] = sanitize.Trunc(v, 1000)
		case bool, float64:
			out[k] = v
		}
	}
}

// Put stores a redacted, trimmed text, if there is any.
func Put(d map[string]any, k, v string, n int) {
	if v != "" {
		d[k] = sanitize.Clean(v, n)
	}
}

// ArgNames records only the names of a tool's arguments, never their values.
func ArgNames(d, input map[string]any) {
	keys := make([]string, 0, len(input))
	for k := range input {
		keys = append(keys, sanitize.Trunc(k, 100))
	}
	sort.Strings(keys)
	if len(keys) > 40 {
		keys = keys[:40]
	}
	if len(keys) > 0 {
		d["input_keys"] = keys
	}
}

// Questions keeps the questions a tool asks the user, with the labels of their options.
func Questions(v any) []map[string]any {
	qs, _ := v.([]any)
	var out []map[string]any
	for _, q := range qs {
		qm, ok := q.(map[string]any)
		if !ok || len(out) == 10 {
			continue
		}
		opts := []string{}
		os, _ := qm["options"].([]any)
		for _, o := range os {
			label, _ := o.(string)
			if om, ok := o.(map[string]any); ok {
				label = sanitize.Str(om, "label")
			}
			if label != "" && len(opts) < 10 {
				opts = append(opts, sanitize.Clean(label, 100))
			}
		}
		out = append(out, map[string]any{
			"question": sanitize.Clean(sanitize.Str(qm, "question"), 400),
			"header":   sanitize.Clean(sanitize.Str(qm, "header"), 40), "options": opts, "multiSelect": false,
		})
	}
	return out
}

// Detail copies the reduced tool input of a payload.
func Detail(m map[string]any) map[string]any {
	d := map[string]any{}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		for k, v := range ti {
			d[k] = v
		}
	}
	return d
}

// URL returns the first web address in a text.
func URL(s string) string {
	for _, w := range strings.Fields(s) {
		if i := strings.Index(w, "http"); i >= 0 && (strings.HasPrefix(w[i:], "http://") || strings.HasPrefix(w[i:], "https://")) {
			return strings.TrimRight(w[i:], `.,;:)>"'`)
		}
	}
	return ""
}
