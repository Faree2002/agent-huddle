package core

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
)

// EnvelopeVersion is the newest hook envelope this build understands.
//
//	1 = legacy: no provider field (installed by Agent Huddle ≤ 0.3); attributed to LegacyProvider
//	2 = carries the declared provider
//
// Envelopes newer than this are rejected (counted, never guessed): an older server must not
// misinterpret data written by a newer hook.
const EnvelopeVersion = 2

// Envelope travels from the hook process to the server (and is what the spool stores).
type Envelope struct {
	V        int             `json:"v"`
	Provider string          `json:"provider,omitempty"` // v2+
	HookTS   int64           `json:"hook_ts"`            // unix ns, taken when the hook process starts
	PPID     int             `json:"ppid"`               // parent process of the hook
	Payload  json.RawMessage `json:"payload"`            // already slimmed by the adapter
}

// Delivery says how the hook process hands an event over.
type Delivery string

const (
	// DeliveryPost: POST to the local server, spool on failure. For providers whose hooks run
	// asynchronously, so a network round-trip never delays the agent.
	DeliveryPost Delivery = "post"
	// DeliverySpoolFirst: write to the spool and exit. For providers whose hooks are synchronous:
	// no network wait inside the agent's critical path.
	DeliverySpoolFirst Delivery = "spool-first"
)

// Shape is an adapter's opinion about whether a payload was produced by its provider.
type Shape int

const (
	ShapeMatch    Shape = iota // positive evidence it is this provider
	ShapeNeutral               // nothing proves or disproves it
	ShapeMismatch              // positive evidence it is NOT this provider
)

// ProviderInfo describes an adapter for humans and for the UI.
type ProviderInfo struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Short          string   `json:"short"`  // 2–3 letter badge
	Color          string   `json:"color"`  // badge color (#rrggbb)
	Status         string   `json:"status"` // "stable" | "experimental"
	TestedVersions []string `json:"tested_versions"`
	Docs           string   `json:"docs"` // where the integration was verified
	// ReportsWaiting: the provider says when a permission is still unanswered (Event.StillWaiting).
	// Without it, an approved command that is still running looks the same as an unanswered one.
	ReportsWaiting bool `json:"-"`
}

// Adapter is the contract every provider integration implements. Adapters are compiled in and
// registered explicitly (see internal/providers). The core never type-switches on a provider.
type Adapter interface {
	Info() ProviderInfo
	Capabilities() CapabilitySet
	Delivery() Delivery

	// Slim runs inside the hook process, before anything touches disk or network. It must drop
	// file contents and tool outputs, trim and redact. It must not do I/O. On error the hook
	// stores nothing.
	Slim(raw []byte) ([]byte, error)

	// CheckShape looks for positive evidence that the payload does / does not come from this
	// provider. Used to stop shared or migrated hook configurations from mislabelling events.
	CheckShape(payload map[string]any) (Shape, string)

	// Normalize converts one slimmed payload into canonical events. It must be a pure function
	// (no I/O). It returns ErrNoSession when the payload has no session id, and never invents
	// events the provider did not report. Unknown provider events map to Unknown.
	Normalize(payload map[string]any, env Envelope) ([]Event, error)
}

// ---- capabilities ----

// CapabilityState values.
type CapabilityState string

const (
	CapAvailable      CapabilityState = "available"
	CapPartial        CapabilityState = "partial"
	CapUnavailable    CapabilityState = "unavailable"     // the provider does not offer it
	CapUnsupported    CapabilityState = "unsupported"     // offered, but incompatible with a local Huddle
	CapRequiresConfig CapabilityState = "requires_config" // the user must enable/approve something
)

// Capability keys defined by the core. Adapters cannot invent new keys.
const (
	CapObserveSessions     = "observe.sessions"
	CapObserveTurns        = "observe.turns"
	CapObserveTools        = "observe.tools"
	CapObserveToolFailures = "observe.tool_failures"
	CapObserveErrors       = "observe.errors"
	CapObservePermissions  = "observe.permissions"
	CapObserveQuestions    = "observe.questions"
	CapObserveSubagents    = "observe.subagents"
	CapObserveAgentParent  = "observe.agent_parent"
	CapObserveMessages     = "observe.messages"
	CapObserveTasks        = "observe.tasks"
	CapObserveLiveness     = "observe.liveness"
	CapObserveTimestamps   = "observe.timestamps"
	CapControlApprove      = "control.approve"
	CapControlDeny         = "control.deny"
	CapControlPause        = "control.pause"
	CapControlInterrupt    = "control.interrupt"
	CapControlMessage      = "control.message"
)

// AllCapabilityKeys in display order.
var AllCapabilityKeys = []string{
	CapObserveSessions, CapObserveTurns, CapObserveTools, CapObserveToolFailures, CapObserveErrors,
	CapObservePermissions, CapObserveQuestions, CapObserveSubagents, CapObserveAgentParent,
	CapObserveMessages, CapObserveTasks, CapObserveLiveness, CapObserveTimestamps,
	CapControlApprove, CapControlDeny, CapControlPause, CapControlInterrupt, CapControlMessage,
}

// Capability is one declared capability.
type Capability struct {
	State  CapabilityState `json:"state"`
	Note   string          `json:"note,omitempty"`   // required unless available: what is missing and why
	Source string          `json:"source,omitempty"` // where it was verified (URL, commit, or "real session")
}

// CapabilitySet maps capability keys to their declaration.
type CapabilitySet map[string]Capability

// ControlEnabled is false in this build: no control capability can be active until it has its
// own security audit, even when the provider supports it.
const ControlEnabled = false

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// ValidateAdapter checks an adapter's declaration. The registry refuses invalid adapters at
// startup, so a mistake in a new adapter is caught by tests, not by users.
func ValidateAdapter(a Adapter) error {
	info := a.Info()
	if !idPattern.MatchString(info.ID) {
		return fmt.Errorf("id de proveedor inválido %q", info.ID)
	}
	if info.Name == "" || info.Short == "" {
		return fmt.Errorf("%s: falta nombre o insignia", info.ID)
	}
	switch a.Delivery() {
	case DeliveryPost, DeliverySpoolFirst:
	default:
		return fmt.Errorf("%s: modo de entrega inválido", info.ID)
	}
	caps := a.Capabilities()
	known := map[string]bool{}
	for _, k := range AllCapabilityKeys {
		known[k] = true
	}
	var keys []string
	for k := range caps {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := caps[k]
		if !known[k] {
			return fmt.Errorf("%s: capacidad desconocida %q", info.ID, k)
		}
		switch c.State {
		case CapAvailable, CapPartial, CapUnavailable, CapUnsupported, CapRequiresConfig:
		default:
			return fmt.Errorf("%s: estado inválido en %s", info.ID, k)
		}
		if c.State != CapAvailable && c.Note == "" {
			return fmt.Errorf("%s: %s no está disponible y no explica por qué", info.ID, k)
		}
		if len(k) > 8 && k[:8] == "control." && (c.State == CapAvailable || c.State == CapPartial) && !ControlEnabled {
			return fmt.Errorf("%s: %s no puede estar habilitada sin auditoría de seguridad", info.ID, k)
		}
	}
	for _, k := range AllCapabilityKeys {
		if _, ok := caps[k]; !ok {
			return fmt.Errorf("%s: falta declarar %s", info.ID, k)
		}
	}
	return nil
}
