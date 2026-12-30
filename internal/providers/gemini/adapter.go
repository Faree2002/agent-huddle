// Package gemini is the Gemini CLI adapter. Verified against gemini-cli 0.45.2 with captured hook
// payloads (interactive and not) and the hook reference shipped with that release.
package gemini

import (
	"regexp"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/providers/slim"
	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

// ID is the provider id.
const ID = "gemini-cli"

// Adapter implements core.Adapter for Gemini CLI.
type Adapter struct{}

// New returns the adapter.
func New() *Adapter { return &Adapter{} }

func (Adapter) Info() core.ProviderInfo {
	return core.ProviderInfo{
		ID: ID, Name: "Gemini CLI", Short: "GE", Color: "#4285f4", Status: "experimental",
		TestedVersions: []string{"0.45.2"}, Docs: "https://geminicli.com/docs/hooks/reference/",
	}
}

// Delivery: Gemini CLI waits for its hooks, so they only write a local file.
func (Adapter) Delivery() core.Delivery { return core.DeliverySpoolFirst }

// AgentProcess: Gemini CLI is a Node program that runs hooks through a shell.
func (Adapter) AgentProcess() string { return "node" }

const src = "Gemini CLI 0.45.2 (hooks capturados) + su referencia de hooks"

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
		core.CapObserveTurns:        partial("Si cortás a Gemini con Esc, el turno figura como terminado"),
		core.CapObserveTools:        ok,
		core.CapObserveToolFailures: ok,
		core.CapObserveErrors:       no("Gemini no avisa por hooks cuando falla la conexión con el modelo ni cuando llega al límite"),
		core.CapObservePermissions:  partial("Gemini avisa cuando pide permiso, pero no cuando se lo rechazan: el pedido se cierra con el evento siguiente"),
		core.CapObserveQuestions:    partial("Se ve la pregunta si Gemini la hace con su herramienta ask_user"),
		core.CapObserveSubagents:    no("Gemini no informa qué subagente hizo cada cosa"),
		core.CapObserveAgentParent:  no("Gemini no informa qué subagente hizo cada cosa"),
		core.CapObserveMessages:     no("Gemini no tiene hooks de mensajes entre agentes"),
		core.CapObserveTasks:        no("Gemini no tiene hooks de tareas"),
		core.CapObserveLiveness:     ok,
		core.CapObserveTimestamps:   ok,
		core.CapControlApprove:      off,
		core.CapControlDeny:         off,
		core.CapControlPause:        off,
		core.CapControlInterrupt:    off,
		core.CapControlMessage:      off,
	}
}

var topKeys = []string{"session_id", "cwd", "transcript_path", "hook_event_name", "timestamp", "source", "reason",
	"tool_name", "notification_type"}

// foreignKeys are never sent by Gemini CLI. Slim keeps them so the server can reject the payload.
var foreignKeys = []string{"turn_id", "prompt_id", "effort", "scratchpad_dir", "tool_use_id", "sessionId", "hookEventName", "toolName"}

// shellFailed matches the line Gemini adds after the output of a command that failed.
var shellFailed = regexp.MustCompile(`(?:^|\n)Exit Code: (-?[1-9]\d*)(?:\n(?:Signal|Background PIDs|Process Group PGID): [^\n]*)*\s*$`)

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
	if s := sanitize.Str(m, "prompt_response"); s != "[no response text]" {
		slim.Put(out, "prompt_response", s, 2000)
	}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		out["tool_input"] = slimInput(sanitize.Str(m, "tool_name"), ti)
	}
	if tr, ok := m["tool_response"].(map[string]any); ok {
		res := map[string]any{"_slim": true}
		if e, ok := tr["error"].(map[string]any); ok {
			res["error"] = sanitize.Clean(sanitize.FirstNonEmpty(sanitize.Str(e, "type"), "error"), 100)
			// The error of an MCP or unknown tool repeats its arguments and its answer.
			switch c := ToolCategory(sanitize.Str(m, "tool_name")); c {
			case core.ToolShell, core.ToolFileEdit, core.ToolFileRead:
				slim.Put(res, "error", sanitize.Str(e, "message"), 300)
			}
		} else if s, _ := tr["llmContent"].(string); sanitize.Str(m, "tool_name") == "run_shell_command" {
			if x := shellFailed.FindStringSubmatch(s); x != nil {
				res["error"] = "exit code " + x[1]
			}
		}
		out["tool_response"] = res
	}
	if det, ok := m["details"].(map[string]any); ok {
		// Only what the tool acts on: the rest holds the files' contents.
		ask := map[string]any{}
		slim.Scalars(ask, det, "type")
		switch sanitize.Str(det, "type") {
		case "exec":
			slim.Put(ask, "target", sanitize.Str(det, "command"), 1000)
		case "edit":
			slim.Put(ask, "target", sanitize.Str(det, "filePath"), 500)
		case "info":
			if us, _ := det["urls"].([]any); len(us) > 0 {
				u, _ := us[0].(string)
				slim.Put(ask, "target", u, 500)
			}
		case "mcp":
			slim.Put(ask, "tool", "mcp_"+sanitize.Str(det, "serverName")+"_"+sanitize.Str(det, "toolName"), 200)
		}
		out["details"] = ask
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
	case "run_shell_command":
		put("command", 1000, "command")
		put("description", 300, "description")
	case "write_file", "replace", "read_file":
		put("file_path", 500, "file_path", "absolute_path")
	case "list_directory", "glob", "grep_search", "search_file_content":
		put("pattern", 300, "pattern")
		put("path", 500, "dir_path", "path")
	case "google_web_search":
		put("query", 300, "query")
	case "web_fetch":
		slim.Put(d, "url", slim.URL(sanitize.FirstNonEmpty(sanitize.Str(ti, "url"), sanitize.Str(ti, "prompt"))), 500)
	case "ask_user":
		if qs := slim.Questions(ti["questions"]); len(qs) > 0 {
			d["questions"] = qs
		}
	default:
		slim.ArgNames(d, ti)
	}
	return d
}

var eventTypes = map[string]core.EventType{
	"SessionStart": core.SessionStarted,
	"SessionEnd":   core.SessionEnded,
	"BeforeAgent":  core.TurnStarted,
	"AfterAgent":   core.TurnCompleted,
	"BeforeTool":   core.ToolStarted,
	"AfterTool":    core.ToolCompleted,
	"Notification": core.Notification,
}

// HookEvents are the Gemini CLI events Agent Huddle registers. PreCompress is left out on purpose:
// Gemini fires it before every call to the model, whether it compresses or not. The model events
// are left out too: they carry the whole conversation.
var HookEvents = []string{"SessionStart", "SessionEnd", "BeforeAgent", "AfterAgent", "BeforeTool", "AfterTool", "Notification"}

// CheckShape: Gemini CLI has its own event names, and sends "timestamp" as text on all of them.
func (Adapter) CheckShape(p map[string]any) (core.Shape, string) {
	for _, k := range foreignKeys {
		if _, ok := p[k]; ok {
			return core.ShapeMismatch, "campo " + k + " no pertenece a Gemini CLI"
		}
	}
	name := sanitize.Str(p, "hook_event_name")
	if name == "_invalid" {
		return core.ShapeNeutral, ""
	}
	if sanitize.Str(p, "timestamp") == "" {
		return core.ShapeMismatch, "falta timestamp, que Gemini CLI envía siempre"
	}
	switch name {
	case "BeforeTool", "AfterTool", "BeforeAgent", "AfterAgent":
		return core.ShapeMatch, ""
	case "PreToolUse", "PostToolUse", "PostToolUseFailure", "UserPromptSubmit", "Stop", "ErrorOccurred", "PermissionRequest":
		return core.ShapeMismatch, "evento " + name + " no pertenece a Gemini CLI"
	}
	return core.ShapeNeutral, ""
}

// ToolCategory maps Gemini CLI tool names to canonical categories.
func ToolCategory(name string) core.ToolCategory {
	switch name {
	case "":
		return ""
	case "run_shell_command":
		return core.ToolShell
	case "write_file", "replace":
		return core.ToolFileEdit
	case "read_file", "read_many_files":
		return core.ToolFileRead
	case "ask_user":
		return core.ToolUserQuestion
	}
	if strings.HasPrefix(name, "mcp_") {
		return core.ToolMCP
	}
	return core.ToolOther
}

// Normalize converts one Gemini CLI payload into one canonical event.
func (Adapter) Normalize(m map[string]any, env core.Envelope) ([]core.Event, error) {
	sid := sanitize.Str(m, "session_id")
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
	if t, err := time.Parse(time.RFC3339Nano, sanitize.Str(m, "timestamp")); err == nil && t.UnixNano() > 0 {
		e.HookTS, e.TimestampSource = t.UnixNano(), "provider"
	}
	d := slim.Detail(m)
	switch name {
	case "BeforeAgent":
		slim.Put(d, "prompt", sanitize.Str(m, "prompt"), 500)
	case "AfterAgent":
		slim.Put(d, "last_message", sanitize.Str(m, "prompt_response"), 500)
	case "SessionStart":
		slim.Put(d, "source", sanitize.Str(m, "source"), 40)
	case "SessionEnd":
		slim.Put(d, "reason", sanitize.Str(m, "reason"), 100)
	case "AfterTool":
		tr, _ := m["tool_response"].(map[string]any)
		if msg := sanitize.Str(tr, "error"); msg != "" {
			e.Type = core.ToolFailed
			slim.Put(d, "error", msg, 300)
		}
	case "Notification":
		slim.Put(d, "notification_type", sanitize.Str(m, "notification_type"), 60)
		ask, _ := m["details"].(map[string]any)
		// Gemini also "asks for permission" to ask the user something: that is the question itself.
		if sanitize.Str(m, "notification_type") == "ToolPermission" && sanitize.Str(ask, "type") != "ask_user" {
			e.Type, e.Status = core.PermissionRequest, core.StatusPending
			slim.Put(d, "target", sanitize.Str(ask, "target"), 1000)
			e.ToolName = sanitize.Str(ask, "tool")
			e.ToolCategory = ToolCategory(e.ToolName)
		}
	}
	if len(d) > 0 {
		e.Detail = d
	}
	return []core.Event{e}, nil
}
