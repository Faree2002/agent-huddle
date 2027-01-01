package store

import (
	"testing"
	"time"
)

// Claude Code sends neither SubagentStart nor SubagentStop for some built-in subagents (web-fetch):
// the only sign that they ended is the answer of the Agent call that started them.
func TestSubagentEndsWithTheCallThatStartedIt(t *testing.T) {
	const (
		call      = `{"session_id":"s","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Agent","tool_use_id":"T1","tool_input":{"description":"read the terms","subagent_type":"web-fetch"}}`
		childPre  = `{"session_id":"s","hook_event_name":"PreToolUse","agent_id":"A1","agent_type":"web-fetch","tool_name":"WebFetch","tool_use_id":"W1","tool_input":{"url":"https://example.com"}}`
		childPost = `{"session_id":"s","hook_event_name":"PostToolUse","agent_id":"A1","agent_type":"web-fetch","tool_name":"WebFetch","tool_use_id":"W1","tool_input":{"url":"https://example.com"}}`
		childNext = `{"session_id":"s","hook_event_name":"PreToolUse","agent_id":"A1","agent_type":"web-fetch","tool_name":"WebFetch","tool_use_id":"W2","tool_input":{"url":"https://example.com/b"}}`
		childStop = `{"session_id":"s","hook_event_name":"SubagentStop","agent_id":"A1","agent_type":"web-fetch","last_assistant_message":"done"}`
		done      = `{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Agent","tool_use_id":"T1","tool_response":{"agentId":"A1","status":"completed"}}`
		launched  = `{"session_id":"s","hook_event_name":"PostToolUse","tool_name":"Agent","tool_use_id":"T1","tool_response":{"agentId":"A1","status":"async_launched","isAsync":true}}`
	)
	type hook struct {
		ms      int64
		payload string
	}
	for _, c := range []struct {
		name  string
		hooks []hook
		want  string // state once the process is gone
		ended int64  // ms, when finished
	}{
		{"foreground", []hook{{0, call}, {10, childPre}, {20, childPost}, {30, done}}, StateFinished, 30},
		{"last result stamped after the answer", []hook{{0, call}, {10, childPre}, {30, done}, {31, childPost}}, StateFinished, 30},
		{"answer applied after a later result", []hook{{0, call}, {10, childPre}, {31, childPost}, {30, done}}, StateFinished, 30},
		{"last tool applied after the answer", []hook{{0, call}, {30, done}, {10, childPre}, {20, childPost}}, StateFinished, 30},
		{"its own end was reported too", []hook{{0, call}, {10, childPre}, {20, childPost}, {25, childStop}, {30, done}}, StateFinished, 25},
		{"its own end applied late", []hook{{0, call}, {10, childPre}, {20, childPost}, {30, done}, {25, childStop}}, StateFinished, 25},
		{"background", []hook{{0, call}, {10, childPre}, {20, launched}, {30, childPost}}, StateLost, 0},
		{"resumed later", []hook{{0, call}, {10, childPre}, {20, childPost}, {30, done}, {5000, childNext}}, StateLost, 0},
		{"answer applied after it was resumed", []hook{{0, call}, {10, childPre}, {20, childPost}, {5000, childNext}, {30, done}}, StateLost, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t)
			b := time.Now().UnixNano()
			for _, h := range c.hooks {
				mustApply(t, s, ev(t, b+h.ms*int64(time.Millisecond), h.payload))
			}
			if err := s.MarkLost("s", time.Now()); err != nil {
				t.Fatal(err)
			}
			if a := agentState(t, s, "s", "A1"); a.State != c.want || a.Description != "read the terms" {
				t.Errorf("state=%s description=%q, want %s", a.State, a.Description, c.want)
			}
			if c.want != StateFinished {
				return
			}
			var ended int64
			if err := s.db.QueryRow(`SELECT ended_at FROM agents WHERE agent_id='A1'`).Scan(&ended); err != nil {
				t.Fatal(err)
			}
			if got := (ended - b) / int64(time.Millisecond); got != c.ended {
				t.Errorf("ended at %d ms, want %d", got, c.ended)
			}
		})
	}
}
