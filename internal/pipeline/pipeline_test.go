package pipeline

import (
	"encoding/json"
	"testing"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/providers/conformance"
)

// reg is the real registry plus a deliberately broken adapter, to prove isolation.
type reg struct{}

func (reg) Get(id string) (core.Adapter, bool) {
	if id == "broken" {
		return broken{}, true
	}
	return providers.Get(id)
}
func (reg) All() []core.Adapter { return append(providers.All(), broken{}) }

type broken struct{}

func (broken) Info() core.ProviderInfo {
	return core.ProviderInfo{ID: "broken", Name: "Broken", Short: "B"}
}
func (broken) Capabilities() core.CapabilitySet                              { return nil }
func (broken) Delivery() core.Delivery                                       { return core.DeliveryPost }
func (broken) Slim(b []byte) ([]byte, error)                                 { return b, nil }
func (broken) CheckShape(map[string]any) (core.Shape, string)                { return core.ShapeNeutral, "" }
func (broken) Normalize(map[string]any, core.Envelope) ([]core.Event, error) { panic("adapter bug") }

const claudePayload = `{"session_id":"s1","prompt_id":"p1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"ls"}}`

func env(v int, provider, payload string) core.Envelope {
	return core.Envelope{V: v, Provider: provider, HookTS: 1000, Payload: json.RawMessage(payload)}
}

func TestIdentification(t *testing.T) {
	// v2 + Claude-only fields → verified
	evs, rej := Process(reg{}, env(2, "claude-code", claudePayload), core.OriginLive, 2000)
	if rej != nil || evs[0].Identity != core.IdentityVerified || evs[0].Provider != "claude-code" {
		t.Fatalf("v2 claude: %+v %+v", evs, rej)
	}
	// v1 (legacy install) → legacy identity, same provider
	evs, rej = Process(reg{}, env(1, "", claudePayload), core.OriginLive, 2000)
	if rej != nil || evs[0].Identity != core.IdentityLegacy {
		t.Fatalf("v1: %+v %+v", evs, rej)
	}
	// Codex / Copilot / Gemini payloads arriving through a Claude (or legacy) hook are rejected,
	// never stored as Claude Code.
	for name, raw := range conformance.ForeignSamples {
		for _, e := range []core.Envelope{env(1, "", string(raw)), env(2, "claude-code", string(raw))} {
			evs, rej := Process(reg{}, e, core.OriginLive, 2000)
			if rej == nil || rej.Reason != ReasonMismatch || len(evs) != 0 {
				t.Errorf("%s (v%d) aceptado como Claude: %+v", name, e.V, evs)
			}
		}
	}
}

func TestEnvelopeVersionsAndUnknownProviders(t *testing.T) {
	cases := map[string]struct {
		e      core.Envelope
		reason string
	}{
		"sobre futuro":            {env(core.EnvelopeVersion+1, "claude-code", claudePayload), ReasonEnvelopeVersion},
		"sobre cero":              {env(0, "claude-code", claudePayload), ReasonEnvelopeVersion},
		"proveedor no registrado": {env(2, "skynet", claudePayload), ReasonUnknownProvider},
		"proveedor vacío en v2":   {env(2, "", claudePayload), ReasonUnknownProvider},
		"json inválido":           {env(2, "claude-code", `[1,2]`), ReasonInvalidJSON},
		"sin sesión":              {env(2, "claude-code", `{"hook_event_name":"Stop","prompt_id":"p"}`), ReasonNoSession},
	}
	for name, c := range cases {
		evs, rej := Process(reg{}, c.e, core.OriginLive, 2000)
		if rej == nil || rej.Reason != c.reason || evs != nil {
			t.Errorf("%s: got %+v %+v", name, evs, rej)
		}
	}
}

func TestAdapterIsolation(t *testing.T) {
	_, rej := Process(reg{}, env(2, "broken", `{"session_id":"x"}`), core.OriginLive, 2000)
	if rej == nil || rej.Reason != ReasonAdapterPanic {
		t.Fatalf("panic no aislado: %+v", rej)
	}
	// Other providers keep working after a broken adapter failed.
	if evs, rej := Process(reg{}, env(2, "claude-code", claudePayload), core.OriginLive, 2000); rej != nil || len(evs) != 1 {
		t.Fatalf("claude afectado: %+v", rej)
	}
}

func TestProvenanceIsSetByCore(t *testing.T) {
	evs, _ := Process(reg{}, env(2, "claude-code", claudePayload), core.OriginDeferred, 2000)
	e := evs[0]
	if e.Origin != core.OriginDeferred || e.ReceivedAt != 2000 || e.HookTS != 1000 || e.TimestampSource != "hook" || e.SchemaVersion != core.SchemaVersion {
		t.Errorf("procedencia: %+v", e)
	}
}
