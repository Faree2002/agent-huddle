// Package claudecode is the Claude Code adapter: it turns Claude Code hook payloads into canonical
// Agent Huddle events. Verified against Claude Code 2.1.325 with real sessions and the official
// hooks reference (https://code.claude.com/docs/en/hooks).
package claudecode

import (
	"encoding/json"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

// ID is the provider id. It equals core.LegacyProvider: databases and hook installs created before
// the multi-provider architecture belong to this adapter.
const ID = core.LegacyProvider

// Adapter implements core.Adapter for Claude Code.
type Adapter struct{}

// New returns the adapter.
func New() *Adapter { return &Adapter{} }

func (Adapter) Info() core.ProviderInfo {
	return core.ProviderInfo{
		ID: ID, Name: "Claude Code", Short: "CC", Color: "#d97757", Status: "stable",
		TestedVersions: []string{"2.1.325"},
		Docs:           "https://code.claude.com/docs/en/hooks",
		ReportsWaiting: true,
	}
}

// Delivery: Claude Code supports `async: true` command hooks, so a POST never delays the agent.
func (Adapter) Delivery() core.Delivery { return core.DeliveryPost }

const (
	src         = "Claude Code 2.1.325 (sesiones reales) + docs oficiales de hooks"
	controlNote = "Deshabilitado hasta su auditoría de seguridad (etapa de coordinación)"
)

func (Adapter) Capabilities() core.CapabilitySet {
	ok := core.Capability{State: core.CapAvailable, Source: src}
	return core.CapabilitySet{
		core.CapObserveSessions:     ok,
		core.CapObserveTurns:        ok,
		core.CapObserveTools:        ok,
		core.CapObserveToolFailures: ok,
		core.CapObserveErrors:       ok,
		core.CapObservePermissions:  ok,
		core.CapObserveQuestions:    ok,
		core.CapObserveSubagents:    ok,
		core.CapObserveAgentParent: {State: core.CapPartial, Source: src,
			Note: "Claude no envía el padre: se infiere al iniciar el subagente y se confirma con la respuesta de la herramienta Agent"},
		core.CapObserveMessages: {State: core.CapPartial, Source: src,
			Note: "Solo se ve el envío (herramienta SendMessage), no la recepción"},
		core.CapObserveTasks:    ok,
		core.CapObserveLiveness: ok,
		core.CapObserveTimestamps: {State: core.CapPartial, Source: src,
			Note: "Claude no envía la hora del evento: se usa la hora de inicio del hook"},
		core.CapControlApprove:   {State: core.CapUnavailable, Note: controlNote},
		core.CapControlDeny:      {State: core.CapUnavailable, Note: controlNote},
		core.CapControlPause:     {State: core.CapUnavailable, Note: controlNote},
		core.CapControlInterrupt: {State: core.CapUnavailable, Note: controlNote},
		core.CapControlMessage:   {State: core.CapUnavailable, Note: controlNote},
	}
}

// ---- hook side ----

const (
	maxInputString  = 4000
	maxMessageChars = 2000
	maxSlimBytes    = 256 << 10
)

// responseKeys are the only tool_response fields Huddle uses (subagent linking, async status).
var responseKeys = map[string]bool{"agentId": true, "status": true, "isAsync": true, "interrupted": true}

// Slim drops file contents and tool outputs, trims and redacts. Runs in the hook process.
func (Adapter) Slim(raw []byte) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		// Not JSON: forward a marker so the server can count it, never the raw bytes.
		return json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
	}
	if tr, ok := m["tool_response"]; ok {
		m["tool_response"] = sanitize.AllowlistScalars(tr, responseKeys)
	}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		sanitize.DropContent(ti, 0)
		sanitize.CutStrings(ti, maxInputString, 0)
	}
	if s, ok := m["prompt"].(string); ok {
		m["prompt"] = request(s)
	}
	for _, k := range []string{"last_assistant_message", "prompt", "message", "error", "error_details", "reason", "title"} {
		if s, ok := m[k].(string); ok {
			m[k] = sanitize.Clean(s, maxMessageChars)
		}
	}
	b, err := json.Marshal(m)
	if err != nil || len(b) > maxSlimBytes {
		return json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
	}
	return b, nil
}

// ---- server side ----

// CheckShape looks for fields Claude Code never sends but other providers do.
//
//   - turn_id: OpenAI Codex sends it on tool, prompt, stop, permission, subagent and compact
//     events (codex-rs/hooks/schema). Codex can import Claude hook configs.
//   - timestamp: Gemini CLI and GitHub Copilot CLI send it on every event; Claude does not.
//   - camelCase ids (sessionId, hookEventName, toolName): Copilot CLI's native format. Copilot
//     CLI also reads a repository's .claude/settings.json hooks.
//
// Strong signals reject the payload outright. "timestamp" is a weak signal: if Claude Code ever
// adds it, events that also carry Claude-only fields keep being accepted (a future format change
// must not silently drop all Claude events).
func (Adapter) CheckShape(p map[string]any) (core.Shape, string) {
	for _, k := range []string{"turn_id", "sessionId", "hookEventName", "toolName", "toolArgs"} {
		if _, ok := p[k]; ok {
			return core.ShapeMismatch, "campo " + k + " no pertenece a Claude Code"
		}
	}
	claudeOnly := false
	for _, k := range []string{"prompt_id", "effort", "scratchpad_dir"} {
		if _, ok := p[k]; ok {
			claudeOnly = true
		}
	}
	if _, ok := p["timestamp"]; ok && !claudeOnly {
		return core.ShapeMismatch, "campo timestamp sin campos propios de Claude Code"
	}
	if claudeOnly {
		return core.ShapeMatch, ""
	}
	return core.ShapeNeutral, ""
}

var eventTypes = map[string]core.EventType{
	"SessionStart":       core.SessionStarted,
	"SessionEnd":         core.SessionEnded,
	"UserPromptSubmit":   core.TurnStarted,
	"Stop":               core.TurnCompleted,
	"StopFailure":        core.TurnFailed,
	"PreToolUse":         core.ToolStarted,
	"PostToolUse":        core.ToolCompleted,
	"PostToolUseFailure": core.ToolFailed,
	"PermissionRequest":  core.PermissionRequest,
	"PermissionDenied":   core.PermissionDenied,
	"SubagentStart":      core.AgentStarted,
	"SubagentStop":       core.AgentStopped,
	"TeammateIdle":       core.AgentIdle,
	"TaskCreated":        core.TaskCreated,
	"TaskCompleted":      core.TaskCompleted,
	"PreCompact":         core.ContextCompacting,
	"PostCompact":        core.ContextCompacted,
	"Notification":       core.Notification,
	"CwdChanged":         core.WorkspaceChanged,
}

// ToolCategory maps Claude Code tool names to canonical categories.
func ToolCategory(name string) core.ToolCategory {
	switch name {
	case "":
		return ""
	case "Bash", "PowerShell":
		return core.ToolShell
	case "Read":
		return core.ToolFileRead
	case "Write":
		return core.ToolFileWrite
	case "Edit", "MultiEdit", "NotebookEdit":
		return core.ToolFileEdit
	case "Glob", "Grep":
		return core.ToolSearch
	case "WebFetch", "WebSearch":
		return core.ToolWeb
	case "Agent", "Task":
		return core.ToolAgentSpawn
	case "AskUserQuestion":
		return core.ToolUserQuestion
	case "SendMessage":
		return core.ToolAgentMessage
	case "TaskCreate", "TaskUpdate", "TaskGet", "TaskList":
		return core.ToolTask
	}
	if strings.HasPrefix(name, "mcp__") {
		return core.ToolMCP
	}
	return core.ToolOther
}

// Normalize converts one Claude Code payload into one canonical event.
func (Adapter) Normalize(m map[string]any, env core.Envelope) ([]core.Event, error) {
	sid := sanitize.Str(m, "session_id")
	if sid == "" {
		return nil, core.ErrNoSession
	}
	name := sanitize.Str(m, "hook_event_name")
	if name == "" {
		name = "Unknown"
	}
	typ, known := eventTypes[name]
	if !known {
		typ = core.Unknown
	}
	tool := sanitize.Str(m, "tool_name")
	e := core.Event{
		Provider:          ID,
		ProviderEvent:     name,
		ProviderSessionID: sid,
		AgentID:           sanitize.Str(m, "agent_id"),
		AgentType:         sanitize.Str(m, "agent_type"),
		Type:              typ,
		TypeExact:         known,
		ToolName:          tool,
		ToolCategory:      ToolCategory(tool),
		ToolUseID:         sanitize.Str(m, "tool_use_id"),
		PromptID:          sanitize.Str(m, "prompt_id"),
		Cwd:               sanitize.Str(m, "cwd"),
		TranscriptPath:    sanitize.Str(m, "transcript_path"),
		PermissionMode:    sanitize.Str(m, "permission_mode"),
		HookTS:            env.HookTS,
		TimestampSource:   "hook",
		PPID:              env.PPID,
	}
	if e.AgentID == "" {
		e.AgentID = core.MainAgent
	}
	e.Detail = detail(name, tool, m)
	switch typ {
	case core.ToolFailed, core.TurnFailed:
		e.Status = core.StatusError
		if b, _ := m["is_interrupt"].(bool); b {
			e.Status = core.StatusCancelled
		}
	case core.PermissionRequest:
		e.Status = core.StatusPending
	case core.Notification:
		// Sent only when the prompt has gone about six seconds without an answer.
		e.StillWaiting = sanitize.Str(m, "notification_type") == "permission_prompt"
	}
	// The Agent tool's response names the subagent it started: a confirmed relationship.
	if typ == core.ToolCompleted && e.ToolCategory == core.ToolAgentSpawn {
		if tr, ok := m["tool_response"].(map[string]any); ok {
			e.SpawnedAgentID = sanitize.Str(tr, "agentId")
		}
	}
	return []core.Event{e}, nil
}

// HookEvents are the Claude Code events Agent Huddle registers (all async, observation only).
var HookEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit",
	"PreToolUse", "PostToolUse", "PostToolUseFailure",
	"PermissionRequest", "PermissionDenied", "Notification",
	"SubagentStart", "SubagentStop", "Stop", "StopFailure",
	"TeammateIdle", "TaskCreated", "TaskCompleted",
	"PreCompact", "PostCompact", "CwdChanged",
}

// EventTypes returns a copy of the Claude Code → canonical event mapping.
func EventTypes() map[string]core.EventType {
	out := make(map[string]core.EventType, len(eventTypes))
	for k, v := range eventTypes {
		out[k] = v
	}
	return out
}
