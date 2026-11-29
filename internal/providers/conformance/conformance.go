// Package conformance is the contract test kit every provider adapter must pass. A new adapter
// gets the whole battery by calling Run from its own test.
package conformance

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
)

// Suite describes the adapter under test and its sample payloads.
type Suite struct {
	Adapter core.Adapter
	// Valid are real (anonymised) payloads from this provider, as the hook receives them.
	Valid [][]byte
	// Unknown is a valid payload with an event name the adapter does not know.
	Unknown []byte
	// NoSession is a payload without session id.
	NoSession []byte
	// Foreign are payloads from OTHER providers that must not be accepted as this one.
	Foreign map[string][]byte
	// ContentProbe is a payload whose tool input carries file content and a secret; Slim must
	// drop/redact both. Probe values are ContentMarker and a fake key built at runtime.
	ContentProbe func(secret string) []byte
}

// fixedTS makes normalization reproducible in tests.
var fixedTS = time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC).UnixNano()

// ContentMarker must never appear in a slimmed payload.
const ContentMarker = "CONTENIDO-PRIVADO-DE-PRUEBA"

// SlimBudget is the maximum time Slim may take for one payload (hook latency budget).
const SlimBudget = 50 * time.Millisecond

// Run executes the contract.
func Run(t *testing.T, s Suite) {
	t.Helper()
	a := s.Adapter
	id := a.Info().ID

	t.Run("declaration", func(t *testing.T) {
		if err := core.ValidateAdapter(a); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("valid payloads normalize to valid events", func(t *testing.T) {
		if len(s.Valid) == 0 {
			t.Fatal("se necesita al menos un payload real")
		}
		for i, raw := range s.Valid {
			evs := mustNormalize(t, a, raw)
			for _, e := range evs {
				if e.Provider != id {
					t.Errorf("#%d: provider %q, want %q", i, e.Provider, id)
				}
				e.Identity = core.IdentityDeclared
				e.Finalize(raw)
				if err := e.Validate(); err != nil {
					t.Errorf("#%d %s: evento inválido: %v", i, e.ProviderEvent, err)
				}
				if e.ParentAgentID != "" && e.ParentProvenance == "" {
					t.Errorf("#%d: padre sin procedencia", i)
				}
			}
		}
	})

	t.Run("unknown event maps to unknown", func(t *testing.T) {
		evs := mustNormalize(t, a, s.Unknown)
		if len(evs) != 1 || evs[0].Type != core.Unknown || evs[0].ProviderEvent == "" {
			t.Fatalf("got %+v", evs)
		}
	})

	t.Run("missing session is ErrNoSession", func(t *testing.T) {
		_, err := normalize(a, s.NoSession)
		if !errors.Is(err, core.ErrNoSession) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("optional fields absent", func(t *testing.T) {
		// Keep only the session id and event name of each valid payload.
		for _, raw := range s.Valid {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			min := map[string]any{}
			for k, v := range m {
				if strings.Contains(strings.ToLower(k), "session") || strings.Contains(strings.ToLower(k), "event") {
					min[k] = v
				}
			}
			b, _ := json.Marshal(min)
			if _, err := normalize(a, b); err != nil {
				t.Errorf("payload mínimo falló: %v (%s)", err, b)
			}
		}
	})

	t.Run("foreign payloads are not accepted", func(t *testing.T) {
		for name, raw := range s.Foreign {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			if shape, _ := a.CheckShape(m); shape != core.ShapeMismatch {
				t.Errorf("payload de %s aceptado como %s", name, id)
			}
		}
	})

	t.Run("own payloads are never rejected by shape", func(t *testing.T) {
		for i, raw := range s.Valid {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			if shape, why := a.CheckShape(m); shape == core.ShapeMismatch {
				t.Errorf("#%d rechazado: %s", i, why)
			}
		}
	})

	t.Run("slim drops content and secrets", func(t *testing.T) {
		secret := "sk-" + "ant-" + strings.Repeat("Q", 28)
		out, err := a.Slim(s.ContentProbe(secret))
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{ContentMarker, secret} {
			if strings.Contains(string(out), leak) {
				t.Errorf("Slim filtra %q", leak[:10])
			}
		}
	})

	t.Run("slim never returns raw input", func(t *testing.T) {
		for _, bad := range [][]byte{[]byte("no es json " + ContentMarker), []byte(`["array"]`), []byte(`{"a":` + strings.Repeat("[", 5000))} {
			out, err := a.Slim(bad)
			if err == nil && strings.Contains(string(out), ContentMarker) {
				t.Errorf("Slim devolvió el contenido crudo")
			}
		}
	})

	t.Run("slim latency budget", func(t *testing.T) {
		if raceEnabled {
			t.Skip("el detector de carreras distorsiona la latencia")
		}
		big := s.ContentProbe(strings.Repeat("x", 1<<20))
		// Best of 3: a single wall-clock sample on a shared CI runner can be delayed by the
		// scheduler alone. The fastest run measures the code's own cost; a real regression is slow
		// every time and still fails.
		best := time.Duration(1<<63 - 1)
		for i := 0; i < 3; i++ {
			start := time.Now()
			if _, err := a.Slim(big); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
		}
		if best > SlimBudget {
			t.Errorf("Slim tardó %v en el mejor de 3 intentos (presupuesto %v)", best, SlimBudget)
		}
	})

	t.Run("normalize survives mutated payloads", func(t *testing.T) {
		r := rand.New(rand.NewSource(1))
		values := []any{nil, 0, -1, 1e308, "", strings.Repeat("ñ", 300), true, []any{}, map[string]any{}, []any{1, "x"}}
		for _, raw := range s.Valid {
			var base map[string]any
			_ = json.Unmarshal(raw, &base)
			keys := make([]string, 0, len(base))
			for k := range base {
				keys = append(keys, k)
			}
			for i := 0; i < 200; i++ {
				m := map[string]any{}
				for k, v := range base {
					m[k] = v
				}
				k := keys[r.Intn(len(keys))]
				m[k] = values[r.Intn(len(values))]
				if _, err := normalize(a, mustJSON(m)); err != nil && !errors.Is(err, core.ErrNoSession) && !strings.HasPrefix(err.Error(), "panic") {
					continue // a clean error is acceptable
				} else if err != nil && strings.HasPrefix(err.Error(), "panic") {
					t.Fatalf("Normalize hizo panic con %s=%v: %v", k, m[k], err)
				}
			}
		}
	})

	t.Run("deterministic ids", func(t *testing.T) {
		raw := s.Valid[0]
		e1 := mustNormalize(t, a, raw)[0]
		e2 := mustNormalize(t, a, raw)[0]
		e1.Finalize(raw)
		e2.Finalize(raw)
		if e1.EventID != e2.EventID || e1.ContentHash != e2.ContentHash {
			t.Error("event_id no determinístico")
		}
	})
}

func normalize(a core.Adapter, raw []byte) (evs []core.Event, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	slim, err := a.Slim(raw)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(slim, &m); err != nil {
		return nil, err
	}
	return a.Normalize(m, core.Envelope{V: core.EnvelopeVersion, Provider: a.Info().ID, HookTS: fixedTS})
}

func mustNormalize(t *testing.T, a core.Adapter, raw []byte) []core.Event {
	t.Helper()
	evs, err := normalize(a, raw)
	if err != nil {
		t.Fatalf("normalize: %v (%s)", err, truncate(raw))
	}
	return evs
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func truncate(b []byte) string {
	if len(b) > 120 {
		return string(b[:120]) + "…"
	}
	return string(b)
}

// ForeignSamples are synthetic payloads shaped like other providers' official hook inputs
// (field names from their official schemas/docs). Adapters use them in their Foreign set.
var ForeignSamples = map[string][]byte{
	// openai/codex codex-rs/hooks/schema/generated/pre-tool-use.command.input.schema.json
	"codex": []byte(`{"session_id":"s","turn_id":"t1","cwd":"/w","hook_event_name":"PreToolUse","model":"m","permission_mode":"default","tool_name":"shell","tool_input":{"command":"ls"},"tool_use_id":"c1","transcript_path":"/t"}`),
	// github/docs content/copilot/reference/hooks-reference.md (camelCase format)
	"copilot-cli": []byte(`{"sessionId":"s","timestamp":1764000000000,"cwd":"/w","hookEventName":"preToolUse","toolName":"bash","toolArgs":"{\"command\":\"ls\"}"}`),
	// google-gemini/gemini-cli docs/hooks/reference.md (base input schema)
	"gemini-cli": []byte(`{"session_id":"s","transcript_path":"/t","cwd":"/w","hook_event_name":"BeforeTool","timestamp":"2026-11-26T10:00:00Z","tool_name":"run_shell_command","tool_input":{"command":"ls"}}`),
}
