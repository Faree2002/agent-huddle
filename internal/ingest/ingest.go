// Package ingest turns a raw Claude Code hook payload into a normalized, metadata-only Event.
// Nothing here calls a model: it is plain field extraction, truncation and regex redaction.
package ingest

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Origin of an event.
const (
	OriginLive      = "live"      // received while it happened
	OriginDeferred  = "deferred"  // captured live by the hook, delivered later from the spool
	OriginRecovered = "recovered" // reconstructed from transcripts (later stage)
)

// Event is the normalized form stored and broadcast by Huddle.
type Event struct {
	SessionID      string         `json:"session_id"`
	AgentID        string         `json:"agent_id"` // "main" for the session's main agent
	AgentType      string         `json:"agent_type,omitempty"`
	Name           string         `json:"event"`
	ToolName       string         `json:"tool_name,omitempty"`
	ToolUseID      string         `json:"tool_use_id,omitempty"`
	PromptID       string         `json:"prompt_id,omitempty"`
	Cwd            string         `json:"cwd,omitempty"`
	TranscriptPath string         `json:"transcript_path,omitempty"`
	PermissionMode string         `json:"permission_mode,omitempty"`
	HookTS         int64          `json:"hook_ts"`
	ReceivedAt     int64          `json:"received_at"`
	PPID           int            `json:"ppid,omitempty"`
	Origin         string         `json:"origin"`
	Detail         map[string]any `json:"detail,omitempty"`

	// raw is the (already slimmed) payload, kept in memory only for the state machine.
	raw map[string]any
}

// Raw gives the state machine access to the original fields. Never persisted.
func (e *Event) Raw() map[string]any { return e.raw }

// MainAgent is the agent id used for a session's main conversation.
const MainAgent = "main"

var ErrNoSession = errors.New("payload sin session_id")

// Normalize parses a hook payload. hookTS/receivedAt are unix nanoseconds.
func Normalize(payload []byte, hookTS, receivedAt int64, ppid int, origin string) (*Event, error) {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, err
	}
	e := &Event{
		SessionID:      str(m, "session_id"),
		AgentID:        str(m, "agent_id"),
		AgentType:      str(m, "agent_type"),
		Name:           str(m, "hook_event_name"),
		ToolName:       str(m, "tool_name"),
		ToolUseID:      str(m, "tool_use_id"),
		PromptID:       str(m, "prompt_id"),
		Cwd:            str(m, "cwd"),
		TranscriptPath: str(m, "transcript_path"),
		PermissionMode: str(m, "permission_mode"),
		HookTS:         hookTS,
		ReceivedAt:     receivedAt,
		PPID:           ppid,
		Origin:         origin,
		raw:            m,
	}
	if e.SessionID == "" {
		return nil, ErrNoSession
	}
	if e.Name == "" {
		e.Name = "Unknown"
	}
	if e.AgentID == "" {
		e.AgentID = MainAgent
	}
	if e.HookTS == 0 {
		e.HookTS = receivedAt
	}
	e.Detail = detail(e, m)
	return e, nil
}

func detail(e *Event, m map[string]any) map[string]any {
	d := map[string]any{}
	set := func(k string, v any) {
		switch t := v.(type) {
		case nil:
			return
		case string:
			if t == "" {
				return
			}
		}
		d[k] = v
	}
	if ti, ok := m["tool_input"].(map[string]any); ok {
		for k, v := range toolInput(e.ToolName, ti) {
			d[k] = v
		}
	}
	switch e.Name {
	case "PostToolUse":
		d["success"] = true
		set("duration_ms", m["duration_ms"])
		if tr, ok := m["tool_response"].(map[string]any); ok {
			for _, k := range []string{"agentId", "status", "isAsync", "interrupted"} {
				set("resp_"+k, tr[k])
			}
		}
	case "PostToolUseFailure":
		d["success"] = false
		set("duration_ms", m["duration_ms"])
		set("error", Clean(str(m, "error"), 500))
		set("is_interrupt", m["is_interrupt"])
	case "UserPromptSubmit":
		p := str(m, "prompt")
		if strings.HasPrefix(strings.TrimSpace(p), "<task-notification>") {
			d["system_turn"] = true
			set("task_status", between(p, "<status>", "</status>"))
			set("task_summary", Clean(between(p, "<summary>", "</summary>"), 300))
		} else {
			set("prompt", Clean(p, 500))
		}
	case "Stop", "SubagentStop":
		set("last_message", Clean(str(m, "last_assistant_message"), 500))
		set("agent_transcript_path", str(m, "agent_transcript_path"))
		if bt, ok := m["background_tasks"].([]any); ok {
			var tasks []map[string]any
			for _, x := range bt {
				if t, ok := x.(map[string]any); ok {
					tasks = append(tasks, map[string]any{
						"id": str(t, "id"), "type": str(t, "type"), "status": str(t, "status"),
						"description": Clean(str(t, "description"), 200), "agent_type": str(t, "agent_type"),
					})
				}
			}
			if len(tasks) > 0 {
				d["background_tasks"] = tasks
			}
		}
	case "StopFailure":
		set("error", str(m, "error"))
		set("error_details", Clean(str(m, "error_details"), 300))
		set("last_message", Clean(str(m, "last_assistant_message"), 300))
	case "Notification":
		set("notification_type", str(m, "notification_type"))
		set("title", Clean(str(m, "title"), 200))
		set("message", Clean(str(m, "message"), 300))
	case "SessionStart":
		set("source", str(m, "source"))
		set("model", str(m, "model"))
	case "SessionEnd":
		set("reason", str(m, "reason"))
	case "PermissionRequest":
		set("mcp_server", str(m, "mcp_server"))
	case "PermissionDenied":
		set("reason", Clean(str(m, "reason"), 300))
	case "SubagentStart":
		// identity is in the common fields
	case "TaskCreated", "TaskCompleted":
		set("task_id", str(m, "task_id"))
		set("task_subject", Clean(str(m, "task_subject"), 300))
		set("teammate_name", str(m, "teammate_name"))
	case "TeammateIdle":
		set("teammate_name", str(m, "teammate_name"))
	case "PreCompact", "PostCompact":
		set("trigger", str(m, "trigger"))
	}
	if len(d) == 0 {
		return nil
	}
	return d
}

func toolInput(tool string, ti map[string]any) map[string]any {
	d := map[string]any{}
	put := func(k string, v string, n int) {
		if v != "" {
			d[k] = Clean(v, n)
		}
	}
	switch tool {
	case "Bash", "PowerShell":
		put("command", str(ti, "command"), 1000)
		put("description", str(ti, "description"), 300)
		if b, ok := ti["run_in_background"].(bool); ok && b {
			d["background"] = true
		}
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		put("file_path", firstNonEmpty(str(ti, "file_path"), str(ti, "notebook_path")), 500)
		if c := str(ti, "content"); c != "" {
			d["content_len"] = len(c)
		} else if n, ok := ti["content_len"].(float64); ok {
			d["content_len"] = int(n) // the hook already replaced the content by its length
		}
	case "Glob", "Grep":
		put("pattern", str(ti, "pattern"), 300)
		put("path", str(ti, "path"), 500)
	case "WebFetch":
		put("url", str(ti, "url"), 500)
	case "WebSearch":
		put("query", str(ti, "query"), 300)
	case "Agent", "Task":
		put("description", str(ti, "description"), 300)
		put("subagent_type", str(ti, "subagent_type"), 100)
		put("name", str(ti, "name"), 100)
		if b, ok := ti["run_in_background"].(bool); ok && b {
			d["background"] = true
		}
	case "AskUserQuestion":
		if qs, ok := ti["questions"].([]any); ok {
			var out []map[string]any
			for _, q := range qs {
				qm, ok := q.(map[string]any)
				if !ok {
					continue
				}
				var opts []string
				if os, ok := qm["options"].([]any); ok {
					for _, o := range os {
						if om, ok := o.(map[string]any); ok {
							opts = append(opts, Clean(str(om, "label"), 100))
						}
					}
				}
				out = append(out, map[string]any{
					"question": Clean(str(qm, "question"), 400), "header": Clean(str(qm, "header"), 40),
					"options": opts, "multiSelect": qm["multiSelect"] == true,
				})
			}
			d["questions"] = out
		}
	case "SendMessage":
		put("to", str(ti, "to"), 100)
		put("message", str(ti, "message"), 300)
	case "TaskCreate", "TaskUpdate":
		put("subject", str(ti, "subject"), 300)
		put("status", str(ti, "status"), 40)
		put("task_id", str(ti, "taskId"), 60)
	default:
		// Unknown/MCP tools: only record which keys were passed, never values.
		keys := make([]string, 0, len(ti))
		for k := range ti {
			keys = append(keys, k)
		}
		if len(keys) > 0 {
			d["input_keys"] = keys
		}
	}
	return d
}

// ---- redaction & helpers ----

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{10,}`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9\-]{10,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._\-~+/]{16,}=*`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`), // JWT
}

var kvSecret = regexp.MustCompile(`(?i)\b([A-Za-z0-9_\-]*(password|passwd|pwd|secret|token|api[_\-]?key|apikey|access[_\-]?key)[A-Za-z0-9_\-]*)("?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s"'&;|,]+)`)
var flagSecret = regexp.MustCompile(`(?i)(\s--?[a-z\-]*(password|passwd|secret|token|api-?key)[a-z\-]*)(\s+)("[^"]*"|'[^']*'|[^\s"'&;|]+)`)
var urlCreds = regexp.MustCompile(`(?i)([a-z][a-z0-9+.\-]*://)([^/\s:@]+):([^/\s@]+)@`)

// Redact masks things that look like credentials.
func Redact(s string) string {
	if s == "" {
		return s
	}
	for _, re := range secretPatterns {
		s = re.ReplaceAllString(s, "«redactado»")
	}
	s = urlCreds.ReplaceAllString(s, "$1$2:«redactado»@")
	s = flagSecret.ReplaceAllString(s, "$1$3«redactado»")
	s = kvSecret.ReplaceAllStringFunc(s, func(m string) string {
		sub := kvSecret.FindStringSubmatch(m)
		if len(sub) < 5 || strings.Contains(sub[4], "«redactado»") {
			return m
		}
		return sub[1] + sub[3] + "«redactado»"
	})
	return s
}

// Clean redacts and truncates.
func Clean(s string, max int) string { return Trunc(Redact(s), max) }

// Trunc cuts at a rune boundary.
func Trunc(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// Str is exported for the state machine.
func Str(m map[string]any, k string) string { return str(m, k) }

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[:j])
}
