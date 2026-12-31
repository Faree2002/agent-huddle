package store

import (
	"testing"

	"github.com/Faree2002/agent-huddle/internal/core"
)

// Copilot reports a subagent as another session of the same process, asks for its permissions in the
// name of the main agent and never says which tool asks.
func TestSubagentThatLooksLikeASession(t *testing.T) {
	s := testStore(t)
	const second = int64(1e9)
	ts := int64(1_800_000_000) * second
	apply := func(session, agent, pe string, typ core.EventType, tool string, cat core.ToolCategory, detail map[string]any) bool {
		t.Helper()
		ts += second
		e := &core.Event{Provider: "copilot-cli", ProviderEvent: pe, ProviderSessionID: session, AgentID: agent, Type: typ, ToolName: tool, ToolCategory: cat,
			Identity: core.IdentityDeclared, HookTS: ts, ReceivedAt: ts, Origin: core.OriginLive, PPID: 4242, Detail: detail, SessionFromProcess: agent != core.MainAgent}
		if e.SessionFromProcess {
			e.ParentAgentID, e.ParentProvenance = core.MainAgent, core.ProvInferred
		}
		e.Finalize([]byte(pe))
		_, ignored, err := s.Apply(e)
		if err != nil {
			t.Fatal(err)
		}
		return ignored
	}
	str := func(q string) string {
		t.Helper()
		var v string
		if err := s.db.QueryRow(q).Scan(&v); err != nil {
			t.Fatal(q, err)
		}
		return v
	}
	if !apply("call_9", "call_9", "UserPromptSubmit", core.AgentStarted, "", "", nil) || str(`SELECT count(*) FROM sessions`) != "0" {
		t.Fatal("un subagente sin sesión conocida creó una sesión")
	}
	apply("main-1", core.MainAgent, "UserPromptSubmit", core.TurnStarted, "", "", nil)
	apply("main-1", core.MainAgent, "PreToolUse", core.ToolStarted, "Bash", core.ToolShell, map[string]any{"command": "rm x"})
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": "rm x"})
	if got := str(`SELECT tool_name||' '||json_extract(detail,'$.command') FROM requests WHERE resolved_at IS NULL`); got != "Bash rm x" {
		t.Errorf("pedido = %q", got)
	}
	apply("main-1", core.MainAgent, "PostToolUse", core.ToolCompleted, "Bash", core.ToolShell, map[string]any{"command": "rm x"})
	if got := str(`SELECT resolution FROM requests`); got != "approved" {
		t.Errorf("resolución = %q", got)
	}
	apply("main-1", core.MainAgent, "PreToolUse", core.ToolStarted, "Agent", core.ToolAgentSpawn, nil)
	apply("call_4", "call_4", "UserPromptSubmit", core.AgentStarted, "", "", nil)
	win := map[string]any{"file_path": "C:/Windows/win.ini"}
	apply("call_4", "call_4", "PreToolUse", core.ToolStarted, "Read", core.ToolFileRead, win)
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": `C:\Windows\win.ini`})
	if got := str(`SELECT agent_id||' '||tool_name FROM requests WHERE resolved_at IS NULL`); got != "call_4 Read" {
		t.Errorf("pide = %q", got)
	}
	if got := str(`SELECT state FROM agents WHERE agent_id='call_4'`); got != StateWaitingPermission {
		t.Errorf("subagente = %s", got)
	}
	// Denied: the subagent stops without finishing the tool, and then the main agent goes on.
	apply("call_4", "call_4", "Stop", core.AgentStopped, "", "", nil)
	apply("main-1", core.MainAgent, "PostToolUse", core.ToolCompleted, "Agent", core.ToolAgentSpawn, nil)
	if got := str(`SELECT count(*) FROM requests WHERE resolved_at IS NULL`); got != "0" {
		t.Errorf("quedaron %s pedidos abiertos", got)
	}
	if got := str(`SELECT resolution||resolution_confirmed FROM requests WHERE agent_id='call_4'`); got == "approved1" {
		t.Error("un permiso rechazado figura aprobado")
	}
	if got := str(`SELECT count(*)||' '||(SELECT state||' '||parent_agent_id||' '||parent_provenance FROM agents WHERE agent_id='call_4') FROM sessions`); got != "1 finished main inferred" {
		t.Errorf("sesiones y subagente = %s", got)
	}

	// Rejected with Esc: Copilot only says that the call that started the subagent failed.
	apply("main-1", core.MainAgent, "PreToolUse", core.ToolStarted, "Agent", core.ToolAgentSpawn, nil)
	apply("call_5", "call_5", "UserPromptSubmit", core.AgentStarted, "", "", nil)
	apply("call_5", "call_5", "PreToolUse", core.ToolStarted, "Read", core.ToolFileRead, win)
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": `C:\Windows\win.ini`})
	apply("main-1", core.MainAgent, "PostToolUseFailure", core.ToolFailed, "Agent", core.ToolAgentSpawn, nil)
	if got := str(`SELECT state||' '||(SELECT resolution||resolution_confirmed FROM requests WHERE agent_id='call_5') FROM agents WHERE agent_id='call_5'`); got != "finished closed_without_tool0" {
		t.Errorf("rechazado con Esc = %q", got)
	}

	// Two commands at once: finishing one must not answer the other.
	one, two := map[string]any{"command": "exit 5"}, map[string]any{"command": "exit 6"}
	apply("main-1", core.MainAgent, "PreToolUse", core.ToolStarted, "Bash", core.ToolShell, one)
	apply("main-1", core.MainAgent, "PreToolUse", core.ToolStarted, "Bash", core.ToolShell, two)
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": "exit 5"})
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": "exit 6"})
	apply("main-1", core.MainAgent, "PostToolUse", core.ToolCompleted, "Bash", core.ToolShell, two)
	if got := str(`SELECT group_concat(json_extract(detail,'$.command')) FROM requests WHERE resolved_at IS NULL`); got != "exit 5" {
		t.Errorf("abiertos = %q", got)
	}
	if got := str(`SELECT state FROM agents WHERE agent_id='main'`); got != StateWaitingPermission {
		t.Errorf("principal con un permiso abierto = %s", got)
	}

	// Nothing matches: it stays unnamed and is never reported as approved.
	apply("main-1", core.MainAgent, "Notification", core.PermissionRequest, "", "", map[string]any{"target": "otra cosa"})
	apply("main-1", core.MainAgent, "PostToolUse", core.ToolCompleted, "Bash", core.ToolShell, one)
	if got := str(`SELECT resolution||resolution_confirmed FROM requests WHERE tool_name=''`); got != "closed_without_tool0" {
		t.Errorf("sin nombre = %q", got)
	}
}
