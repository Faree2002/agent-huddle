// Agent Huddle UI — vanilla JS, no build step. All text from agents is inserted with textContent.

const S = {
  projects: new Map(), sessions: new Map(), agents: new Map(), requests: new Map(),
  recent: [], errors: [], skewMs: 0,
  filter: null,          // {type:'project'|'session', id}
  providers: new Map(),  // id → {name, short, color, capabilities…} from /api/providers
  provider: '',          // provider filter ('' = all)
  rejects: [],           // /api/diagnostics rejects in the last 24 h
  showEnded: false, frozen: false, tab: 'attention', drawer: null,
  hideFinished: true,    // hide finished subagents in the agents table
  ui: { order: ['attention', 'agents', 'alerts'], hidden: [] }, // layout from config.json (/api/ui)
};
const CENTRAL = ['attention', 'agents', 'alerts'];
const SIDE = ['projects', 'activity'];
// Canonical event types (provider-independent). The UI never switches on a provider's own names.
const ERROR_TYPES = new Set(['tool.failed', 'turn.failed', 'permission.denied']);
const ATTN = new Set(['waiting_permission', 'waiting_input']);
const RUN = new Set(['working', 'tool']);
const CLOSED = new Set(['ended', 'lost']);
const PRIORITY = { attention: 0, waiting_permission: 0, waiting_input: 0, error: 1, lost: 1, tool: 2, working: 2, idle: 3, finished: 4, ended: 5 };

let dict = {};
const t = (k, v = {}) => (dict[k] ?? k).replace(/\{(\w+)\}/g, (_, n) => (v[n] ?? ''));
const $ = (id) => document.getElementById(id);

function el(tag, attrs = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === 'class') e.className = v;
    else if (k === 'text') e.textContent = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else e.setAttribute(k, v === true ? '' : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) e.append(c instanceof Node ? c : document.createTextNode(String(c)));
  if (typeof attrs.onclick === 'function' && !NATIVE_INTERACTIVE.has(tag)) makeOperable(e);
  return e;
}

// Elements that already work with the keyboard. Anything else that has a click handler (table rows,
// cards, list items) gets tabindex and Enter/Space, so the whole UI can be used without a mouse
// (WCAG 2.1.1).
const NATIVE_INTERACTIVE = new Set(['a', 'button', 'input', 'select', 'textarea', 'summary']);
function makeOperable(e) {
  if (!e.hasAttribute('tabindex')) e.tabIndex = 0;
  if (!['tr', 'li'].includes(e.tagName.toLowerCase()) && !e.hasAttribute('role')) e.setAttribute('role', 'button');
  e.addEventListener('keydown', (ev) => {
    if ((ev.key === 'Enter' || ev.key === ' ') && ev.target === e) { ev.preventDefault(); e.click(); }
  });
}

// ---------- time ----------
const nowNs = () => (Date.now() + S.skewMs) * 1e6;
function dur(ns) {
  const s = Math.max(0, Math.floor(ns / 1e9));
  if (s < 3) return t('time.now');
  if (s < 60) return t('time.s', { n: s });
  if (s < 600) return s % 60 ? t('time.ms', { m: Math.floor(s / 60), s: s % 60 }) : t('time.m', { n: s / 60 });
  if (s < 3600) return t('time.m', { n: Math.floor(s / 60) });
  if (s < 86400) return t('time.h', { n: Math.floor(s / 3600), m: Math.floor((s % 3600) / 60) });
  return t('time.d', { n: Math.floor(s / 86400) });
}
const ago = (ts) => (nowNs() - ts < 3e9 ? t('time.now') : t('time.ago', { d: dur(nowNs() - ts) }));
const short = (s, n = 48) => (s && s.length > n ? s.slice(0, n - 1) + '…' : s || '');
const clock = (ts) => new Date(ts / 1e6).toLocaleTimeString('es', { hour12: false });

// ---------- naming ----------
const akey = (a) => `${a.session_id}|${a.agent_id}`;
function agentName(a) {
  if (!a) return '?';
  if (a.alias) return a.alias;
  if (a.teammate_name) return a.teammate_name;
  if (a.agent_id === 'main') return t('agents.main');
  return a.agent_type || t('agents.subagent');
}
function sessionName(s, n = 48) {
  if (!s) return '?';
  return short(s.alias || s.title || s.session_id.slice(0, 8), n);
}
function projectName(p) { return p ? (p.alias || p.name) : '?'; }
function providerOf(sessionId) { return S.sessions.get(sessionId)?.provider || ''; }
function providerInfo(id) { return S.providers.get(id) || { id, name: id || '?', short: '?', color: '#7c8a9c' }; }
function providerBadge(id) {
  const p = providerInfo(id);
  const b = el('span', { class: 'prov', title: p.name, text: p.short });
  b.style.setProperty('--prov', p.color); // CSSOM, allowed by the CSP (no inline style attribute)
  b.style.setProperty('--prov-fg', readableOn(p.color));
  return b;
}
// readableOn returns near-black or white, whichever has more contrast on the hex background color
// (WCAG relative luminance), so every provider color keeps its badge text legible.
function readableOn(hex) {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex || '');
  if (!m) return '#ffffff';
  const lin = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; };
  const [r, g, b] = [0, 2, 4].map((i) => lin(parseInt(m[1].slice(i, i + 2), 16)));
  const L = 0.2126 * r + 0.7152 * g + 0.0722 * b;
  return (1.05 / (L + 0.05)) >= ((L + 0.05) / 0.0548) ? '#ffffff' : '#0b1017';
}
function target(d) {
  if (!d) return '';
  return d.command || d.file_path || d.pattern || d.url || d.query || d.description || d.subagent_type || d.to || '';
}

// ---------- data ----------
async function loadProviders() {
  const r = await fetch('api/providers', { cache: 'no-store' });
  if (!r.ok) return;
  const d = await r.json();
  S.providers = new Map(d.providers.map((p) => [p.id, p]));
  S.capKeys = d.capability_keys;
}
async function loadDiagnostics() {
  try {
    const r = await fetch('api/diagnostics', { cache: 'no-store' });
    if (r.ok) S.rejects = (await r.json()).rejects_24h || [];
  } catch { /* offline */ }
}

async function loadSnapshot() {
  const r = await fetch('api/snapshot', { cache: 'no-store' });
  if (r.status === 401) { location.href = 'login'; return; }
  if (!r.ok) throw new Error('snapshot ' + r.status);
  const snap = await r.json();
  S.skewMs = snap.now / 1e6 - Date.now();
  S.projects = new Map(snap.projects.map((p) => [p.project_id, p]));
  S.sessions = new Map(snap.sessions.map((s) => [s.session_id, s]));
  S.agents = new Map(snap.agents.map((a) => [akey(a), a]));
  S.requests = new Map(snap.requests.map((q) => [q.id, q]));
  S.recent = snap.recent;
  S.errors = snap.errors;
  render();
}

function applyUpdate(m) {
  if (m.project) S.projects.set(m.project.project_id, m.project);
  if (m.session) {
    const sid = m.session.session_id;
    S.sessions.set(sid, m.session);
    for (const k of [...S.agents.keys()]) if (k.startsWith(sid + '|')) S.agents.delete(k);
    for (const a of m.agents || []) S.agents.set(akey(a), a);
    for (const [id, q] of [...S.requests]) if (q.session_id === sid) S.requests.delete(id);
    for (const q of m.requests || []) S.requests.set(q.id, q);
  }
  if (m.event && !S.recent.some((e) => e.id === m.event.id)) {
    S.recent.unshift(m.event);
    S.recent.sort((a, b) => b.hook_ts - a.hook_ts || b.id - a.id);
    if (S.recent.length > 400) S.recent.length = 400;
    if (ERROR_TYPES.has(m.event.event_type)) {
      S.errors.unshift(m.event);
      if (S.errors.length > 100) S.errors.length = 100;
    }
  }
  if (S.drawer && m.event && akey(m.event) === S.drawer) refreshDrawerEvents();
  scheduleRender();
}

function connect() {
  setConn('connecting');
  const es = new EventSource('api/stream');
  let resync = true;
  es.addEventListener('hello', async () => {
    setConn('live');
    if (resync) { resync = false; try { await loadSnapshot(); } catch (e) { console.error(e); } }
  });
  es.onmessage = (ev) => { try { applyUpdate(JSON.parse(ev.data)); } catch (e) { console.error(e); } };
  es.onerror = () => { setConn('down'); resync = true; };
  // On reconnect the server sends "hello" again → full resync.
  es.addEventListener('open', () => { resync = true; });
}

function setConn(state) {
  const c = $('conn');
  c.className = 'conn ' + (state === 'live' ? 'live' : state === 'down' ? 'down' : '');
  c.querySelector('.label').textContent = t('conn.' + state);
}

// ---------- visibility ----------
function matchesFilter(s) {
  if (S.provider && s.provider !== S.provider) return false;
  if (S.filter?.type === 'project' && s.project_id !== S.filter.id) return false;
  if (S.filter?.type === 'session' && s.session_id !== S.filter.id) return false;
  return true;
}
function sessionVisible(s) {
  if (!S.showEnded && CLOSED.has(s.state)) return false;
  return matchesFilter(s);
}
const visibleSessions = () => [...S.sessions.values()].filter(sessionVisible);

// ---------- render ----------
let pending = false;
function scheduleRender() {
  if (pending) return;
  pending = true;
  requestAnimationFrame(() => { pending = false; render(); });
}

function render() {
  renderCounters();
  renderTree();
  renderFilter();
  renderAttention();
  renderAgents();
  renderAlerts();
  if (!S.frozen) renderTimeline();
  if (S.drawer) renderDrawerHead();
}

function renderCounters() {
  const live = [...S.sessions.values()].filter((s) => !CLOSED.has(s.state));
  const liveIds = new Set(live.map((s) => s.session_id));
  const agents = [...S.agents.values()].filter((a) => liveIds.has(a.session_id));
  const attn = attentionItems().length;
  const c = {
    attention: attn,
    working: agents.filter((a) => RUN.has(a.state)).length,
    idle: agents.filter((a) => a.state === 'idle').length,
    sessions: live.length,
  };
  const box = $('counters');
  box.replaceChildren(...Object.entries(c).map(([k, n]) => el(k === 'attention' ? 'button' : 'span', {
    type: k === 'attention' ? 'button' : null,
    class: 'counter' + (k === 'attention' ? (n ? ' hot' : ' calm') : '') + (k === 'idle' ? ' optional' : '') + (n ? '' : ' zero'),
    onclick: k === 'attention' ? () => focusPanel('attention') : null,
  }, el('b', { text: n }), t('counters.' + k))));
  document.title = (attn ? `(${attn}) ` : '') + 'Agent Huddle';
  $('tab-attn').textContent = attn || '';
  setFavicon(attn > 0);
}

// Favicon turns orange while something needs attention, so it is visible from another tab.
let faviconHot = null;
function setFavicon(hot) {
  if (hot === faviconHot) return;
  faviconHot = hot;
  $('favicon').href = hot ? 'icon-alert.svg' : 'icon.svg'; // same icon with an orange dot when something needs attention
}
function focusPanel(id) {
  setTab(id);
  const p = document.querySelector(`[data-panel="${id}"]`);
  if (p && !p.hidden) { setFolded(p, false); p.scrollIntoView({ behavior: 'smooth', block: 'start' }); }
}

function renderTree() {
  const tree = $('tree');
  const byProject = new Map();
  for (const s of S.sessions.values()) {
    if (!S.showEnded && CLOSED.has(s.state)) continue;
    if (!byProject.has(s.project_id)) byProject.set(s.project_id, []);
    byProject.get(s.project_id).push(s);
  }
  if (!byProject.size) { tree.replaceChildren(el('div', { class: 'empty', text: t('projects.empty') })); return; }
  const open = new Set([...tree.querySelectorAll('details[open]')].map((d) => d.dataset.id));
  const first = tree.childElementCount === 0 || tree.querySelector('.empty');
  const items = [...byProject.entries()].sort((a, b) => maxLast(b[1]) - maxLast(a[1])).map(([pid, sessions]) => {
    const p = S.projects.get(pid);
    const det = el('details', { 'data-id': pid, open: first || open.has(pid) });
    const sum = el('summary', { class: S.filter?.type === 'project' && S.filter.id === pid ? 'sel' : '', title: p?.root || '' },
      el('span', { class: 'dotstate ' + 's-' + worst(sessions) }),
      el('span', { class: 'name', text: projectName(p), onclick: (ev) => { ev.preventDefault(); ev.stopPropagation(); setFilter({ type: 'project', id: pid }); } }),
      el('span', { class: 'kind', text: p?.kind === 'git' ? 'git' : 'dir' }),
      el('span', { class: 'meta', text: t('projects.sessions', { n: sessions.length }) }));
    det.append(sum);
    const kids = el('div', { class: 'children' });
    for (const s of sessions.sort((a, b) => b.last_event_at - a.last_event_at)) {
      kids.append(el('div', {
        class: 'item' + (S.filter?.type === 'session' && S.filter.id === s.session_id ? ' sel' : ''),
        title: `${s.cwd}\n${s.session_id}`,
        onclick: () => setFilter({ type: 'session', id: s.session_id }),
      }, el('span', { class: 'dotstate s-' + s.state }),
      providerBadge(s.provider),
      el('span', { class: 'name', text: sessionName(s) }),
      s.is_worktree ? el('span', { class: 'kind', text: t('projects.worktree') }) : null,
      s.branch ? el('span', { class: 'meta', text: s.branch }) : null));
    }
    det.append(kids);
    return det;
  });
  tree.replaceChildren(...items);
}
const maxLast = (ss) => Math.max(...ss.map((s) => s.last_event_at));
function worst(ss) {
  return ss.map((s) => s.state).sort((a, b) => (PRIORITY[a] ?? 9) - (PRIORITY[b] ?? 9))[0] || 'idle';
}

function setFilter(f) {
  S.filter = f && S.filter && S.filter.type === f.type && S.filter.id === f.id ? null : f;
  render();
}
function renderFilter() {
  const bar = $('filterbar');
  if (!S.filter) { bar.hidden = true; return; }
  bar.hidden = false;
  $('filter-label').textContent = S.filter.type === 'project'
    ? t('filter.project', { name: projectName(S.projects.get(S.filter.id)) })
    : t('filter.session', { name: sessionName(S.sessions.get(S.filter.id)) });
}

// Everything the user should act on now: pending permissions/questions, lost sessions, API
// errors and tools failing in a loop. Requests first (they block an agent), then by age.
function attentionItems() {
  const vis = new Set(visibleSessions().map((s) => s.session_id));
  const items = [];
  for (const q of S.requests.values()) {
    if (vis.has(q.session_id)) items.push({ kind: 'request', sev: 'warn', ts: q.created_at, q, key: `${q.session_id}|${q.agent_id}` });
  }
  for (const s of S.sessions.values()) {
    if (s.state === 'lost' && matchesFilter(s)) items.push({ kind: 'lost', sev: 'bad', ts: s.ended_at || s.last_event_at, s, key: `${s.session_id}|main` });
  }
  for (const a of S.agents.values()) {
    if (!vis.has(a.session_id)) continue;
    if (a.state === 'error') items.push({ kind: 'api', sev: 'bad', ts: a.state_since, a, key: akey(a) });
    else if (a.consecutive_failures >= 3 && !CLOSED.has(a.state) && a.state !== 'finished') items.push({ kind: 'loop', sev: 'warn', ts: a.last_event_at, a, key: akey(a) });
  }
  const rank = { request: 0, lost: 1, api: 1, loop: 2 };
  return items.sort((x, y) => rank[x.kind] - rank[y.kind] || x.ts - y.ts);
}

function attentionCard(i) {
  const where = (sid) => {
    const s = S.sessions.get(sid);
    return `${projectName(S.projects.get(s?.project_id))} · ${sessionName(s)}`;
  };
  let title, sub, body = [], hint = '';
  switch (i.kind) {
    case 'request': {
      const q = i.q, d = q.detail || {};
      title = q.kind === 'question' ? t('requests.question') : t('requests.permission', { tool: q.tool_name });
      sub = `${agentName(S.agents.get(i.key))} · ${where(q.session_id)}`;
      if (q.kind === 'question' && Array.isArray(d.questions)) {
        for (const qq of d.questions) {
          body.push(el('div', { text: qq.question }));
          body.push(el('ul', {}, (qq.options || []).map((o) => el('li', { text: o }))));
        }
      } else {
        const tg = target(d);
        if (tg) body.push(el('pre', { text: tg }));
        if (d.description && d.description !== tg) body.push(el('div', { class: 'sub wrap', text: d.description }));
      }
      hint = t('requests.where');
      break;
    }
    case 'lost':
      title = t('state.lost');
      sub = where(i.s.session_id);
      hint = t('alerts.lost');
      break;
    case 'api':
      title = t('alerts.api', { err: i.a.error_type || '' });
      sub = `${agentName(i.a)} · ${where(i.a.session_id)}`;
      break;
    case 'loop':
      title = t('alerts.consecutive', { n: i.a.consecutive_failures, tool: i.a.last_failed_tool });
      sub = `${agentName(i.a)} · ${where(i.a.session_id)}`;
      break;
  }
  return el('article', { class: 'attn-card ' + i.sev, tabindex: 0, onclick: () => openDrawer(i.key),
    onkeydown: (e) => { if (e.key === 'Enter') openDrawer(i.key); } },
    el('div', { class: 'attn-head' },
      el('span', { class: 'attn-title', text: title }),
      el('span', { class: 'meta', text: i.kind === 'request' ? t('requests.waiting', { d: dur(nowNs() - i.ts) }) : ago(i.ts) })),
    el('div', { class: 'sub', text: sub, title: sub }),
    ...body,
    hint ? el('div', { class: 'hint', text: hint }) : null);
}

function renderAttention() {
  const list = attentionItems();
  $('attn-count').textContent = list.length || '';
  const panel = $('panel-attention');
  panel.classList.toggle('hot', list.length > 0);
  const box = $('attention');
  if (!list.length) {
    box.replaceChildren(el('div', { class: 'all-clear' }, el('span', { class: 'ok-mark', 'aria-hidden': 'true', text: '✓' }), t('attention.empty')));
    return;
  }
  box.replaceChildren(...list.map(attentionCard));
}

function orderedAgents() {
  const sessions = visibleSessions().sort((a, b) =>
    (PRIORITY[a.state] ?? 9) - (PRIORITY[b.state] ?? 9) || b.last_event_at - a.last_event_at);
  const out = [];
  for (const s of sessions) {
    const mine = [...S.agents.values()].filter((a) => a.session_id === s.session_id &&
      !(S.hideFinished && a.agent_id !== 'main' && a.state === 'finished'));
    const kids = new Map();
    for (const a of mine) {
      const p = a.agent_id === 'main' ? null : (a.parent_agent_id || 'main');
      if (!kids.has(p)) kids.set(p, []);
      kids.get(p).push(a);
    }
    const seen = new Set();
    const walk = (id, depth) => {
      for (const a of (kids.get(id) || []).sort((x, y) => x.started_at - y.started_at)) {
        if (seen.has(akey(a))) continue;
        seen.add(akey(a));
        out.push([a, depth]);
        walk(a.agent_id, depth + 1);
      }
    };
    walk(null, 0);
    for (const a of mine) if (!seen.has(akey(a))) out.push([a, 1]); // orphans (parent unknown yet)
  }
  return out;
}

function activityCell(a, s) {
  const d = a.current_detail || {};
  const since = dur(nowNs() - a.state_since);
  const box = el('div', { class: 'activity' });
  switch (a.state) {
    case 'tool':
      box.append(el('div', { text: t('agents.running_for', { tool: a.current_tool, d: ago(a.state_since) }) }));
      if (target(d)) box.append(el('code', { text: target(d), title: target(d) }));
      break;
    case 'waiting_permission':
      box.append(el('div', { text: t('requests.permission', { tool: a.current_tool }) + ' · ' + t('requests.waiting', { d: since }) }));
      if (target(d)) box.append(el('code', { text: target(d), title: target(d) }));
      break;
    case 'waiting_input': {
      const q = d.questions?.[0]?.question || '';
      box.append(el('div', { text: t('state.waiting_input') + ' · ' + since }), q ? el('div', { class: 'sub', text: q }) : null);
      break;
    }
    case 'working':
      box.append(el('div', { text: t('agents.thinking') + ' · ' + ago(a.state_since) }));
      break;
    case 'error':
      box.append(el('div', { class: 'bad', text: a.error_type || t('state.error') }));
      break;
    case 'idle': {
      const bg = Array.isArray(s?.bg_tasks) ? s.bg_tasks.filter((x) => x.status === 'running').length : 0;
      box.append(el('div', { text: a.agent_id === 'main' ? t('agents.waiting_prompt') : t('state.idle') }));
      if (bg && a.agent_id === 'main') box.append(el('div', { class: 'sub', text: t('agents.bg_tasks', { n: bg }) }));
      if (a.last_message) box.append(el('div', { class: 'sub', text: a.last_message, title: a.last_message }));
      break;
    }
    default:
      if (a.last_message) box.append(el('div', { class: 'sub', text: a.last_message, title: a.last_message }));
  }
  if (a.consecutive_failures >= 3) box.append(el('span', { class: 'tag warn', text: t('agents.consecutive', { n: a.consecutive_failures, tool: a.last_failed_tool }) }));
  return box;
}

// provenance of an agent's parent link (schema v2), falling back to the legacy boolean.
function provenance(a) { return a.parent_provenance || (a.parent_agent_id ? (a.parent_confirmed ? 'confirmed' : 'inferred') : ''); }

function renderAgents() {
  const rows = orderedAgents();
  $('agent-count').textContent = rows.length;
  const body = $('agents');
  if (!rows.length) { body.replaceChildren(el('tr', {}, el('td', { colspan: 5, class: 'empty', text: t('agents.empty') }))); return; }
  body.replaceChildren(...rows.map(([a, depth]) => {
    const s = S.sessions.get(a.session_id);
    const p = S.projects.get(s?.project_id);
    const parent = a.parent_agent_id ? S.agents.get(`${a.session_id}|${a.parent_agent_id}`) : null;
    return el('tr', { class: depth ? 'child' : '', onclick: () => openDrawer(akey(a)) },
      el('td', {}, el('span', { class: 'state s-' + a.state, text: t('state.' + a.state) })),
      el('td', {},
        el('div', {}, depth ? null : providerBadge(s?.provider), el('span', { class: 'agent-name', text: (depth ? '↳ ' : '') + agentName(a) }),
          a.role ? el('span', { class: 'tag', text: a.role }) : null,
          a.agent_type && a.agent_type !== agentName(a) ? el('span', { class: 'tag', text: a.agent_type }) : null,
          parent && provenance(a) !== 'confirmed' ? el('span', { class: 'tag ' + (provenance(a) === 'inferred' ? 'inferred' : 'reported'), title: t('prov.' + provenance(a)), text: t('agents.parent', { name: agentName(parent) }) + (provenance(a) === 'inferred' ? ' ?' : '') }) : null),
        a.description ? el('div', { class: 'sub', text: a.description, title: a.description }) : null,
        el('div', { class: 'counts' }, t('agents.tools_n', { n: a.tool_count }),
          a.error_count ? el('span', { class: 'bad', text: ' · ' + t('agents.errors_n', { n: a.error_count }) }) : null)),
      el('td', {}, activityCell(a, s)),
      el('td', {}, el('div', { text: projectName(p) }), el('div', { class: 'sub', text: sessionName(s) + (s?.branch ? ' · ' + s.branch : '') })),
      el('td', { class: 'nowrap', title: clock(a.last_event_at), text: ago(a.last_event_at) }));
  }));
}

function renderAlerts() {
  const vis = new Set(visibleSessions().map((s) => s.session_id));
  const items = [];
  for (const e of S.errors) {
    if (!ERROR_TYPES.has(e.event_type || legacyType(e))) continue;
    if (!vis.has(e.session_id)) continue;
    const a = S.agents.get(akey(e));
    items.push({ ts: e.hook_ts, sev: (e.event_type || legacyType(e)) === 'turn.failed' ? 'bad' : 'warn', text: `${agentName(a)} — ${summary(e)}`, key: akey(e) });
  }
  for (const r of S.rejects) {
    if (S.provider && r.provider !== S.provider) continue;
    items.push({ ts: r.last, sev: 'warn', text: t('alerts.rejects', { n: r.count, provider: providerInfo(r.provider).name, reason: t('reject.' + r.reason), detail: r.detail }), key: '' });
  }
  items.sort((a, b) => b.ts - a.ts);
  const list = items.slice(0, 40);
  $('alert-count').textContent = list.length || '';
  $('tab-alert').textContent = list.filter((i) => i.sev === 'bad').length || '';
  const box = $('alerts');
  if (!list.length) { box.replaceChildren(el('div', { class: 'empty', text: t('alerts.empty') })); return; }
  box.replaceChildren(...list.map((i) => el('div', { class: 'alert ' + i.sev, onclick: () => i.key && openDrawer(i.key) },
    el('span', { class: 'when', text: ago(i.ts) }), el('span', { class: 'what', text: i.text, title: i.text }))));
}

// Schema-v1 rows that predate event_type (never expected after migration; defensive).
function legacyType(e) {
  return ({ PostToolUseFailure: 'tool.failed', StopFailure: 'turn.failed', PermissionDenied: 'permission.denied', PermissionRequest: 'permission.requested' })[e.event] || 'unknown';
}

function summary(e) {
  const d = e.detail || {};
  const tg = target(d);
  switch (e.event_type || legacyType(e)) {
    case 'session.started': return t('ev.session.started', { source: d.source || '' });
    case 'session.ended': return t('ev.session.ended', { reason: d.reason || '' });
    case 'turn.started': return d.system_turn ? t('ev.system_turn', { text: d.task_summary || d.task_status || '' }) : t('ev.prompt', { text: d.prompt || '' });
    case 'turn.completed': return t('ev.turn.completed', { text: d.last_message || '' });
    case 'turn.failed': return t('ev.turn.failed', { error: d.error || '' });
    case 'turn.interrupted': return t('ev.turn.interrupted');
    case 'tool.started': return t('ev.pre', { tool: e.tool_name, target: tg });
    case 'tool.completed': return t('ev.post', { tool: e.tool_name, target: tg, dur: d.duration_ms != null ? `(${Math.round(d.duration_ms)} ms)` : '' });
    case 'tool.failed': return t('ev.fail', { tool: e.tool_name, error: d.error || '' });
    case 'permission.requested': return t('ev.permission.requested', { tool: e.tool_name, target: tg });
    case 'permission.denied': return t('ev.permission.denied', { tool: e.tool_name, reason: d.reason || '' });
    case 'notification': return t('ev.notification', { text: d.message || d.notification_type || '' });
    case 'agent.started': return t('ev.agent.started', { type: e.agent_type || '' });
    case 'agent.stopped': return t('ev.agent.stopped', { text: d.last_message || '' });
    case 'agent.idle': return t('ev.agent.idle', { name: d.teammate_name || '' });
    case 'task.created': return t('ev.task.created', { text: d.task_subject || '' });
    case 'task.completed': return t('ev.task.completed', { text: d.task_subject || '' });
    case 'context.compacting': return t('ev.context.compacting', { trigger: d.trigger || '' });
    case 'context.compacted': return t('ev.context.compacted', { trigger: d.trigger || '' });
    case 'workspace.changed': return t('ev.workspace.changed');
    default: return t('ev.other', { name: e.event });
  }
}

function timelineItem(e, showWho = true) {
  const a = S.agents.get(akey(e));
  const s = S.sessions.get(e.session_id);
  const type = e.event_type || legacyType(e);
  const cls = 'tl' + (ERROR_TYPES.has(type) ? ' fail' : '') + (type === 'permission.requested' ? ' perm' : '');
  const txt = summary(e);
  return el('li', { class: cls, onclick: () => openDrawer(akey(e)) },
    el('span', { class: 't', text: clock(e.hook_ts) }),
    el('div', {},
      showWho ? el('div', { class: 'who' }, providerBadge(e.provider || s?.provider), `${agentName(a)} · ${sessionName(s, 28)}`,
        e.origin !== 'live' ? el('span', { class: 'origin', title: t('origin.' + e.origin + '.hint'), text: t('origin.' + e.origin) }) : null) : null,
      el('div', { class: 'txt', text: txt, title: txt })));
}

function renderTimeline() {
  const vis = new Set(visibleSessions().map((s) => s.session_id));
  const list = S.recent.filter((e) => vis.has(e.session_id) || (!S.filter && !S.sessions.has(e.session_id))).slice(0, 250);
  const box = $('timeline');
  if (!list.length) { box.replaceChildren(el('li', { class: 'empty', text: t('activity.empty') })); return; }
  box.replaceChildren(...list.map((e) => timelineItem(e)));
}

// ---------- drawer ----------
function openDrawer(key) {
  if (!S.agents.has(key)) return;
  S.drawer = key;
  $('drawer').hidden = false;
  $('drawer-backdrop').hidden = false;
  renderDrawer();
  refreshDrawerEvents();
}
function closeDrawer() {
  S.drawer = null;
  $('drawer').hidden = true;
  $('drawer-backdrop').hidden = true;
}
function renderDrawerHead() {
  const a = S.agents.get(S.drawer);
  if (!a) return;
  $('drawer-title').replaceChildren(providerBadge(providerOf(a.session_id)), ` ${agentName(a)} — ${t('state.' + a.state)}`);
  const st = document.getElementById('drawer-state');
  if (st) st.textContent = `${t('state.' + a.state)} · ${t('detail.since', { d: dur(nowNs() - a.state_since) })}`;
}
function renderDrawer() {
  const a = S.agents.get(S.drawer);
  if (!a) return;
  const s = S.sessions.get(a.session_id);
  const p = S.projects.get(s?.project_id);
  const parent = a.parent_agent_id ? S.agents.get(`${a.session_id}|${a.parent_agent_id}`) : null;
  const kv = (k, v, mono) => [el('dt', { text: t(k) }), el('dd', { class: mono ? 'mono' : '', text: v || t('common.none') })];
  const alias = el('input', { type: 'text', value: a.alias || '', maxlength: 60, placeholder: agentName({ ...a, alias: '' }) });
  const role = el('input', { type: 'text', value: a.role || '', maxlength: 60 });
  const saved = el('span', { class: 'meta' });
  const save = el('button', { class: 'btn primary', type: 'button', text: t('common.save'), onclick: async () => {
    const r = await fetch('api/agents/label', { method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ session_id: a.session_id, agent_id: a.agent_id, alias: alias.value, role: role.value }) });
    saved.textContent = r.ok ? t('common.saved') : 'error ' + r.status;
  } });
  const cur = a.current_detail && a.current_tool ? `${a.current_tool}: ${target(a.current_detail)}` : '';
  $('drawer-body').replaceChildren(...[
    el('div', { class: 'note', id: 'drawer-state' }),
    el('section', {}, el('h2', { text: t('detail.labels') }),
      el('div', { class: 'form-row' }, el('label', {}, t('detail.alias'), alias), el('label', {}, t('detail.role'), role), save, saved)),
    el('section', {}, el('h2', { text: t('detail.title') }), el('dl', { class: 'kv' },
      kv('detail.description', a.description),
      kv('detail.parent', parent ? `${agentName(parent)} — ${t('prov.' + provenance(a))}` : (a.agent_id === 'main' ? '' : t('common.none'))),
      kv('detail.current', cur, true),
      kv('detail.project', p ? `${projectName(p)} (${p.root})` : ''),
      kv('detail.cwd', s?.cwd, true),
      kv('detail.branch', s?.branch ? `${s.branch}${s.is_worktree ? ' · ' + t('projects.worktree') : ''}` : ''),
      kv('detail.mode', s?.permission_mode),
      [el('dt', { text: t('detail.activity_counts') }), el('dd', { text: t('detail.counts', { tools: a.tool_count, errors: a.error_count }) })])),
    a.last_message ? el('section', {}, el('h2', { text: t('detail.last_message') }), el('div', { class: 'msg', text: a.last_message })) : null,
    providerSection(s),
    el('section', {}, el('h2', { text: t('detail.identity') }), el('dl', { class: 'kv' },
      kv('detail.session_id', a.session_id, true),
      kv('detail.agent_id', a.agent_id, true),
      kv('detail.agent_type', a.agent_type, true),
      kv('detail.teammate', a.teammate_name, true),
      kv('detail.pid', s?.claude_pid ? String(s.claude_pid) : '', true),
      kv('detail.transcript', a.transcript_path || s?.transcript_path, true))),
    el('section', {}, el('h2', { text: t('detail.events') }), el('ol', { class: 'timeline', id: 'drawer-events' })),
  ].filter(Boolean));
  renderDrawerHead();
}
function providerSection(s) {
  if (!s) return null;
  const p = providerInfo(s.provider);
  const caps = p.capabilities || {};
  const keys = S.capKeys || Object.keys(caps);
  const row = (k) => {
    const c = caps[k] || { state: 'unavailable', note: '' };
    return el('li', { class: 'cap' },
      el('span', { class: 'cap-state c-' + c.state, text: t('cap.state.' + c.state) }),
      el('span', { text: t('cap.' + k) }),
      c.note ? el('div', { class: 'sub cap-note', text: c.note, title: c.note }) : null);
  };
  return el('section', {}, el('h2', {}, providerBadge(s.provider), ' ', t('detail.provider', { name: p.name })),
    el('dl', { class: 'kv' },
      [el('dt', { text: t('detail.identity_label') }), el('dd', { text: t('identity.' + s.identity) })],
      [el('dt', { text: t('detail.provider_session') }), el('dd', { class: 'mono', text: s.provider_session_id || s.session_id })]),
    s.identity === 'legacy' ? el('div', { class: 'note', text: t('identity.legacy.hint') }) : null,
    el('h2', { text: t('detail.capabilities') }),
    el('ul', { class: 'caps' }, keys.filter((k) => k.startsWith('observe.')).map(row)),
    el('ul', { class: 'caps' }, keys.filter((k) => k.startsWith('control.')).map(row)));
}

async function refreshDrawerEvents() {
  const a = S.agents.get(S.drawer);
  if (!a) return;
  const r = await fetch(`api/events?session=${encodeURIComponent(a.session_id)}&agent=${encodeURIComponent(a.agent_id)}&limit=300`, { cache: 'no-store' });
  if (!r.ok) return;
  const rows = await r.json();
  const box = document.getElementById('drawer-events');
  if (box) box.replaceChildren(...rows.map((e) => timelineItem(e, false)));
}

// ---------- chrome ----------
function setTab(tab) {
  S.tab = tab;
  document.querySelectorAll('[data-tab]').forEach((n) => n.classList.toggle('active', n.dataset.tab === tab));
}
// ---------- layout & settings (config.json "ui") ----------
function applyLayout() {
  const hidden = new Set(S.ui.hidden);
  S.ui.order.forEach((id, i) => { const p = document.querySelector(`[data-panel="${id}"]`); if (p) p.style.order = String(i + 1); });
  for (const id of [...CENTRAL, ...SIDE]) {
    const p = document.querySelector(`[data-panel="${id}"]`);
    if (p) p.hidden = hidden.has(id);
    const tab = document.querySelector(`#tabbar [data-tab="${id}"]`);
    if (tab) { tab.hidden = hidden.has(id); tab.style.order = String(S.ui.order.indexOf(id) + 1 || 9); }
  }
  const lay = $('layout');
  lay.classList.toggle('no-projects', hidden.has('projects'));
  lay.classList.toggle('no-activity', hidden.has('activity'));
  $('tabbar').style.setProperty('--tabs', String([...CENTRAL, 'activity'].filter((id) => !hidden.has(id)).length || 1));
  if (hidden.has(S.tab)) setTab(S.ui.order.find((id) => !hidden.has(id)) || 'activity');
}
async function loadUI() {
  try {
    const r = await fetch('api/ui', { cache: 'no-store' });
    if (r.ok) S.ui = await r.json();
  } catch { /* defaults */ }
  applyLayout();
}

let draft = null;
function openSettings() {
  draft = { order: [...S.ui.order], hidden: new Set(S.ui.hidden) };
  $('settings-msg').textContent = '';
  renderSettings();
  $('settings').showModal();
}
function renderSettings() {
  const toggle = (id) => el('input', { type: 'checkbox', checked: !draft.hidden.has(id), 'aria-label': t('settings.show', { name: t('panel.' + id) }),
    onchange: (e) => { if (e.target.checked) draft.hidden.delete(id); else draft.hidden.add(id); } });
  const move = (i, d) => { const j = i + d; [draft.order[i], draft.order[j]] = [draft.order[j], draft.order[i]]; renderSettings(); };
  $('settings-central').replaceChildren(...draft.order.map((id, i) => el('li', {},
    el('label', { class: 'check big' }, toggle(id), t('panel.' + id)),
    el('span', { class: 'spacer' }),
    el('button', { type: 'button', class: 'btn small', disabled: i === 0, 'aria-label': t('settings.up'), title: t('settings.up'), text: '↑', onclick: () => move(i, -1) }),
    el('button', { type: 'button', class: 'btn small', disabled: i === draft.order.length - 1, 'aria-label': t('settings.down'), title: t('settings.down'), text: '↓', onclick: () => move(i, 1) }))));
  $('settings-side').replaceChildren(...SIDE.map((id) => el('li', {}, el('label', { class: 'check big' }, toggle(id), t('panel.' + id)))));
}
async function saveSettings() {
  const body = { order: draft.order, hidden: [...CENTRAL, ...SIDE].filter((id) => draft.hidden.has(id)) };
  const msg = $('settings-msg');
  try {
    const r = await fetch('api/ui', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (!r.ok) { msg.textContent = t('settings.error', { err: (await r.text()).trim() || r.status }); return; }
    S.ui = await r.json();
  } catch (e) { msg.textContent = t('settings.error', { err: e.message }); return; }
  applyLayout();
  render();
  $('settings').close();
}

// Folding a panel is a per-device convenience (localStorage), not part of config.json.
function foldedSet() { try { return new Set(JSON.parse(localStorage.getItem('huddle.folded') || '[]')); } catch { return new Set(); } }
function setFolded(panel, folded) {
  panel.classList.toggle('folded', folded);
  panel.querySelector('.fold')?.setAttribute('aria-expanded', String(!folded));
  const f = foldedSet();
  if (folded) f.add(panel.dataset.panel); else f.delete(panel.dataset.panel);
  try { localStorage.setItem('huddle.folded', JSON.stringify([...f])); } catch { /* storage unavailable */ }
}

const THEMES = ['dark', 'light', 'auto'];
function applyTheme(th) {
  document.documentElement.dataset.theme = th;
  $('theme-btn').textContent = t('theme.' + th);
  try { localStorage.setItem('huddle.theme', th); } catch { /* storage unavailable */ }
}

async function init() {
  let lang = 'es';
  try { lang = localStorage.getItem('huddle.lang') || 'es'; } catch { /* default */ }
  try { dict = await (await fetch(`i18n/${lang}.json`)).json(); } catch { dict = await (await fetch('i18n/es.json')).json(); }
  document.documentElement.lang = lang;
  document.querySelectorAll('[data-i18n]').forEach((n) => { n.textContent = t(n.dataset.i18n); });

  let th = 'dark';
  try { th = localStorage.getItem('huddle.theme') || 'dark'; } catch { /* default */ }
  applyTheme(THEMES.includes(th) ? th : 'dark');
  $('theme-btn').addEventListener('click', () => applyTheme(THEMES[(THEMES.indexOf(document.documentElement.dataset.theme) + 1) % 3]));
  $('show-ended').addEventListener('change', (e) => { S.showEnded = e.target.checked; render(); });
  $('pause-feed').addEventListener('change', (e) => { S.frozen = e.target.checked; if (!S.frozen) renderTimeline(); });
  $('filter-clear').addEventListener('click', () => { S.filter = null; render(); });
  $('drawer-close').addEventListener('click', closeDrawer);
  $('drawer-backdrop').addEventListener('click', closeDrawer);
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') closeDrawer(); });
  document.querySelectorAll('#tabbar button').forEach((b) => b.addEventListener('click', () => setTab(b.dataset.tab)));
  setTab('attention');
  $('hide-finished').addEventListener('change', (e) => { S.hideFinished = e.target.checked; render(); });
  const folded = foldedSet();
  document.querySelectorAll('.panel[data-panel]').forEach((p) => {
    if (folded.has(p.dataset.panel)) setFolded(p, true);
    p.querySelector('.fold').addEventListener('click', () => setFolded(p, !p.classList.contains('folded')));
  });
  $('settings-btn').addEventListener('click', openSettings);
  $('settings-save').addEventListener('click', saveSettings);
  $('settings-reset').addEventListener('click', () => { draft = { order: [...CENTRAL], hidden: new Set() }; renderSettings(); });
  await loadUI();

  try { await loadProviders(); } catch (e) { console.error(e); }
  const sel = $('provider-filter');
  sel.replaceChildren(el('option', { value: '', text: t('providers.all') }),
    ...[...S.providers.values()].map((p) => el('option', { value: p.id, text: p.name })));
  sel.addEventListener('change', () => { S.provider = sel.value; render(); });
  await loadDiagnostics();
  try { await loadSnapshot(); } catch (e) { console.error(e); }
  connect();
  setInterval(() => { if (!document.hidden) scheduleRender(); }, 1000);
  setInterval(async () => { if (!document.hidden) { await loadDiagnostics(); scheduleRender(); } }, 30000);
}

init();
