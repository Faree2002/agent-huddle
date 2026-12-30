// Package core defines Agent Huddle's provider-independent model: canonical events, provenance,
// capabilities and the adapter contract. It must never import a provider package.
package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// SchemaVersion is the version of the canonical event model stored by this build.
//
//	1 = pre-multi-provider events (Claude Code only, no provider/type columns)
//	2 = canonical events with provider, event_type and provenance
const SchemaVersion = 2

// MainAgent is the agent id used for a session's main conversation, for every provider.
const MainAgent = "main"

// Origin of an event.
const (
	OriginLive      = "live"      // received while it happened
	OriginDeferred  = "deferred"  // captured live by the hook, delivered later from the spool
	OriginRecovered = "recovered" // reconstructed from transcripts (future)
)

// EventType is a canonical, provider-independent event type.
type EventType string

const (
	SessionStarted    EventType = "session.started"
	SessionEnded      EventType = "session.ended"
	TurnStarted       EventType = "turn.started"
	TurnCompleted     EventType = "turn.completed"
	TurnFailed        EventType = "turn.failed"
	TurnInterrupted   EventType = "turn.interrupted"
	ToolStarted       EventType = "tool.started"
	ToolCompleted     EventType = "tool.completed"
	ToolFailed        EventType = "tool.failed"
	PermissionRequest EventType = "permission.requested"
	PermissionDenied  EventType = "permission.denied"
	AgentStarted      EventType = "agent.started"
	AgentStopped      EventType = "agent.stopped"
	AgentIdle         EventType = "agent.idle"
	TaskCreated       EventType = "task.created"
	TaskCompleted     EventType = "task.completed"
	ContextCompacting EventType = "context.compacting"
	ContextCompacted  EventType = "context.compacted"
	Notification      EventType = "notification"
	WorkspaceChanged  EventType = "workspace.changed"
	Unknown           EventType = "unknown"
)

var knownTypes = map[EventType]bool{
	SessionStarted: true, SessionEnded: true, TurnStarted: true, TurnCompleted: true, TurnFailed: true,
	TurnInterrupted: true, ToolStarted: true, ToolCompleted: true, ToolFailed: true, PermissionRequest: true,
	PermissionDenied: true, AgentStarted: true, AgentStopped: true, AgentIdle: true, TaskCreated: true,
	TaskCompleted: true, ContextCompacting: true, ContextCompacted: true, Notification: true,
	WorkspaceChanged: true, Unknown: true,
}

// Known reports whether t is a canonical type of this schema version.
func (t EventType) Known() bool { return knownTypes[t] }

// ToolCategory groups provider-specific tool names.
type ToolCategory string

const (
	ToolShell        ToolCategory = "shell"
	ToolFileRead     ToolCategory = "file.read"
	ToolFileWrite    ToolCategory = "file.write"
	ToolFileEdit     ToolCategory = "file.edit"
	ToolSearch       ToolCategory = "search"
	ToolWeb          ToolCategory = "web"
	ToolAgentSpawn   ToolCategory = "agent.spawn"
	ToolAgentMessage ToolCategory = "agent.message"
	ToolUserQuestion ToolCategory = "user.question"
	ToolTask         ToolCategory = "task"
	ToolMCP          ToolCategory = "mcp"
	ToolOther        ToolCategory = "other"
)

// Provenance says where a piece of information comes from. The UI never shows an inferred
// value as if it were confirmed.
type Provenance string

const (
	// ProvConfirmed: verified by correlating two facts the provider reported
	// (e.g. Claude's Agent tool response names the subagent it started).
	ProvConfirmed Provenance = "confirmed"
	// ProvReported: the provider sent the value explicitly (e.g. Copilot's parentAgentId).
	ProvReported Provenance = "reported"
	// ProvInferred: Huddle derived it with a heuristic. Always displayed as such.
	ProvInferred Provenance = "inferred"
)

// Identity says how sure Huddle is about which provider produced an event.
type Identity string

const (
	IdentityVerified Identity = "verified" // declared by the hook AND the payload shape matches
	IdentityDeclared Identity = "declared" // declared by the hook; the shape neither confirms nor contradicts
	IdentityLegacy   Identity = "legacy"   // v1 envelope (no provider): attributed to the legacy provider after a shape check
)

// Event is the canonical, normalized event. Everything outside Detail has a fixed meaning for
// every provider; Detail holds normalized, already trimmed and redacted metadata.
type Event struct {
	SchemaVersion     int       `json:"schema_version"`
	EventID           string    `json:"event_id"`
	ContentHash       string    `json:"-"`
	Provider          string    `json:"provider"`
	ProviderEvent     string    `json:"provider_event"` // original event name (provenance of the type)
	Identity          Identity  `json:"identity"`
	SessionID         string    `json:"session_id"` // internal key: see SessionKey
	ProviderSessionID string    `json:"provider_session_id"`
	AgentID           string    `json:"agent_id"`
	AgentType         string    `json:"agent_type,omitempty"`
	Type              EventType `json:"event_type"`
	TypeExact         bool      `json:"type_exact"` // false when the mapping is partial (documented per adapter)
	Status            string    `json:"status"`

	ToolName     string       `json:"tool_name,omitempty"` // original tool name
	ToolCategory ToolCategory `json:"tool_category,omitempty"`
	ToolUseID    string       `json:"tool_use_id,omitempty"`
	PromptID     string       `json:"prompt_id,omitempty"`

	// Relationships, each with its provenance.
	ParentAgentID    string     `json:"parent_agent_id,omitempty"`
	ParentProvenance Provenance `json:"parent_provenance,omitempty"`
	SpawnedAgentID   string     `json:"spawned_agent_id,omitempty"` // child named in a tool response (confirmed)

	// SessionFromProcess marks a subagent whose provider reports it as a session of its own, without
	// naming the real one: the store looks for the session that runs in the same process (PPID).
	SessionFromProcess bool `json:"-"`

	// StillWaiting: the provider reports that a permission was not answered after a while.
	StillWaiting bool `json:"-"`

	Cwd            string `json:"cwd,omitempty"`
	TranscriptPath string `json:"transcript_path,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`

	HookTS          int64  `json:"hook_ts"`          // unix ns: when it happened (best known)
	TimestampSource string `json:"timestamp_source"` // "provider" | "hook" | "server"
	ReceivedAt      int64  `json:"received_at"`
	PPID            int    `json:"ppid,omitempty"`
	Origin          string `json:"origin"`

	Detail map[string]any `json:"detail,omitempty"`
}

// Status values.
const (
	StatusOK        = "ok"
	StatusError     = "error"
	StatusCancelled = "cancelled"
	StatusPending   = "pending"
	StatusUnknown   = "unknown"
)

// LegacyProvider is the provider of v1 envelopes and of rows created before schema v2.
const LegacyProvider = "claude-code"

// SessionKey is the internal session key. The legacy provider keeps the raw id so databases
// created before schema v2 stay valid; every other provider is namespaced ("codex:<id>"), so ids
// from different tools can never collide.
func SessionKey(provider, providerSessionID string) string {
	if provider == LegacyProvider {
		return providerSessionID
	}
	return provider + ":" + providerSessionID
}

// Limits applied to every event regardless of provider.
const (
	MaxIDLen       = 256
	MaxNameLen     = 128
	MaxDetailBytes = 64 << 10
	MaxDetailKeys  = 64
)

// ErrNoSession is returned by adapters when a payload has no session identifier.
var ErrNoSession = errors.New("payload sin identificador de sesión")

// Validate checks an event produced by an adapter before it reaches the state machine. It is the
// core's defence against a buggy adapter: nothing invalid is stored.
func (e *Event) Validate() error {
	switch {
	case e.Provider == "" || len(e.Provider) > MaxNameLen:
		return errors.New("provider inválido")
	case e.ProviderSessionID == "" || len(e.ProviderSessionID) > MaxIDLen:
		return errors.New("provider_session_id inválido")
	case e.AgentID == "" || len(e.AgentID) > MaxIDLen:
		return errors.New("agent_id inválido")
	case !e.Type.Known():
		return fmt.Errorf("event_type desconocido %q", e.Type)
	case e.ProviderEvent == "" || len(e.ProviderEvent) > MaxNameLen:
		return errors.New("provider_event inválido")
	case len(e.ToolName) > MaxNameLen || len(e.AgentType) > MaxNameLen:
		return errors.New("nombre demasiado largo")
	case len(e.ToolUseID) > MaxIDLen || len(e.PromptID) > MaxIDLen || len(e.ParentAgentID) > MaxIDLen || len(e.SpawnedAgentID) > MaxIDLen:
		return errors.New("identificador demasiado largo")
	case e.HookTS <= 0:
		return errors.New("timestamp inválido")
	}
	switch e.ParentProvenance {
	case "", ProvConfirmed, ProvReported, ProvInferred:
	default:
		return fmt.Errorf("parent_provenance inválida %q", e.ParentProvenance)
	}
	if e.ParentAgentID != "" && e.ParentProvenance == "" {
		return errors.New("parent_agent_id sin procedencia")
	}
	switch e.Identity {
	case IdentityVerified, IdentityDeclared, IdentityLegacy:
	default:
		return fmt.Errorf("identity inválida %q", e.Identity)
	}
	if len(e.Detail) > MaxDetailKeys {
		return errors.New("detail con demasiadas claves")
	}
	if b, err := json.Marshal(e.Detail); err != nil || len(b) > MaxDetailBytes {
		return errors.New("detail inválido o demasiado grande")
	}
	return nil
}

// Finalize fills the fields every event gets from the core: schema version, internal session
// key and identifiers. Adapters must not set them.
func (e *Event) Finalize(slimPayload []byte) {
	e.SchemaVersion = SchemaVersion
	e.SessionID = SessionKey(e.Provider, e.ProviderSessionID)
	if e.Status == "" {
		e.Status = StatusOK
	}
	if e.TimestampSource == "" {
		e.TimestampSource = "hook"
	}
	ph := sha256.Sum256(slimPayload)
	// ContentHash identifies "the same occurrence" regardless of which hook process reported it
	// (a hook registered twice fires twice with identical input).
	ch := sha256.Sum256([]byte(strings.Join([]string{e.Provider, e.ProviderSessionID, e.AgentID,
		e.ProviderEvent, string(e.Type), e.ToolUseID, hex.EncodeToString(ph[:])}, "\x1f")))
	e.ContentHash = hex.EncodeToString(ch[:16])
	id := sha256.Sum256([]byte(fmt.Sprintf("%s\x1f%d", e.ContentHash, e.HookTS)))
	e.EventID = "ev_" + hex.EncodeToString(id[:12])
}
