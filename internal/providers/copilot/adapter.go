// Package copilot is the GitHub Copilot CLI adapter. Verified against copilot 1.0.69 with captured
// hook payloads (interactive and not) and GitHub's hook reference.
package copilot

import (
	"regexp"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers/slim"
	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

// ID is the provider id.
const ID = "copilot-cli"

// Adapter implements core.Adapter for GitHub Copilot CLI.
type Adapter struct{}

// New returns the adapter.
func New() *Adapter { return &Adapter{} }

func (Adapter) Info() core.ProviderInfo {
	return core.ProviderInfo{
		ID: ID, Name: "GitHub Copilot CLI", Short: "GH", Color: "#8957e5", Status: "experimental",
		TestedVersions: []string{"1.0.69"}, Docs: "https://docs.github.com/en/copilot/reference/hooks-reference",
	}
}

// Delivery: Copilot waits for its hooks, so they only write a local file.
func (Adapter) Delivery() core.Delivery { return core.DeliverySpoolFirst }

// AgentProcess: the hook's parent is the shell that keeps a failure from blocking Copilot's tools.
func (Adapter) AgentProcess() string { return "copilot" }

const src = "Copilot CLI 1.0.69 (hooks capturados) + referencia de hooks de GitHub"

func (Adapter) Capabilities() core.CapabilitySet {
	ok := core.Capability{State: core.CapAvailable, Source: src}
	partial := func(note string) core.Capability {
		return core.Capability{State: core.CapPartial, Source: src, Note: note}
	}
	no := func(note string) core.Capability {
		return core.Capability{State: core.CapUnavailable, Source: src, Note: note}
	}
	off := core.Capability{State: core.CapUnavailable, Note: "Deshabilitado hasta su auditoría de seguridad (etapa de coordinación)"}
	return core.CapabilitySet{
		core.CapObserveSessions:     ok,
		core.CapObserveTurns:        partial("Copilot no avisa si lo cortás con Esc: la sesión figura trabajando hasta el próximo pedido"),
		core.CapObserveTools:        ok,
		core.CapObserveToolFailures: ok,
		core.CapObserveErrors:       partial("Copilot avisa cada reintento, pero no cuándo se rinde"),
		core.CapObservePermissions:  partial("Copilot avisa cuando pide permiso, pero no cuando se lo rechazan: el pedido se cierra con el evento siguiente"),
		core.CapObserveQuestions:    partial("Se ve la pregunta si Copilot la hace con su herramienta ask_user"),
		core.CapObserveSubagents:    partial("Copilot informa a cada subagente como otra sesión: Huddle lo une a la sesión que corre en el mismo proceso"),
		core.CapObserveAgentParent:  partial("Copilot no dice quién lanzó al subagente: se infiere que fue el agente principal"),
		core.CapObserveMessages:     no("Copilot no tiene hooks de mensajes entre agentes"),
		core.CapObserveTasks:        no("Copilot no tiene hooks de tareas"),
		core.CapObserveLiveness:     ok,
		core.CapObserveTimestamps:   ok,
		core.CapControlApprove:      off,
		core.CapControlDeny:         off,
		core.CapControlPause:        off,
		core.CapControlInterrupt:    off,
		core.CapControlMessage:      off,
	}
}

var topKeys = []string{"session_id", "sessionId", "cwd", "transcript_path", "hook_event_name", "timestamp", "source",
	"reason", "stop_reason", "trigger", "tool_name", "notification_type", "error_context", "recoverable"}

// foreignKeys are never sent by Copilot in the format Huddle registers.
var foreignKeys = []string{"turn_id", "prompt_id", "effort", "scratchpad_dir", "tool_use_id", "hookEventName", "toolName"}

// shellFailed matches the line Copilot adds after the output of a command that failed.
var shellFailed = regexp.MustCompile(`<shellId: \S+ completed with exit code (-?[1-9]\d*)>\s*$`)

// rateLimited recognises a usage or request limit in the text of a model error.
var rateLimited = regexp.MustCompile(`(?i)\b429\b|rate.?limit|quota|too many requests`)

// Slim drops file contents and tool outputs, trims and redacts. Runs in the hook process.
func (Adapter) Slim(raw []byte) ([]byte, error) {
	m := slim.Object(raw)
	if m == nil {
		return slim.Invalid(raw)
	}
	out := map[string]any{}
	slim.Scalars(out, m, topKeys...)
	slim.Scalars(out, m, foreignKeys...)
	slim.Put(out, "prompt", sanitize.Str(m, "prompt"), 2000)
	tool := sanitize.Str(m, "tool_name")
	if ti, ok := m["tool_input"].(map[string]any); ok {
		out["tool_input"] = slimInput(tool, ti)
	}
	switch e := m["error"].(type) {
	case string:
		// The error of an MCP or unknown tool may repeat its arguments or its answer.
		switch ToolCategory(tool) {
		case core.ToolShell, core.ToolFileEdit, core.ToolFileRead:
			out["error"] = sanitize.Clean(e, 300)
		default:
			out["error"] = "error"
		}
	case map[string]any:
		// The text comes from the model's server and may name the account: only its kind is kept.
		out["error"] = "api_error"
		if rateLimited.MatchString(sanitize.Str(e, "message")) {
			out["error"] = "rate_limit"
		}
	}
	if msg := sanitize.Str(m, "message"); sanitize.Str(m, "notification_type") == "permission_prompt" {
		// Only what the tool acts on. Path requests of a tool come without its name.
		for _, p := range []string{"Run command: ", "Edit file: ", "Read file: ", "Fetch URL: ", "Path permission needed: "} {
			if t, ok := strings.CutPrefix(msg, p); ok {
				slim.Put(out, "target", t, 1000)
			}
		}
		if t, ok := strings.CutPrefix(msg, "Use MCP tool: "); ok {
			slim.Put(out, "asking_tool", t, 200)
		}
	}
	if tr, ok := m["tool_result"].(map[string]any); ok && ToolCategory(tool) == core.ToolShell {
		if x := shellFailed.FindStringSubmatch(sanitize.Str(tr, "text_result_for_llm")); x != nil {
			out["error"] = "exit code " + x[1]
		}
	}
	return slim.Marshal(out, raw)
}

func slimInput(tool string, ti map[string]any) map[string]any {
	d := map[string]any{}
	put := func(k string, n int, from ...string) {
		for _, f := range from {
			if v := sanitize.Str(ti, f); v != "" {
				slim.Put(d, k, v, n)
				return
			}
		}
	}
	switch tool {
	case "Bash", "bash", "powershell":
		put("command", 1000, "command")
		put("description", 300, "description")
	case "Write", "Edit", "Read", "create", "edit", "view":
		put("file_path", 500, "path", "file_path")
	case "Grep", "Glob", "grep", "glob":
		put("pattern", 300, "pattern")
		put("path", 500, "path")
	case "WebFetch", "web_fetch":
		put("url", 500, "url")
	case "WebSearch", "web_search":
		put("query", 300, "query")
	case "Agent", "Task", "task":
		put("description", 300, "description", "name")
		put("subagent_type", 100, "agent_type")
	case "ask_user", "AskUserQuestion":
		qs := ti["questions"]
		if q := sanitize.Str(ti, "question"); q != "" {
			qs = []any{map[string]any{"question": q, "options": ti["choices"]}}
		}
		if out := slim.Questions(qs); len(out) > 0 {
			d["questions"] = out
		}
	default:
		slim.ArgNames(d, ti)
	}
	return d
}

var eventTypes = map[string]core.EventType{
	"SessionStart":       core.SessionStarted,
	"SessionEnd":         core.SessionEnded,
	"UserPromptSubmit":   core.TurnStarted,
	"Stop":               core.TurnCompleted,
	"ErrorOccurred":      core.TurnFailed,
	"PreToolUse":         core.ToolStarted,
	"PostToolUse":        core.ToolCompleted,
	"PostToolUseFailure": core.ToolFailed,
	"PreCompact":         core.ContextCompacting,
	"Notification":       core.Notification,
}

// HookEvents are the Copilot events Agent Huddle registers, by their PascalCase names (which select
// the snake_case payload). PermissionRequest is left out on purpose: Copilot fires it even when the
// tool is already allowed, while Notification says when it really asks. SubagentStart and
// SubagentStop are left out because they do not identify the subagent; its own events do.
var HookEvents = []string{"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PostToolUseFailure",
	"Stop", "ErrorOccurred", "PreCompact", "Notification"}

// CheckShape: Copilot sends "timestamp" on every event, with the event names of Claude Code.
func (Adapter) CheckShape(p map[string]any) (core.Shape, string) {
	for _, k := range foreignKeys {
		if _, ok := p[k]; ok {
			return core.ShapeMismatch, "campo " + k + " no pertenece a Copilot CLI"
		}
	}
	name := sanitize.Str(p, "hook_event_name")
	if name == "_invalid" {
		return core.ShapeNeutral, ""
	}
	if _, ok := p["timestamp"]; !ok {
		return core.ShapeMismatch, "falta timestamp, que Copilot CLI envía siempre"
	}
	switch name {
	case "BeforeTool", "AfterTool", "BeforeAgent", "AfterAgent", "PreCompress":
		return core.ShapeMismatch, "evento " + name + " no pertenece a Copilot CLI"
	case "UserPromptSubmit", "Stop", "PreToolUse", "PostToolUse", "PostToolUseFailure", "ErrorOccurred":
		return core.ShapeMatch, ""
	}
	return core.ShapeNeutral, ""
}

// ToolCategory maps Copilot tool names (its own and the ones it borrows from Claude Code).
func ToolCategory(name string) core.ToolCategory {
	switch name {
	case "":
		return ""
	case "Bash", "bash", "powershell":
		return core.ToolShell
	case "Write", "Edit", "create", "edit", "apply_patch":
		return core.ToolFileEdit
	case "Read", "view":
		return core.ToolFileRead
	case "Agent", "Task", "task":
		return core.ToolAgentSpawn
	case "ask_user", "AskUserQuestion":
		return core.ToolUserQuestion
	}
	if strings.HasPrefix(name, "mcp__") {
		return core.ToolMCP
	}
	return core.ToolOther
}

// mainSession matches the ids of the sessions people open. A subagent's events carry instead the id
// of the call that started it, such as "call_4".
var mainSession = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// Normalize converts one Copilot payload into one canonical event.
func (Adapter) Normalize(m map[string]any, env core.Envelope) ([]core.Event, error) {
	// Notification keeps the camelCase id even in the snake_case format.
	sid := sanitize.FirstNonEmpty(sanitize.Str(m, "session_id"), sanitize.Str(m, "sessionId"))
	if sid == "" {
		return nil, core.ErrNoSession
	}
	name := sanitize.FirstNonEmpty(sanitize.Str(m, "hook_event_name"), "Unknown")
	typ, known := eventTypes[name]
	if !known {
		typ = core.Unknown
	}
	tool := sanitize.Str(m, "tool_name")
	e := core.Event{
		Provider: ID, ProviderEvent: name, ProviderSessionID: sid, AgentID: core.MainAgent,
		Type: typ, TypeExact: known, ToolName: tool, ToolCategory: ToolCategory(tool),
		Cwd: sanitize.Str(m, "cwd"), TranscriptPath: sanitize.Str(m, "transcript_path"),
		HookTS: env.HookTS, TimestampSource: "hook", PPID: env.PPID,
	}
	if ts := timestamp(m["timestamp"]); ts > 0 {
		e.HookTS, e.TimestampSource = ts, "provider"
	}
	d := slim.Detail(m)
	if !mainSession.MatchString(sid) {
		e.AgentID, e.SessionFromProcess = sid, true
		e.ParentAgentID, e.ParentProvenance = core.MainAgent, core.ProvInferred
		switch typ {
		case core.TurnStarted:
			e.Type = core.AgentStarted
		case core.TurnCompleted:
			e.Type = core.AgentStopped
		}
	}
	switch name {
	case "UserPromptSubmit":
		slim.Put(d, "prompt", sanitize.Str(m, "prompt"), 500)
	case "SessionStart":
		slim.Put(d, "source", sanitize.Str(m, "source"), 40)
	case "SessionEnd":
		slim.Put(d, "reason", sanitize.Str(m, "reason"), 100)
	case "PreCompact":
		slim.Put(d, "trigger", sanitize.Str(m, "trigger"), 40)
	case "PostToolUse", "PostToolUseFailure", "ErrorOccurred":
		if msg := sanitize.Str(m, "error"); msg != "" {
			slim.Put(d, "error", msg, 300)
			if typ == core.ToolCompleted {
				e.Type = core.ToolFailed
			}
		}
		// Copilot marks as recoverable every attempt, even the last one before giving up: that is not
		// proof that the turn failed. Nor is an error outside the call to the model.
		rec, _ := m["recoverable"].(bool)
		if c := sanitize.Str(m, "error_context"); name == "ErrorOccurred" && (rec || c != "" && c != "model_call") {
			e.Type = core.Notification
		}
	case "Notification":
		slim.Put(d, "notification_type", sanitize.Str(m, "notification_type"), 60)
		if sanitize.Str(m, "notification_type") == "permission_prompt" {
			e.Type, e.Status = core.PermissionRequest, core.StatusPending
			slim.Put(d, "target", sanitize.Str(m, "target"), 1000)
			slim.Put(d, "description", sanitize.Str(m, "asking_tool"), 200)
		}
	}
	if len(d) > 0 {
		e.Detail = d
	}
	return []core.Event{e}, nil
}

// timestamp reads both forms Copilot uses: ISO text and Unix milliseconds.
func timestamp(v any) int64 {
	switch t := v.(type) {
	case string:
		if x, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return x.UnixNano()
		}
	case float64:
		if t > 0 && t < 1e14 {
			return int64(t) * int64(time.Millisecond)
		}
	}
	return 0
}
