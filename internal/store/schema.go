package store

// schemaV1 is the stage-1 schema. Times are unix nanoseconds (INTEGER).
const schemaV1 = `
CREATE TABLE IF NOT EXISTS projects (
  project_id  TEXT PRIMARY KEY,
  root        TEXT NOT NULL,
  name        TEXT NOT NULL,
  kind        TEXT NOT NULL,
  alias       TEXT NOT NULL DEFAULT '',
  first_seen  INTEGER NOT NULL,
  last_seen   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  session_id      TEXT PRIMARY KEY,
  project_id      TEXT NOT NULL,
  cwd             TEXT NOT NULL DEFAULT '',
  worktree_root   TEXT NOT NULL DEFAULT '',
  is_worktree     INTEGER NOT NULL DEFAULT 0,
  branch          TEXT NOT NULL DEFAULT '',
  transcript_path TEXT NOT NULL DEFAULT '',
  claude_pid      INTEGER NOT NULL DEFAULT 0,
  permission_mode TEXT NOT NULL DEFAULT '',
  title           TEXT NOT NULL DEFAULT '',
  alias           TEXT NOT NULL DEFAULT '',
  state           TEXT NOT NULL DEFAULT 'idle',
  started_at      INTEGER NOT NULL,
  last_event_at   INTEGER NOT NULL,
  ended_at        INTEGER,
  end_reason      TEXT NOT NULL DEFAULT '',
  bg_tasks        TEXT NOT NULL DEFAULT '[]',
  origin          TEXT NOT NULL DEFAULT 'live',
  event_count     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS sessions_project ON sessions(project_id);
CREATE INDEX IF NOT EXISTS sessions_last ON sessions(last_event_at);

CREATE TABLE IF NOT EXISTS agents (
  session_id           TEXT NOT NULL,
  agent_id             TEXT NOT NULL,
  agent_type           TEXT NOT NULL DEFAULT '',
  teammate_name        TEXT NOT NULL DEFAULT '',
  description          TEXT NOT NULL DEFAULT '',
  parent_agent_id      TEXT NOT NULL DEFAULT '',
  parent_confirmed     INTEGER NOT NULL DEFAULT 0,
  spawn_tool_use_id    TEXT NOT NULL DEFAULT '',
  alias                TEXT NOT NULL DEFAULT '',
  role                 TEXT NOT NULL DEFAULT '',
  state                TEXT NOT NULL DEFAULT 'idle',
  state_since          INTEGER NOT NULL,
  current_tool         TEXT NOT NULL DEFAULT '',
  current_tool_use_id  TEXT NOT NULL DEFAULT '',
  current_detail       TEXT NOT NULL DEFAULT '',
  error_type           TEXT NOT NULL DEFAULT '',
  tool_count           INTEGER NOT NULL DEFAULT 0,
  error_count          INTEGER NOT NULL DEFAULT 0,
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  last_failed_tool     TEXT NOT NULL DEFAULT '',
  last_message         TEXT NOT NULL DEFAULT '',
  transcript_path      TEXT NOT NULL DEFAULT '',
  started_at           INTEGER NOT NULL,
  last_event_at        INTEGER NOT NULL,
  last_ts              INTEGER NOT NULL DEFAULT 0,
  ended_at             INTEGER,
  PRIMARY KEY (session_id, agent_id)
);

-- Agent-tool calls waiting to be matched with the subagent they start.
CREATE TABLE IF NOT EXISTS spawns (
  session_id      TEXT NOT NULL,
  tool_use_id     TEXT NOT NULL,
  parent_agent_id TEXT NOT NULL,
  subagent_type   TEXT NOT NULL DEFAULT '',
  description     TEXT NOT NULL DEFAULT '',
  hook_ts         INTEGER NOT NULL,
  child_agent_id  TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (session_id, tool_use_id)
);

-- Requests for human attention that Huddle OBSERVED (stage 1 cannot answer them).
CREATE TABLE IF NOT EXISTS requests (
  id                   INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id           TEXT NOT NULL,
  agent_id             TEXT NOT NULL,
  kind                 TEXT NOT NULL,           -- permission | question
  tool_name            TEXT NOT NULL DEFAULT '',
  tool_use_id          TEXT NOT NULL DEFAULT '',
  detail               TEXT NOT NULL DEFAULT '{}',
  created_at           INTEGER NOT NULL,
  resolved_at          INTEGER,
  resolution           TEXT NOT NULL DEFAULT '',
  resolution_confirmed INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS requests_open ON requests(resolved_at);

CREATE TABLE IF NOT EXISTS events (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id  TEXT NOT NULL,
  agent_id    TEXT NOT NULL,
  agent_type  TEXT NOT NULL DEFAULT '',
  event       TEXT NOT NULL,
  tool_name   TEXT NOT NULL DEFAULT '',
  tool_use_id TEXT NOT NULL DEFAULT '',
  prompt_id   TEXT NOT NULL DEFAULT '',
  hook_ts     INTEGER NOT NULL,
  received_at INTEGER NOT NULL,
  origin      TEXT NOT NULL,
  detail      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS events_session ON events(session_id, hook_ts);
CREATE INDEX IF NOT EXISTS events_ts ON events(hook_ts);
CREATE INDEX IF NOT EXISTS events_kind ON events(event, hook_ts);
`
