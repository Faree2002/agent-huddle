// Example sessions for someone who has nothing connected yet, and for recording a video. They live
// in the page only: nothing here calls the server or saves anything. No DOM, so node can test it.
//
// Every change goes through emit(), which moves the state the way a real event would and returns
// the same message that the live stream sends.

const MIN = 60e9; // times are in nanoseconds, as in the API
const ASK_AGAIN = 25e9; // someone who just answered gets a rest before the next request
const MAIN = 'main';

// createDemo builds the example. t translates; now returns the current time.
export function createDemo(t, now) {
  const projects = new Map(), sessions = new Map(), agents = new Map(), requests = new Map(), answered = new Map();
  let recent = [];
  let lastId = 0;
  let turn = 0;
  const agent = (sid, aid) => agents.get(`${sid}|${aid}`);
  const of = (map, sid) => [...map.values()].filter((x) => x.session_id === sid);
  const isOpen = (sid) => of(requests, sid).length > 0;

  function addAgent(sid, aid, ts, more = {}) {
    agents.set(`${sid}|${aid}`, { session_id: sid, agent_id: aid, agent_type: '', description: '', parent_agent_id: '', alias: '', role: '',
      state: 'idle', state_since: ts, current_tool: '', current_detail: {}, tool_count: 0, error_count: 0, consecutive_failures: 0,
      last_failed_tool: '', last_message: '', started_at: ts, last_event_at: ts, ended_at: null, ...more });
  }
  function addSession(sid, provider, project, branch, title, minutes, tools) {
    const ts = now() - minutes * MIN;
    projects.set(sid, { project_id: sid, name: project, alias: '', root: '/demo/' + project });
    sessions.set(sid, { session_id: sid, provider, identity: '', project_id: sid, cwd: '/demo/' + project, branch, is_worktree: false,
      claude_pid: 1, permission_mode: '', title, alias: '', state: 'active', started_at: ts, last_event_at: ts, ended_at: null });
    addAgent(sid, MAIN, ts, { tool_count: tools });
  }

  function emit(sid, type, { aid = MAIN, tool = '', detail = {}, ts = now(), kind = 'permission' } = {}) {
    const s = sessions.get(sid);
    if (type === 'agent.started') addAgent(sid, aid, ts, { agent_type: aid, description: detail.description, parent_agent_id: MAIN, parent_confirmed: true });
    const a = agent(sid, aid);
    const state = (name) => { a.state = name; a.state_since = ts; };
    const id = ++lastId;
    switch (type) {
      case 'session.ended': s.state = 'ended'; s.ended_at = ts; state('ended'); break;
      case 'tool.started': a.tool_count++; a.current_tool = tool; a.current_detail = detail; state('tool'); break;
      case 'tool.failed': a.error_count++; a.consecutive_failures++; a.last_failed_tool = tool; state('working'); break;
      case 'tool.completed': a.consecutive_failures = 0; state('working'); break;
      case 'permission.requested':
        requests.set(id, { id, session_id: sid, agent_id: aid, kind, tool_name: tool, detail, created_at: ts });
        state(kind === 'question' ? 'waiting_input' : 'waiting_permission');
        break;
      case 'turn.completed': a.last_message = detail.last_message; state('idle'); break;
      case 'agent.stopped': a.last_message = detail.last_message; a.ended_at = ts; state('finished'); break;
      default: state('working');
    }
    a.last_event_at = s.last_event_at = ts;
    const event = { id, session_id: sid, agent_id: aid, agent_type: a.agent_type, provider: s.provider, event: type, event_type: type, tool_name: tool, hook_ts: ts, origin: 'live', detail };
    recent.push(event);
    if (recent.length > 200) recent = recent.slice(-200);
    return { project: projects.get(sid), session: { ...s }, agents: of(agents, sid).map((x) => ({ ...x })), requests: of(requests, sid), event };
  }

  // finish ends the tool that an agent is using, if any.
  const finish = (sid, aid = MAIN) => {
    const a = agent(sid, aid);
    return a.state === 'tool' ? [emit(sid, 'tool.completed', { aid, tool: a.current_tool, detail: a.current_detail })] : [];
  };
  // work is one action of a session that is not waiting for the user.
  const work = (sid, tool, detail, aid = MAIN) => (isOpen(sid) ? [] : [...finish(sid, aid), emit(sid, 'tool.started', { aid, tool, detail })]);

  const ASKS = {
    mobile: [
      { kind: 'question', tool: 'AskUserQuestion', detail: { questions: [{ question: t('demo.mobile.question'), options: [t('demo.mobile.option1'), t('demo.mobile.option2')] }] } },
      { tool: 'Bash', detail: { command: 'git push origin login', description: t('demo.mobile.push') } },
    ],
    api: [
      { tool: 'Bash', detail: { command: 'npm run db:migrate', description: t('demo.api.migrate') } },
      { tool: 'Bash', detail: { command: 'npm install zod', description: t('demo.api.install') } },
    ],
  };
  const asked = { mobile: 0, api: 0 };
  function ask(sid, ts = now()) {
    if (isOpen(sid) || ts - (answered.get(sid) ?? -Infinity) < ASK_AGAIN) return [];
    const q = ASKS[sid][asked[sid]++ % ASKS[sid].length];
    return [...finish(sid), emit(sid, 'permission.requested', { ...q, ts })];
  }

  addSession('blog', 'claude-code', t('demo.blog.project'), 'main', t('demo.blog.title'), 95, 31);
  addSession('shop', 'claude-code', t('demo.shop.project'), 'fix/cart', t('demo.shop.title'), 42, 57);
  addSession('api', 'codex', t('demo.api.project'), 'feat/refunds', t('demo.api.title'), 28, 24);
  addSession('mobile', 'claude-code', t('demo.mobile.project'), 'login', t('demo.mobile.title'), 19, 18);
  addSession('docs', 'copilot-cli', t('demo.docs.project'), 'main', t('demo.docs.title'), 16, 12);
  addSession('web', 'gemini-cli', t('demo.web.project'), 'landing', t('demo.web.title'), 11, 9);

  const before = (sid, minutes, type, more) => emit(sid, type, { ...more, ts: now() - minutes * MIN });
  before('blog', 48, 'turn.completed', { detail: { last_message: t('demo.blog.done') } });
  before('blog', 47, 'session.ended');
  before('mobile', 19, 'turn.started', { detail: { prompt: t('demo.mobile.title') } });
  before('docs', 16, 'turn.started', { detail: { prompt: t('demo.docs.title') } });
  before('web', 11, 'turn.started', { detail: { prompt: t('demo.web.title') } });
  before('docs', 8, 'turn.completed', { detail: { last_message: t('demo.docs.done') } });
  before('shop', 7, 'tool.failed', { tool: 'Bash', detail: { command: 'npm test', error: t('demo.shop.error') } });
  before('shop', 5, 'agent.started', { aid: 'Explore', detail: { description: t('demo.shop.helper') } });
  before('shop', 4, 'tool.started', { aid: 'Explore', tool: 'Grep', detail: { pattern: 'applyDiscount' } });
  before('mobile', 3, 'tool.completed', { tool: 'Edit', detail: { file_path: 'src/login/Form.tsx' } });
  ask('mobile', now() - 2 * MIN);
  before('api', 1, 'tool.started', { tool: 'Read', detail: { file_path: 'src/refunds.ts' } });
  before('web', .5, 'tool.started', { tool: 'write_file', detail: { file_path: 'landing/index.html' } });
  before('shop', .2, 'tool.started', { tool: 'Edit', detail: { file_path: 'src/cart/total.js' } });

  const helper = () => {
    const a = agent('shop', 'Explore');
    return a.state === 'finished' ? [emit('shop', 'agent.started', { aid: 'Explore', detail: { description: t('demo.shop.helper') } })]
      : [...finish('shop', 'Explore'), emit('shop', 'agent.stopped', { aid: 'Explore', detail: { last_message: t('demo.shop.helper_done') } })];
  };
  // What happens every few seconds, over and over.
  const SCRIPT = [
    () => work('shop', 'Bash', { command: 'npm test' }),
    () => work('web', 'read_file', { file_path: 'landing/styles.css' }),
    () => ask('api'),
    () => work('shop', 'Read', { file_path: 'src/cart/coupon.js' }),
    helper,
    () => [...finish('web'), emit('web', 'turn.completed', { detail: { last_message: t('demo.web.done') } })],
    () => work('mobile', 'Edit', { file_path: 'src/login/Form.tsx' }),
    () => work('shop', 'Edit', { file_path: 'src/cart/total.js' }),
    () => work('api', 'apply_patch', { file_path: 'src/refunds.ts' }),
    () => [emit('web', 'turn.started', { detail: { prompt: t('demo.web.next') } })],
    helper,
    () => work('web', 'write_file', { file_path: 'landing/index.html' }),
    () => ask('mobile'),
  ];

  return {
    snapshot: () => ({ now: now(), projects: [...projects.values()], sessions: [...sessions.values()].map((s) => ({ ...s })), agents: [...agents.values()].map((a) => ({ ...a })),
      requests: [...requests.values()], recent: [...recent].sort((a, b) => b.hook_ts - a.hook_ts), errors: recent.filter((e) => e.event_type === 'tool.failed') }),
    step: () => SCRIPT[turn++ % SCRIPT.length](),
    // answer is what "Ir a la sesión" does here: the request is solved as if the user had answered it.
    answer(sid) {
      const q = of(requests, sid)[0];
      if (!q) return [];
      requests.delete(q.id);
      answered.set(sid, now());
      if (q.kind === 'question') return [emit(sid, 'turn.started', { detail: { prompt: q.detail.questions[0].options[0] } })];
      return [emit(sid, 'tool.started', { tool: q.tool_name, detail: q.detail })];
    },
    limits() {
      const reading = (used_percent) => ({ reading: { read_at: now(), windows: [{ minutes: 300, used_percent, resets_at: now() / 1e9 + 7200 }] } });
      return { 'claude-code': reading(42), codex: reading(18) };
    },
  };
}
