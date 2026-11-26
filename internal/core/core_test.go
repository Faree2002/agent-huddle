package core

import (
	"strings"
	"testing"
)

func validEvent() Event {
	return Event{Provider: "x-prov", ProviderEvent: "E", ProviderSessionID: "s1", AgentID: MainAgent,
		Type: ToolStarted, Identity: IdentityDeclared, HookTS: 1}
}

func TestValidate(t *testing.T) {
	e := validEvent()
	e.Finalize([]byte("{}"))
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if e.SchemaVersion != SchemaVersion || e.SessionID != "x-prov:s1" || !strings.HasPrefix(e.EventID, "ev_") {
		t.Errorf("finalize: %+v", e)
	}
	bad := []func(*Event){
		func(e *Event) { e.Provider = "" },
		func(e *Event) { e.ProviderSessionID = strings.Repeat("x", MaxIDLen+1) },
		func(e *Event) { e.Type = "made.up" },
		func(e *Event) { e.ParentAgentID = "p" }, // parent without provenance
		func(e *Event) { e.ParentAgentID, e.ParentProvenance = "p", "guessed" },
		func(e *Event) { e.Identity = "" },
		func(e *Event) { e.HookTS = 0 },
		func(e *Event) { e.Detail = map[string]any{"big": strings.Repeat("x", MaxDetailBytes)} },
	}
	for i, f := range bad {
		e := validEvent()
		f(&e)
		if err := e.Validate(); err == nil {
			t.Errorf("caso %d aceptado", i)
		}
	}
}

func TestSessionKeyNamespacing(t *testing.T) {
	if SessionKey(LegacyProvider, "abc") != "abc" {
		t.Error("legacy provider must keep raw ids (schema v1 compatibility)")
	}
	if SessionKey("codex", "abc") == SessionKey(LegacyProvider, "abc") {
		t.Error("ids from different providers collide")
	}
}

type fakeAdapter struct {
	id   string
	caps CapabilitySet
}

func (f fakeAdapter) Info() ProviderInfo {
	return ProviderInfo{ID: f.id, Name: "Fake", Short: "F"}
}
func (f fakeAdapter) Capabilities() CapabilitySet                         { return f.caps }
func (f fakeAdapter) Delivery() Delivery                                  { return DeliveryPost }
func (f fakeAdapter) Slim(b []byte) ([]byte, error)                       { return b, nil }
func (f fakeAdapter) CheckShape(map[string]any) (Shape, string)           { return ShapeNeutral, "" }
func (f fakeAdapter) Normalize(map[string]any, Envelope) ([]Event, error) { return nil, nil }

func fullCaps() CapabilitySet {
	c := CapabilitySet{}
	for _, k := range AllCapabilityKeys {
		c[k] = Capability{State: CapAvailable}
		if strings.HasPrefix(k, "control.") {
			c[k] = Capability{State: CapUnavailable, Note: "auditoría pendiente"}
		}
	}
	return c
}

func TestValidateAdapter(t *testing.T) {
	if err := ValidateAdapter(fakeAdapter{"fake-prov", fullCaps()}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(CapabilitySet) (string, CapabilitySet){
		"control habilitado": func(c CapabilitySet) (string, CapabilitySet) {
			c[CapControlApprove] = Capability{State: CapAvailable}
			return "fake-prov", c
		},
		"parcial sin nota": func(c CapabilitySet) (string, CapabilitySet) {
			c[CapObserveTools] = Capability{State: CapPartial}
			return "fake-prov", c
		},
		"clave inventada": func(c CapabilitySet) (string, CapabilitySet) {
			c["observe.mind_reading"] = Capability{State: CapAvailable}
			return "fake-prov", c
		},
		"clave faltante": func(c CapabilitySet) (string, CapabilitySet) {
			delete(c, CapObserveTasks)
			return "fake-prov", c
		},
		"id inválido": func(c CapabilitySet) (string, CapabilitySet) { return "Bad ID", c },
	}
	for name, mut := range cases {
		id, caps := mut(fullCaps())
		if err := ValidateAdapter(fakeAdapter{id, caps}); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}
