// Package pipeline turns a hook envelope into validated canonical events. It is where the core
// enforces, for every provider alike: envelope versioning, unambiguous provider identification,
// adapter isolation (a failing adapter cannot crash Huddle or affect other providers) and event
// validation. Rejected envelopes are reported with a reason, never guessed or partially stored.
package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Faree2002/agent-huddle/internal/core"
)

// MaxPayload is the largest slimmed payload accepted (adapters slim to ≤ 256 KiB).
const MaxPayload = 1 << 20

// Registry is what the pipeline needs from the provider registry.
type Registry interface {
	Get(id string) (core.Adapter, bool)
	All() []core.Adapter
}

// Reject describes an envelope that produced no events. It carries metadata only, never payload.
type Reject struct {
	Provider      string `json:"provider"`
	Reason        string `json:"reason"` // stable code, see Reason* constants
	Detail        string `json:"detail"`
	ProviderEvent string `json:"provider_event"`
	Size          int    `json:"size"`
}

// Reject reason codes (stable: used in statistics and the UI).
const (
	ReasonEnvelopeVersion = "envelope_version"
	ReasonUnknownProvider = "unknown_provider"
	ReasonInvalidJSON     = "invalid_json"
	ReasonTooLarge        = "too_large"
	ReasonMismatch        = "provider_mismatch"
	ReasonNoSession       = "no_session"
	ReasonAdapterError    = "adapter_error"
	ReasonAdapterPanic    = "adapter_panic"
	ReasonInvalidEvent    = "invalid_event"
)

// Process validates the envelope, identifies the provider and runs its adapter.
func Process(reg Registry, env core.Envelope, origin string, receivedAt int64) ([]core.Event, *Reject) {
	rej := func(provider, reason, detail string) *Reject {
		return &Reject{Provider: provider, Reason: reason, Detail: detail, Size: len(env.Payload)}
	}
	if env.V < 1 || env.V > core.EnvelopeVersion {
		return nil, rej(env.Provider, ReasonEnvelopeVersion, fmt.Sprintf("versión de sobre %d no soportada (máximo %d)", env.V, core.EnvelopeVersion))
	}
	providerID, identity := env.Provider, core.IdentityDeclared
	if env.V == 1 {
		// Legacy hooks (Agent Huddle ≤ 0.3) did not declare a provider.
		providerID, identity = core.LegacyProvider, core.IdentityLegacy
	}
	ad, ok := reg.Get(providerID)
	if !ok {
		return nil, rej(providerID, ReasonUnknownProvider, "proveedor no registrado")
	}
	if len(env.Payload) > MaxPayload {
		return nil, rej(providerID, ReasonTooLarge, "payload demasiado grande")
	}
	var payload map[string]any
	if err := json.Unmarshal(env.Payload, &payload); err != nil || payload == nil {
		return nil, rej(providerID, ReasonInvalidJSON, "el payload no es un objeto JSON")
	}
	pe, _ := payload["hook_event_name"].(string)
	if pe == "" {
		pe, _ = payload["hookEventName"].(string)
	}

	shape, why := safeShape(ad, payload)
	switch shape {
	case core.ShapeMismatch:
		r := rej(providerID, ReasonMismatch, why+lookalike(reg, ad, payload))
		r.ProviderEvent = pe
		return nil, r
	case core.ShapeMatch:
		if env.V >= 2 { // a v1 envelope stays "legacy": the hook did not declare anything
			identity = core.IdentityVerified
		}
	}

	events, err := safeNormalize(ad, payload, env)
	if err != nil {
		reason := ReasonAdapterError
		switch {
		case errors.Is(err, core.ErrNoSession):
			reason = ReasonNoSession
		case errors.Is(err, errPanic):
			reason = ReasonAdapterPanic
		}
		r := rej(providerID, reason, err.Error())
		r.ProviderEvent = pe
		return nil, r
	}
	for i := range events {
		e := &events[i]
		e.Provider = providerID // an adapter cannot claim another provider's identity
		e.Identity = identity
		e.Origin = origin
		e.ReceivedAt = receivedAt
		if e.HookTS == 0 {
			e.HookTS, e.TimestampSource = receivedAt, "server"
		}
		e.Finalize(env.Payload)
		if err := e.Validate(); err != nil {
			r := rej(providerID, ReasonInvalidEvent, err.Error())
			r.ProviderEvent = e.ProviderEvent
			return nil, r
		}
	}
	return events, nil
}

var errPanic = errors.New("el adaptador falló")

// safeNormalize isolates adapter failures: a panic becomes a reject for that envelope only.
func safeNormalize(ad core.Adapter, p map[string]any, env core.Envelope) (ev []core.Event, err error) {
	defer func() {
		if r := recover(); r != nil {
			ev, err = nil, fmt.Errorf("%w: %v", errPanic, r)
		}
	}()
	return ad.Normalize(p, env)
}

func safeShape(ad core.Adapter, p map[string]any) (s core.Shape, why string) {
	defer func() {
		if r := recover(); r != nil {
			s, why = core.ShapeMismatch, "verificación de forma falló"
		}
	}()
	return ad.CheckShape(p)
}

// lookalike names other adapters whose shape positively matches (diagnostic only; never used to
// re-attribute the event).
func lookalike(reg Registry, self core.Adapter, p map[string]any) string {
	for _, a := range reg.All() {
		if a.Info().ID == self.Info().ID {
			continue
		}
		if s, _ := safeShape(a, p); s == core.ShapeMatch {
			return " (parece " + a.Info().Name + ")"
		}
	}
	return ""
}
