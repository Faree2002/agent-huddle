package claudecode

import (
	"strings"

	"github.com/Faree2002/agent-huddle/internal/sanitize"
)

// detail and toolInput extract normalized, trimmed and redacted metadata from a Claude Code
// payload. Ported unchanged from the pre-multi-provider ingest package (behaviour preserved).

func detail(event, tool string, m map[string]any) map[string]any {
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
		for k, v := range toolInput(tool, ti) {
			d[k] = v
		}
	}
	switch event {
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
		set("error", sanitize.Clean(sanitize.Str(m, "error"), 500))
		set("is_interrupt", m["is_interrupt"])
	case "UserPromptSubmit":
		p := sanitize.Str(m, "prompt")
		if strings.HasPrefix(strings.TrimSpace(p), "<task-notification>") {
			d["system_turn"] = true
			set("task_status", sanitize.Between(p, "<status>", "</status>"))
			set("task_summary", sanitize.Clean(sanitize.Between(p, "<summary>", "</summary>"), 300))
		} else {
			set("prompt", sanitize.Clean(request(p), 500))
		}
	case "Stop", "SubagentStop":
		set("last_message", sanitize.Clean(sanitize.Str(m, "last_assistant_message"), 500))
		set("agent_transcript_path", sanitize.Str(m, "agent_transcript_path"))
		if bt, ok := m["background_tasks"].([]any); ok {
			var tasks []map[string]any
			for _, x := range bt {
				if t, ok := x.(map[string]any); ok {
					tasks = append(tasks, map[string]any{
						"id": sanitize.Str(t, "id"), "type": sanitize.Str(t, "type"), "status": sanitize.Str(t, "status"),
						"description": sanitize.Clean(sanitize.Str(t, "description"), 200), "agent_type": sanitize.Str(t, "agent_type"),
					})
				}
			}
			if len(tasks) > 0 {
				d["background_tasks"] = tasks
			}
		}
	case "StopFailure":
		set("error", sanitize.Str(m, "error"))
		set("error_details", sanitize.Clean(sanitize.Str(m, "error_details"), 300))
		set("last_message", sanitize.Clean(sanitize.Str(m, "last_assistant_message"), 300))
	case "Notification":
		set("notification_type", sanitize.Str(m, "notification_type"))
		set("title", sanitize.Clean(sanitize.Str(m, "title"), 200))
		set("message", sanitize.Clean(sanitize.Str(m, "message"), 300))
	case "SessionStart":
		set("source", sanitize.Str(m, "source"))
		set("model", sanitize.Str(m, "model"))
	case "SessionEnd":
		set("reason", sanitize.Str(m, "reason"))
	case "PermissionRequest":
		set("mcp_server", sanitize.Str(m, "mcp_server"))
	case "PermissionDenied":
		set("reason", sanitize.Clean(sanitize.Str(m, "reason"), 300))
	case "SubagentStart":
		// identity is in the common fields
	case "TaskCreated", "TaskCompleted":
		set("task_id", sanitize.Str(m, "task_id"))
		set("task_subject", sanitize.Clean(sanitize.Str(m, "task_subject"), 300))
		set("teammate_name", sanitize.Str(m, "teammate_name"))
	case "TeammateIdle":
		set("teammate_name", sanitize.Str(m, "teammate_name"))
	case "PreCompact", "PostCompact":
		set("trigger", sanitize.Str(m, "trigger"))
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
			d[k] = sanitize.Clean(v, n)
		}
	}
	switch tool {
	case "Bash", "PowerShell":
		put("command", sanitize.Str(ti, "command"), 1000)
		put("description", sanitize.Str(ti, "description"), 300)
		if b, ok := ti["run_in_background"].(bool); ok && b {
			d["background"] = true
		}
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		put("file_path", sanitize.FirstNonEmpty(sanitize.Str(ti, "file_path"), sanitize.Str(ti, "notebook_path")), 500)
		if c := sanitize.Str(ti, "content"); c != "" {
			d["content_len"] = len(c)
		} else if n, ok := ti["content_len"].(float64); ok {
			d["content_len"] = int(n) // the hook already replaced the content by its length
		}
	case "Glob", "Grep":
		put("pattern", sanitize.Str(ti, "pattern"), 300)
		put("path", sanitize.Str(ti, "path"), 500)
	case "WebFetch":
		put("url", sanitize.Str(ti, "url"), 500)
	case "WebSearch":
		put("query", sanitize.Str(ti, "query"), 300)
	case "Agent", "Task":
		put("description", sanitize.Str(ti, "description"), 300)
		put("subagent_type", sanitize.Str(ti, "subagent_type"), 100)
		put("name", sanitize.Str(ti, "name"), 100)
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
							opts = append(opts, sanitize.Clean(sanitize.Str(om, "label"), 100))
						}
					}
				}
				out = append(out, map[string]any{
					"question": sanitize.Clean(sanitize.Str(qm, "question"), 400), "header": sanitize.Clean(sanitize.Str(qm, "header"), 40),
					"options": opts, "multiSelect": qm["multiSelect"] == true,
				})
			}
			d["questions"] = out
		}
	case "SendMessage":
		put("to", sanitize.Str(ti, "to"), 100)
		put("message", sanitize.Str(ti, "message"), 300)
	case "TaskCreate", "TaskUpdate":
		put("subject", sanitize.Str(ti, "subject"), 300)
		put("status", sanitize.Str(ti, "status"), 40)
		put("task_id", sanitize.Str(ti, "taskId"), 60)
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
