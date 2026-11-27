package store

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/core"
	"github.com/Faree2002/agent-huddle/internal/pipeline"
	"github.com/Faree2002/agent-huddle/internal/projects"
	"github.com/Faree2002/agent-huddle/internal/providers"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	r := projects.NewResolver()
	r.Git = func(ctx context.Context, dir string, args ...string) (string, error) {
		return "", errors.New("no git in tests")
	}
	s, err := Open(filepath.Join(t.TempDir(), "t.db"), r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// replay feeds a fixture captured from a REAL Claude Code session (claude -p with an Explore subagent).
func replay(t *testing.T, s *Store, file string) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "testdata", "fixtures", file))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	ts := time.Now().Add(-time.Minute).UnixNano()
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		ts += int64(time.Millisecond)
		e := legacyEvent(t, sc.Bytes(), ts, 4242)
		if _, _, err := s.Apply(e); err != nil {
			t.Fatalf("apply %s: %v", e.ProviderEvent, err)
		}
	}
}

func TestReplayRealSession(t *testing.T) {
	s := testStore(t)
	replay(t, s, "session_subagent.jsonl")

	snap, err := s.Snapshot(24 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 1 {
		t.Fatalf("sessions = %d", len(snap.Sessions))
	}
	ss := snap.Sessions[0]
	if ss.State != StateEnded || ss.EndReason != "other" {
		t.Errorf("session state=%s reason=%s", ss.State, ss.EndReason)
	}
	if ss.Title == "" || ss.ClaudePID != 4242 {
		t.Errorf("title=%q pid=%d", ss.Title, ss.ClaudePID)
	}
	if len(snap.Agents) != 2 {
		t.Fatalf("agents = %d", len(snap.Agents))
	}
	var sub *Agent
	for i := range snap.Agents {
		if snap.Agents[i].AgentID == "ace6dca9d75025ce1" {
			sub = &snap.Agents[i]
		}
	}
	if sub == nil {
		t.Fatal("subagent missing")
	}
	if sub.AgentType != "Explore" || sub.ParentAgentID != "main" || !sub.ParentConfirmed {
		t.Errorf("subagent type=%s parent=%s confirmed=%v", sub.AgentType, sub.ParentAgentID, sub.ParentConfirmed)
	}
	if sub.State != StateFinished || sub.Description == "" || sub.TranscriptPath == "" {
		t.Errorf("subagent state=%s desc=%q transcript=%q", sub.State, sub.Description, sub.TranscriptPath)
	}
	if sub.ErrorCount != 1 || sub.ToolCount != 2 {
		t.Errorf("subagent errors=%d tools=%d", sub.ErrorCount, sub.ToolCount)
	}
	if len(snap.Requests) != 0 {
		t.Errorf("open requests = %d, want 0", len(snap.Requests))
	}
	all, _ := s.AllRequests()
	if len(all) != 1 || all[0].Kind != "permission" || all[0].ToolName != "Bash" {
		t.Fatalf("requests = %+v", all)
	}
	// The denied Bash call never ran: resolution is inferred, never claimed as confirmed.
	if all[0].Resolution != "closed_without_tool" || all[0].ResolutionConfirmed {
		t.Errorf("resolution=%s confirmed=%v", all[0].Resolution, all[0].ResolutionConfirmed)
	}
}

// legacyEvent runs a Claude Code payload through the real ingest pipeline exactly as an existing
// (pre-multi-provider, envelope v1) hook installation delivers it.
func legacyEvent(t *testing.T, payload []byte, ts int64, ppid int) *core.Event {
	t.Helper()
	evs, rej := pipeline.Process(registry{}, core.Envelope{V: 1, HookTS: ts, PPID: ppid, Payload: payload}, core.OriginLive, ts)
	if rej != nil {
		t.Fatalf("rejected: %+v", rej)
	}
	if len(evs) != 1 {
		t.Fatalf("events = %d", len(evs))
	}
	return &evs[0]
}

type registry struct{}

func (registry) Get(id string) (core.Adapter, bool) { return providers.Get(id) }
func (registry) All() []core.Adapter                { return providers.All() }

func ev(t *testing.T, ts int64, payload string) *core.Event {
	t.Helper()
	return legacyEvent(t, []byte(payload), ts, 0)
}

func agentState(t *testing.T, s *Store, sid, aid string) Agent {
	t.Helper()
	_, agents, _, err := s.SessionView(sid)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if a.AgentID == aid {
			return a
		}
	}
	t.Fatalf("agent %s not found", aid)
	return Agent{}
}

func TestOutOfOrderDoesNotRegress(t *testing.T) {
	s := testStore(t)
	base := time.Now().UnixNano()
	mustApply(t, s, ev(t, base, `{"session_id":"s1","hook_event_name":"UserPromptSubmit","cwd":"/w","prompt":"hola"}`))
	// PostToolUse (newer) arrives before PreToolUse (older): async hooks race.
	mustApply(t, s, ev(t, base+20, `{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"ls"}}`))
	mustApply(t, s, ev(t, base+10, `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"ls"}}`))
	a := agentState(t, s, "s1", "main")
	if a.State != StateWorking || a.CurrentTool != "" {
		t.Errorf("state=%s tool=%s, want working with no tool", a.State, a.CurrentTool)
	}
	if a.ToolCount != 1 {
		t.Errorf("tool_count=%d", a.ToolCount)
	}
}

func TestPermissionApprovedAndQuestion(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	mustApply(t, s, ev(t, b, `{"session_id":"s2","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"rm -rf build"}}`))
	mustApply(t, s, ev(t, b+1, `{"session_id":"s2","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm -rf build"}}`))
	if a := agentState(t, s, "s2", "main"); a.State != StateWaitingPermission {
		t.Fatalf("state=%s", a.State)
	}
	_, _, open, _ := s.SessionView("s2")
	if len(open) != 1 {
		t.Fatalf("open=%d", len(open))
	}
	mustApply(t, s, ev(t, b+2, `{"session_id":"s2","hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"t1","tool_input":{"command":"rm -rf build"},"tool_response":{"stdout":""}}`))
	all, _ := s.AllRequests()
	if all[0].Resolution != "approved" || !all[0].ResolutionConfirmed {
		t.Errorf("got %s/%v", all[0].Resolution, all[0].ResolutionConfirmed)
	}
	// AskUserQuestion
	mustApply(t, s, ev(t, b+3, `{"session_id":"s2","hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_use_id":"q1","tool_input":{"questions":[{"question":"¿Postgres o SQLite?","header":"DB","options":[{"label":"Postgres"},{"label":"SQLite"}]}]}}`))
	if a := agentState(t, s, "s2", "main"); a.State != StateWaitingInput {
		t.Fatalf("state=%s", a.State)
	}
	mustApply(t, s, ev(t, b+4, `{"session_id":"s2","hook_event_name":"PostToolUse","tool_name":"AskUserQuestion","tool_use_id":"q1","tool_input":{}}`))
	all, _ = s.AllRequests()
	if all[1].Kind != "question" || all[1].Resolution != "answered" {
		t.Errorf("question: %+v", all[1])
	}
}

func TestConsecutiveFailuresAndStopFailure(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	for i := 0; i < 3; i++ {
		mustApply(t, s, ev(t, b+int64(i), `{"session_id":"s3","hook_event_name":"PostToolUseFailure","cwd":"/w","tool_name":"Bash","error":"Exit code 1"}`))
	}
	if a := agentState(t, s, "s3", "main"); a.ConsecutiveFailures != 3 || a.ErrorCount != 3 {
		t.Errorf("consec=%d errors=%d", a.ConsecutiveFailures, a.ErrorCount)
	}
	mustApply(t, s, ev(t, b+10, `{"session_id":"s3","hook_event_name":"PostToolUse","tool_name":"Bash"}`))
	if a := agentState(t, s, "s3", "main"); a.ConsecutiveFailures != 0 {
		t.Errorf("consec after success=%d", a.ConsecutiveFailures)
	}
	mustApply(t, s, ev(t, b+20, `{"session_id":"s3","hook_event_name":"StopFailure","error":"rate_limit","last_assistant_message":"API Error: Rate limit reached"}`))
	ss, _, _, _ := s.SessionView("s3")
	if a := agentState(t, s, "s3", "main"); a.State != StateError || a.ErrorType != "rate_limit" || ss.State != StateError {
		t.Errorf("agent=%s/%s session=%s", a.State, a.ErrorType, ss.State)
	}
}

func TestLostAndRevive(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	mustApply(t, s, ev(t, b, `{"session_id":"s4","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Bash","tool_use_id":"x"}`))
	if err := s.MarkLost("s4", time.Now()); err != nil {
		t.Fatal(err)
	}
	ss, _, _, _ := s.SessionView("s4")
	if ss.State != StateLost {
		t.Fatalf("state=%s", ss.State)
	}
	mustApply(t, s, ev(t, b+int64(time.Second), `{"session_id":"s4","hook_event_name":"SessionStart","source":"resume"}`))
	ss, _, _, _ = s.SessionView("s4")
	if ss.State == StateLost || ss.EndedAt != nil {
		t.Errorf("after resume state=%s ended=%v", ss.State, ss.EndedAt)
	}
}

func TestInferredParentUntilConfirmed(t *testing.T) {
	s := testStore(t)
	b := time.Now().UnixNano()
	mustApply(t, s, ev(t, b, `{"session_id":"s5","hook_event_name":"PreToolUse","cwd":"/w","tool_name":"Agent","tool_use_id":"T1","tool_input":{"description":"revisar auth","subagent_type":"security-reviewer"}}`))
	mustApply(t, s, ev(t, b+1, `{"session_id":"s5","hook_event_name":"SubagentStart","agent_id":"A1","agent_type":"security-reviewer"}`))
	a := agentState(t, s, "s5", "A1")
	if a.ParentAgentID != "main" || a.ParentConfirmed || a.Description != "revisar auth" {
		t.Fatalf("inferred: %+v", a)
	}
	mustApply(t, s, ev(t, b+2, `{"session_id":"s5","hook_event_name":"PostToolUse","tool_name":"Agent","tool_use_id":"T1","tool_response":{"agentId":"A1","status":"async_launched"}}`))
	if a := agentState(t, s, "s5", "A1"); !a.ParentConfirmed {
		t.Errorf("not confirmed")
	}
}

func mustApply(t *testing.T, s *Store, e *core.Event) {
	t.Helper()
	if _, _, err := s.Apply(e); err != nil {
		t.Fatal(err)
	}
}

func TestPruneKeepsLiveSessions(t *testing.T) {
	s := testStore(t)
	old := time.Now().AddDate(0, 0, -40).UnixNano()
	// ended long ago → pruned
	mustApply(t, s, ev(t, old, `{"session_id":"gone","hook_event_name":"SessionStart","cwd":"/w"}`))
	mustApply(t, s, ev(t, old+1, `{"session_id":"gone","hook_event_name":"SessionEnd","reason":"other"}`))
	// started long ago but still running → kept, with its events
	mustApply(t, s, ev(t, old, `{"session_id":"live","hook_event_name":"SessionStart","cwd":"/w"}`))
	n, err := s.Prune(time.Now().AddDate(0, 0, -30))
	if err != nil {
		t.Fatal(err)
	}
	if n["sessions"] != 1 || n["events"] != 2 {
		t.Errorf("pruned %v", n)
	}
	if ss, _, _, _ := s.SessionView("live"); ss == nil {
		t.Error("live session was pruned")
	}
	if ev, _ := s.Events(EventFilter{SessionID: "live"}); len(ev) != 1 {
		t.Errorf("live session events = %d", len(ev))
	}
	if ss, _, _, _ := s.SessionView("gone"); ss != nil {
		t.Error("old session kept")
	}
}
