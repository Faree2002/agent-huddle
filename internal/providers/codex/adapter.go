// Package codex is the OpenAI Codex adapter: it turns Codex hook payloads into canonical Agent
// Huddle events. Verified against codex-cli 0.154.0 with captured hook payloads and the hook
// schemas of that release (openai/codex, codex-rs/hooks/schema/generated).
package codex

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

// ID is the provider id.
const ID = "codex"

// Adapter implements core.Adapter for Codex.
type Adapter struct{}

// New returns the adapter.
func New() *Adapter { return &Adapter{} }

func (Adapter) Info() core.ProviderInfo {
	return core.ProviderInfo{
		ID: ID, Name: "Codex", Short: "CX", Color: "#10a37f", Status: "experimental",
		TestedVersions: []string{"0.154.0"},
		Docs:           "https://developers.openai.com/codex/hooks",
	}
}

// Delivery: Codex runs `async: true` hooks in the background, so a POST never delays the agent.
// SessionEnd is always synchronous in Codex: its hook carries --spool-first (see package install).
func (Adapter) Delivery() core.Delivery { return core.DeliveryPost }

// AgentProcess is the name of the process that owns a session. Codex runs hooks through the
// user's shell, so the hook's parent is a short-lived shell and never Codex itself.
func (Adapter) AgentProcess() string { return "codex" }

const (
	src         = "Codex 0.154.0 (hooks capturados) + esquemas oficiales de hooks"
	controlNote = "Deshabilitado hasta su auditoría de seguridad (etapa de coordinación)"
)

func (Adapter) Capabilities() core.CapabilitySet {
	ok := core.Capability{State: core.CapAvailable, Source: src}
	partial := func(note string) core.Capability {
		return core.Capability{State: core.CapPartial, Source: src, Note: note}
	}
	off := core.Capability{State: core.CapUnavailable, Note: controlNote}
	return core.CapabilitySet{
		core.CapObserveSessions: ok,
		core.CapObserveTurns:    ok,
		core.CapObserveTools:    partial("Codex no informa las herramientas que corren en sus servidores, como la búsqueda web"),
		core.CapObserveToolFailures: {State: core.CapUnavailable, Source: src,
			Note: "Codex no informa si un comando falló: Huddle muestra que terminó, no que salió bien"},
		core.CapObserveErrors: {State: core.CapUnavailable, Source: src,
			Note: "Codex no avisa por hooks cuando falla la conexión con el modelo"},
		core.CapObservePermissions: partial("Codex avisa cuando pide permiso, pero no cuando se lo rechazan: el pedido se cierra con el evento siguiente"),
		core.CapObserveQuestions:   partial("Se ve la pregunta si Codex la hace con su herramienta request_user_input"),
		core.CapObserveSubagents:   ok,
		core.CapObserveAgentParent: partial("Se infiere al iniciar el subagente y se confirma con la respuesta de spawn_agent"),
		core.CapObserveMessages:    partial("Solo se ve el envío (herramienta send_input), no la recepción"),
		core.CapObserveTasks: {State: core.CapUnavailable, Source: src,
			Note: "Codex no tiene hooks de tareas"},
		core.CapObserveLiveness:   ok,
		core.CapObserveTimestamps: partial("Codex no envía la hora del evento: se usa la hora de inicio del hook"),
		core.CapControlApprove:    off,
		core.CapControlDeny:       off,
		core.CapControlPause:      off,
		core.CapControlInterrupt:  off,
		core.CapControlMessage:    off,
	}
}

// ---- hook side ----

const (
	maxCommand      = 1000
	maxMessageChars = 2000
	maxPatchFiles   = 20
	maxSlimBytes    = 256 << 10
	patchMarker     = "*** Begin Patch"
)

// topKeys are the only payload fields kept, besides tool_input and tool_response, which are
// rebuilt. A field added by a future Codex is dropped until this adapter knows what it holds.
var topKeys = []string{
	"session_id", "turn_id", "agent_id", "agent_type", "cwd", "transcript_path", "agent_transcript_path",
	"hook_event_name", "model", "permission_mode", "source", "reason", "trigger", "tool_name", "tool_use_id",
	"stop_hook_active",
}

// Slim drops file contents and tool outputs, trims and redacts. Runs in the hook process.
func (Adapter) Slim(raw []byte) ([]byte, error) {
	invalid := func() ([]byte, error) {
		return json.Marshal(map[string]any{"hook_event_name": "_invalid", "size": len(raw)})
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return invalid()
	}
	out := map[string]any{}
	for _, k := range append(append([]string{}, topKeys...), foreignKeys...) {
		switch v := m[k].(type) {
		case string:
			out[k] = sanitize.Trunc(v, 1000)
		case bool, float64:
			out[k] = v
		}
	}
	for _, k := range []string{"prompt", "last_assistant_message"} {
		if s, ok := m[k].(string); ok {
			out[k] = sanitize.Clean(s, maxMessageChars)
		}
	}
	tool := sanitize.Str(m, "tool_name")
	if ti, ok := m["tool_input"].(map[string]any); ok {
		out["tool_input"] = slimInput(tool, ti)
	}
	if tr, ok := m["tool_response"]; ok {
		out["tool_response"] = slimResponse(tool, tr)
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > maxSlimBytes {
		return invalid()
	}
	return b, nil
}

// slimInput keeps the metadata Huddle shows for each known tool. For any other tool (MCP servers
// included) only the names of the arguments survive, never their values.
func slimInput(tool string, ti map[string]any) map[string]any {
	d := map[string]any{}
	put := func(k, v string, n int) {
		if v != "" {
			d[k] = sanitize.Clean(v, n)
		}
	}
	switch baseTool(tool) {
	case "Bash":
		cmd := sanitize.Str(ti, "command")
		// A patch can also travel inside a shell command; its body is file content.
		if i := strings.Index(cmd, patchMarker); i >= 0 {
			putPatch(d, cmd[i:])
			if cmd = strings.TrimSpace(cmd[:i]); cmd != "" {
				cmd += " …"
			}
		}
		put("command", cmd, maxCommand)
		put("description", sanitize.Str(ti, "description"), 300)
	case "apply_patch":
		putPatch(d, sanitize.Str(ti, "command"))
	case "spawn_agent":
		put("description", sanitize.Str(ti, "message"), 300)
		put("subagent_type", sanitize.Str(ti, "agent_type"), 100)
	case "send_input":
		put("to", sanitize.FirstNonEmpty(sanitize.Str(ti, "target"), sanitize.Str(ti, "id")), 100)
		put("message", sanitize.Str(ti, "message"), 300)
	case "view_image":
		put("file_path", sanitize.Str(ti, "path"), 500)
	case "request_user_input":
		if qs := slimQuestions(ti["questions"]); len(qs) > 0 {
			d["questions"] = qs
		}
	default:
		keys := make([]string, 0, len(ti))
		for k := range ti {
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
	return d
}

// putPatch records which files a patch touches. The rest of the patch is file content.
func putPatch(d map[string]any, patch string) {
	var files []string
	total := 0
	for len(patch) > 0 {
		line, rest, _ := strings.Cut(patch, "\n")
		patch = rest
		if !strings.HasPrefix(line, "*** ") {
			continue
		}
		for _, p := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: "} {
			if f, ok := strings.CutPrefix(line, p); ok {
				if total++; len(files) < maxPatchFiles {
					files = append(files, sanitize.Clean(strings.TrimSpace(f), 500))
				}
			}
		}
	}
	if total > 0 {
		d["file_path"] = files[0]
		d["files"] = files
		d["file_count"] = total
	}
}

func slimQuestions(v any) []map[string]any {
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
			if om, ok := o.(map[string]any); ok && len(opts) < 10 {
				opts = append(opts, sanitize.Clean(sanitize.Str(om, "label"), 100))
			}
		}
		out = append(out, map[string]any{
			"question": sanitize.Clean(sanitize.Str(qm, "question"), 400),
			"header":   sanitize.Clean(sanitize.Str(qm, "header"), 40), "options": opts, "multiSelect": false,
		})
	}
	return out
}

// slimResponse drops every tool output. The one thing kept is the id of a started subagent, which
// spawn_agent returns as JSON text.
func slimResponse(tool string, v any) map[string]any {
	out := map[string]any{"_slim": true}
	if baseTool(tool) != "spawn_agent" {
		return out
	}
	m, _ := v.(map[string]any)
	if s, ok := v.(string); ok {
		_ = json.Unmarshal([]byte(s), &m)
	}
	if id := sanitize.Str(m, "agent_id"); id != "" {
		out["agent_id"] = sanitize.Trunc(id, 200)
	}
	return out
}

// ---- server side ----

// foreignKeys are fields other providers send and Codex never does. Slim keeps them so the server
// can reject a payload that a shared hook configuration mislabelled as Codex.
var foreignKeys = []string{"prompt_id", "effort", "scratchpad_dir", "timestamp", "sessionId", "hookEventName", "toolName"}

// noTurn are the Codex events whose schema has no turn_id. It is required in all the others.
var noTurn = map[string]bool{"SessionStart": true, "SessionEnd": true}

// CheckShape: turn_id is Codex's own field, required on every turn-scoped event. Without it, a
// known event other than SessionStart/SessionEnd did not come from Codex.
func (Adapter) CheckShape(p map[string]any) (core.Shape, string) {
	for _, k := range foreignKeys {
		if _, ok := p[k]; ok {
			return core.ShapeMismatch, "campo " + k + " no pertenece a Codex"
		}
	}
	if sanitize.Str(p, "turn_id") != "" {
		return core.ShapeMatch, ""
	}
	name := sanitize.Str(p, "hook_event_name")
	if _, known := eventTypes[name]; known && !noTurn[name] {
		return core.ShapeMismatch, "falta turn_id, que Codex envía siempre en " + name
	}
	return core.ShapeNeutral, ""
}

var eventTypes = map[string]core.EventType{
	"SessionStart":      core.SessionStarted,
	"SessionEnd":        core.SessionEnded,
	"UserPromptSubmit":  core.TurnStarted,
	"Stop":              core.TurnCompleted,
	"Interrupt":         core.TurnInterrupted,
	"PreToolUse":        core.ToolStarted,
	"PostToolUse":       core.ToolCompleted,
	"PermissionRequest": core.PermissionRequest,
	"SubagentStart":     core.AgentStarted,
	"SubagentStop":      core.AgentStopped,
	"PreCompact":        core.ContextCompacting,
	"PostCompact":       core.ContextCompacted,
}

// HookEvents are the Codex events Agent Huddle registers (observation only).
var HookEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest",
	"SubagentStart", "SubagentStop", "Stop", "Interrupt", "PreCompact", "PostCompact",
}

// baseTool removes the namespace Codex glues to its multi-agent tools ("multi_agent_v1wait_agent").
func baseTool(name string) string {
	if !strings.HasPrefix(name, "multi_agent") {
		return name
	}
	for _, t := range []string{"spawn_agent", "send_input", "wait_agent", "resume_agent", "close_agent"} {
		if strings.HasSuffix(name, t) {
			return t
		}
	}
	return name
}

// ToolCategory maps Codex tool names to canonical categories.
func ToolCategory(name string) core.ToolCategory {
	switch baseTool(name) {
	case "":
		return ""
	case "Bash":
		return core.ToolShell
	case "apply_patch":
		return core.ToolFileEdit
	case "view_image":
		return core.ToolFileRead
	case "spawn_agent":
		return core.ToolAgentSpawn
	case "send_input":
		return core.ToolAgentMessage
	case "request_user_input":
		return core.ToolUserQuestion
	}
	if strings.HasPrefix(name, "mcp__") {
		return core.ToolMCP
	}
	return core.ToolOther
}

// Normalize converts one Codex payload into one canonical event.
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
	tool := baseTool(sanitize.Str(m, "tool_name"))
	e := core.Event{
		Provider:          ID,
		ProviderEvent:     name,
		ProviderSessionID: sid,
		AgentID:           sanitize.FirstNonEmpty(sanitize.Str(m, "agent_id"), core.MainAgent),
		AgentType:         sanitize.Str(m, "agent_type"),
		Type:              typ,
		TypeExact:         known,
		ToolName:          tool,
		ToolCategory:      ToolCategory(tool),
		ToolUseID:         sanitize.Str(m, "tool_use_id"),
		PromptID:          sanitize.Str(m, "turn_id"),
		Cwd:               sanitize.Str(m, "cwd"),
		TranscriptPath:    sanitize.Str(m, "transcript_path"),
		PermissionMode:    sanitize.Str(m, "permission_mode"),
		HookTS:            env.HookTS,
		TimestampSource:   "hook",
		PPID:              env.PPID,
		Detail:            detail(name, m),
	}
	switch typ {
	case core.ToolCompleted:
		// Codex sends the same PostToolUse for a command that failed: the outcome is not known.
		e.Status = core.StatusUnknown
		if tr, ok := m["tool_response"].(map[string]any); ok && e.ToolCategory == core.ToolAgentSpawn {
			e.SpawnedAgentID = sanitize.Str(tr, "agent_id")
		}
	case core.TurnInterrupted:
		e.Status = core.StatusCancelled
	case core.PermissionRequest:
		e.Status = core.StatusPending
	}
	return []core.Event{e}, nil
}

func detail(event string, m map[string]any) map[string]any {
	d := map[string]any{}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		for k, v := range ti { // already rebuilt by slimInput
			d[k] = v
		}
	}
	set := func(k, v string, n int) {
		if v != "" {
			d[k] = sanitize.Clean(v, n)
		}
	}
	switch event {
	case "UserPromptSubmit":
		set("prompt", sanitize.Str(m, "prompt"), 500)
	case "Stop", "SubagentStop":
		set("last_message", sanitize.Str(m, "last_assistant_message"), 500)
		set("agent_transcript_path", sanitize.Str(m, "agent_transcript_path"), 1000)
	case "SessionStart":
		set("source", sanitize.Str(m, "source"), 40)
		set("model", sanitize.Str(m, "model"), 100)
	case "SessionEnd":
		set("reason", sanitize.Str(m, "reason"), 100)
	case "PreCompact", "PostCompact":
		set("trigger", sanitize.Str(m, "trigger"), 40)
	}
	if len(d) == 0 {
		return nil
	}
	return d
}
