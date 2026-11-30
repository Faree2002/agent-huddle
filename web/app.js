// Agent Huddle UI — vanilla JS, no build step. All text from agents is inserted with textContent.
//
// Layout: a status line that says in one sentence whether something needs you, the "Te necesitan"
// list, one card per session (grouped by project) that explains in plain words what it is doing,
// and an optional "Qué pasó recién" activity panel. Clicking a card opens the session detail.

const S = {
  projects: new Map(), sessions: new Map(), agents: new Map(), requests: new Map(),
  recent: [], errors: [], skewMs: 0,
  providers: new Map(), capKeys: null, rejects: [],
  showEnded: false, feed: 'all', conn: 'connecting',
  drawer: null,      // {sid, aid}
  canFocus: false,   // "Ir a la sesión" works here (Windows, on this PC)
  controlEnabled: false,
  ui: null, hiddenProv: new Set(), // providers hidden from the panel (display only: still stored)
  local: false,      // this PC (not a phone on the LAN): PC-only actions such as the backup
};
const ERROR_TYPES = new Set(['tool.failed', 'turn.failed', 'permission.denied']);
const RUN = new Set(['working', 'tool']);
const CLOSED = new Set(['ended', 'lost']);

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
// Anything with a click handler that is not natively interactive gets tabindex and Enter/Space,
// so the whole UI works without a mouse (WCAG 2.1.1).
const NATIVE_INTERACTIVE = new Set(['a', 'button', 'input', 'select', 'textarea', 'summary']);
function makeOperable(e) {
  if (!e.hasAttribute('tabindex')) e.tabIndex = 0;
  if (!['li'].includes(e.tagName.toLowerCase()) && !e.hasAttribute('role')) e.setAttribute('role', 'button');
  e.addEventListener('keydown', (ev) => {
    if ((ev.key === 'Enter' || ev.key === ' ') && ev.target === e) { ev.preventDefault(); e.click(); }
  });
}
const stop = (fn) => (ev) => { ev.stopPropagation(); fn(ev); };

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
const clock = (ts) => new Date(ts / 1e6).toLocaleTimeString('es', { hour12: false, hour: '2-digit', minute: '2-digit' });

// ---------- naming ----------
const akey = (a) => `${a.session_id}|${a.agent_id}`;
function agentName(a) {
  if (!a) return '?';
  if (a.alias) return a.alias;
  if (a.teammate_name) return a.teammate_name;
  if (a.agent_id === 'main') return t('agents.main');
  return a.agent_type || t('agents.subagent');
}
function sessionTitle(s, n = 120) {
  if (!s) return '?';
  return short(s.alias || s.title || t('session.untitled'), n);
}
function projectName(p) { return p ? (p.alias || p.name) : '?'; }
function providerInfo(id) { return S.providers.get(id) || { id, name: id || '?', short: '?', color: '#7c8a9c' }; }
function providerBadge(id) {
  const p = providerInfo(id);
  const b = el('span', { class: 'prov', title: p.name, text: p.short });
  b.style.setProperty('--prov', p.color); // CSSOM, allowed by the CSP (no inline style attribute)
  b.style.setProperty('--prov-fg', readableOn(p.color));
  return b;
}
// readableOn returns near-black or white, whichever has more contrast on the background color.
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

// What a tool does, in plain words ("Ejecutando un comando"). Unknown tools fall back to their name.
const TOOL_VERB = {
  Bash: 'cmd', PowerShell: 'cmd', BashOutput: 'cmd', KillShell: 'cmd',
  Read: 'read', NotebookRead: 'read',
  Edit: 'edit', MultiEdit: 'edit', Write: 'edit', NotebookEdit: 'edit',
  Grep: 'search', Glob: 'search', LS: 'search',
  WebFetch: 'web', WebSearch: 'web',
  Agent: 'delegate', Task: 'delegate',
  TodoWrite: 'todo', TaskCreate: 'todo', TaskUpdate: 'todo',
};
function toolVerb(tool, form = 'doing') {
  const k = TOOL_VERB[tool] || (tool?.startsWith('mcp__') ? 'mcp' : '');
  return k ? t(`tool.${k}.${form}`) : t(`tool.other.${form}`, { tool: tool || '?' });
}

// ---------- session status ----------
// kind drives the color: attention (needs you), bad (broken), busy, idle (waiting for you), closed.
function mainAgent(sid) { return S.agents.get(`${sid}|main`); }
function sessionAgents(sid) { return [...S.agents.values()].filter((a) => a.session_id === sid); }
function openRequests(sid) { return [...S.requests.values()].filter((q) => q.session_id === sid).sort((a, b) => a.created_at - b.created_at); }

function sessionStatus(s) {
  const agents = sessionAgents(s.session_id);
  const main = mainAgent(s.session_id) || agents[0];
  const reqs = openRequests(s.session_id);
  if (s.state === 'lost') return { kind: 'bad', label: t('status.lost') };
  if (s.state === 'ended') return { kind: 'closed', label: t('status.ended') };
  if (reqs.length || agents.some((a) => a.state === 'waiting_permission' || a.state === 'waiting_input')) {
    const q = reqs[0];
    const question = q ? q.kind === 'question' : agents.some((a) => a.state === 'waiting_input');
    return { kind: 'attention', label: question ? t('status.question') : t('status.permission') };
  }
  if (agents.some((a) => a.state === 'error')) return { kind: 'bad', label: t('status.api_error') };
  if (agents.some((a) => a.consecutive_failures >= 3 && !CLOSED.has(a.state) && a.state !== 'finished')) return { kind: 'bad', label: t('status.loop') };
  if (agents.some((a) => RUN.has(a.state))) {
    return { kind: 'busy', label: main && main.state === 'working' && !agents.some((a) => a.state === 'tool') ? t('status.thinking') : t('status.working') };
  }
  return { kind: 'idle', label: t('status.idle') };
}
function pill(st, extra = '') { return el('span', { class: `pill k-${st.kind} ${extra}`, text: st.label }); }

// "Ahora" box: what the session is doing right now, in words, plus the concrete target.
function nowBox(s) {
  const agents = sessionAgents(s.session_id);
  const main = mainAgent(s.session_id);
  const box = el('div', { class: 'now' });
  const label = (k) => box.append(el('span', { class: 'now-label', text: t(k) }));
  const busy = agents.filter((a) => a.state === 'tool').sort((a, b) => b.state_since - a.state_since);
  const req = openRequests(s.session_id)[0];
  if (s.state === 'lost') {
    label('now.label.what_happened');
    box.append(el('span', { class: 'now-text', text: t('now.lost') }));
  } else if (req) {
    const d = req.detail || {};
    label('now.label.waiting');
    if (req.kind === 'question') {
      box.append(el('span', { class: 'now-text', text: d.questions?.[0]?.question || t('status.question') }));
    } else {
      box.append(el('span', { class: 'now-text', text: t('now.wants', { what: toolVerb(req.tool_name, 'inf') }) }));
      if (target(d)) box.append(el('code', { text: target(d), title: target(d) }));
    }
  } else if (busy.length) {
    const a = busy[0];
    label('now.label.now');
    box.append(el('span', { class: 'now-text', text: toolVerb(a.current_tool) + (a.agent_id !== 'main' ? ' ' + t('now.by', { name: agentName(a) }) : '') }));
    if (target(a.current_detail)) box.append(el('code', { text: target(a.current_detail), title: target(a.current_detail) }));
  } else if (main && main.state === 'working') {
    label('now.label.now');
    box.append(el('span', { class: 'now-text', text: t('now.thinking') }));
  } else if (main?.state === 'error') {
    label('now.label.what_happened');
    box.append(el('span', { class: 'now-text', text: t('now.api_error', { err: main.error_type || '' }) }));
  } else {
    label(s.state === 'ended' ? 'now.label.last' : 'now.label.done');
    const msg = main?.last_message;
    box.append(msg ? el('span', { class: 'quote', text: msg, title: msg }) : el('span', { class: 'now-text', text: t('now.waiting_prompt') }));
  }
  return box;
}

// ---------- data ----------
async function loadProviders() {
  const r = await fetch('api/providers', { cache: 'no-store' });
  if (!r.ok) return;
  const d = await r.json();
  S.providers = new Map(d.providers.map((p) => [p.id, p]));
  S.capKeys = d.capability_keys;
  S.controlEnabled = !!d.control_enabled;
}
// Interface preferences saved in config.json (GET/POST api/ui). Only hidden_providers is used
// here; the rest is sent back unchanged.
async function loadUI() {
  try {
    const r = await fetch('api/ui', { cache: 'no-store' });
    if (r.ok) setUI(await r.json());
  } catch { /* offline: every provider shown */ }
}
function setUI(u) {
  S.ui = u;
  S.hiddenProv = new Set(u.hidden_providers || []);
}
async function loadHealth() {
  try {
    const r = await fetch('api/health', { cache: 'no-store' });
    if (r.ok) {
      const h = await r.json();
      S.canFocus = !!h.can_focus;
      S.local = !!h.local;
    }
  } catch { /* offline */ }
}
async function loadDiagnostics() {
  try {
    const r = await fetch('api/diagnostics', { cache: 'no-store' });
    if (r.ok) S.rejects = (await r.json()).rejects_24h || [];
  } catch { /* offline */ }
}
// ---------- update notice (Windows app only; the server reports "unsupported" elsewhere) ----------
async function loadUpdate() {
  try {
    const r = await fetch('api/update', { cache: 'no-store' });
    if (r.ok) renderUpdate(await r.json());
  } catch { /* offline */ }
}
function renderUpdate(st) {
  const show = st && st.state === 'available';
  $('update-banner').hidden = !show;
  if (show) $('update-title').textContent = t('update.title').replace('{version}', st.version);
}
async function updateAction(action) {
  ['update-install', 'update-postpone', 'update-disable'].forEach((id) => { $(id).disabled = true; });
  try {
    if (action === 'install') toast(t('update.installing'));
    const r = await fetch('api/update', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action }) });
    if (!r.ok) { toast(t('update.error'), true); return; }
    renderUpdate(await r.json());
    if (action === 'postpone') toast(t('update.postponed'));
    if (action === 'disable') toast(t('update.disabled'));
  } catch { toast(t('update.error'), true); } finally {
    ['update-install', 'update-postpone', 'update-disable'].forEach((id) => { $(id).disabled = false; });
  }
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
    if (S.drawer && m.event.session_id === S.drawer.sid) refreshDrawerEvents();
  }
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
  es.addEventListener('open', () => { resync = true; });
}
function setConn(state) {
  S.conn = state;
  const c = $('conn');
  c.className = 'conn ' + (state === 'live' ? 'live' : state === 'down' ? 'down' : '');
  c.querySelector('.label').textContent = t('conn.' + state);
  renderStatus();
}

// ---------- "Ir a la sesión" ----------
function canGo(s) { return S.canFocus && s && !CLOSED.has(s.state) && s.claude_pid > 0; }
async function goToSession(sid) {
  try {
    const r = await fetch('api/sessions/focus', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ session_id: sid }) });
    if (r.ok) { toast(t('focus.ok')); return; }
    let reason = '';
    try { reason = (await r.json()).reason || ''; } catch { /* not JSON */ }
    toast(t('focus.' + (reason || 'error')), true);
  } catch (e) { toast(t('focus.error'), true); }
}
function goButton(s, primary = true) {
  if (!canGo(s)) return null;
  return el('button', { type: 'button', class: 'btn' + (primary ? ' primary' : ''), text: t('focus.button'), title: t('focus.title'), onclick: stop(() => goToSession(s.session_id)) });
}
let toastTimer = 0;
function toast(msg, bad = false) {
  const tt = $('toast');
  tt.textContent = msg;
  tt.className = 'toast' + (bad ? ' bad' : '');
  tt.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { tt.hidden = true; }, bad ? 7000 : 3000);
}

// ---------- backup (Ayuda → Copia de seguridad, only on this PC) ----------
async function backupNow() {
  const b = $('backup-btn');
  b.disabled = true;
  toast(t('maint.working'));
  try {
    const r = await fetch('api/backup', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    if (!r.ok) throw new Error(String(r.status));
    toast(t('maint.ok', { name: (await r.json()).name }));
  } catch (e) {
    toast(t('maint.error'), true);
  } finally {
    b.disabled = false;
  }
}

// ---------- render ----------
let pending = false;
function scheduleRender() {
  if (pending) return;
  pending = true;
  requestAnimationFrame(() => { pending = false; render(); });
}
function render() {
  renderStatus();
  renderAttention();
  renderSessions();
  renderTimeline();
  if (S.drawer) renderDrawerLive();
}

// Sessions and events of a provider hidden in the providers panel are left out of every view;
// they are still received and kept in S.
const shownSession = (s) => !!s && !S.hiddenProv.has(s.provider);
const shownEvent = (e) => !S.hiddenProv.has(e.provider || S.sessions.get(e.session_id)?.provider);
const liveSessions = () => [...S.sessions.values()].filter((s) => shownSession(s) && !CLOSED.has(s.state));

function renderStatus() {
  const box = $('status');
  const live = liveSessions();
  const attn = attentionItems();
  const sts = live.map(sessionStatus);
  const busy = sts.filter((x) => x.kind === 'busy').length;
  const idle = sts.filter((x) => x.kind === 'idle').length;
  let kind, icon, title, sub;
  if (S.conn === 'down') {
    [kind, icon, title, sub] = ['bad', '×', t('summary.down'), t('summary.down_sub')];
  } else if (attn.length) {
    const sessionsNeeding = new Set(attn.map((i) => i.sid)).size;
    [kind, icon] = [attn.some((i) => i.sev === 'bad') && !attn.some((i) => i.kind === 'request') ? 'bad' : 'warn', '!'];
    title = sessionsNeeding === 1 ? t('summary.attention_one') : t('summary.attention_n', { n: sessionsNeeding });
    sub = attentionTitle(attn[0]) + ' · ' + projectName(S.projects.get(S.sessions.get(attn[0].sid)?.project_id));
  } else if (!live.length) {
    [kind, icon, title, sub] = ['', '–', t('summary.none'), t('summary.none_sub')];
  } else {
    [kind, icon, title] = ['ok', '✓', t('summary.ok')];
    sub = [busy ? t('summary.busy', { n: busy }) : null, idle ? t('summary.idle', { n: idle }) : null].filter(Boolean).join(' · ');
  }
  box.className = 'status ' + kind;
  $('status-icon').textContent = icon;
  $('status-title').textContent = title;
  $('status-sub').textContent = sub || '';
  document.title = (attn.length ? `(${attn.length}) ` : '') + 'Agent Huddle';
  setFavicon(attn.length > 0);
}
// Favicon turns orange while something needs attention.
let faviconHot = null;
function setFavicon(hot) {
  if (hot === faviconHot) return;
  faviconHot = hot;
  $('favicon').href = hot ? 'icon-alert.svg' : 'icon.svg';
}

// Everything the user should act on now: pending permissions/questions, sessions closed without
// warning, API errors and tools failing in a loop. Requests first (they block an agent), then by age.
function attentionItems() {
  const items = [];
  for (const q of S.requests.values()) {
    const s = S.sessions.get(q.session_id);
    if (shownSession(s) && !CLOSED.has(s.state)) items.push({ kind: 'request', sev: 'warn', ts: q.created_at, q, sid: q.session_id, aid: q.agent_id });
  }
  for (const s of S.sessions.values()) {
    if (s.state === 'lost' && shownSession(s)) items.push({ kind: 'lost', sev: 'bad', ts: s.ended_at || s.last_event_at, sid: s.session_id, aid: 'main' });
  }
  for (const a of S.agents.values()) {
    const s = S.sessions.get(a.session_id);
    if (!shownSession(s) || CLOSED.has(s.state)) continue;
    if (a.state === 'error') items.push({ kind: 'api', sev: 'bad', ts: a.state_since, a, sid: a.session_id, aid: a.agent_id });
    else if (a.consecutive_failures >= 3 && a.state !== 'finished') items.push({ kind: 'loop', sev: 'bad', ts: a.last_event_at, a, sid: a.session_id, aid: a.agent_id });
  }
  const rank = { request: 0, lost: 1, api: 1, loop: 2 };
  return items.sort((x, y) => rank[x.kind] - rank[y.kind] || x.ts - y.ts);
}
function attentionTitle(i) {
  switch (i.kind) {
    case 'request': return i.q.kind === 'question' ? t('attn.question') : t('attn.permission', { what: toolVerb(i.q.tool_name, 'inf') });
    case 'lost': return t('attn.lost');
    case 'api': return t('attn.api', { err: i.a.error_type || '' });
    case 'loop': return t('attn.loop', { tool: i.a.last_failed_tool, n: i.a.consecutive_failures });
  }
  return '';
}
const ATTN_ICON = { request: '✋', lost: '×', api: '!', loop: '↻' };

function attentionCard(i) {
  const s = S.sessions.get(i.sid);
  const p = S.projects.get(s?.project_id);
  const a = S.agents.get(`${i.sid}|${i.aid}`);
  const where = el('div', { class: 'attn-where' }, el('b', { text: projectName(p) }), ' · ', sessionTitle(s, 80),
    a && a.agent_id !== 'main' ? ' · ' + t('attn.helper', { name: agentName(a) }) : '');
  const body = [];
  let help = '';
  if (i.kind === 'request') {
    const d = i.q.detail || {};
    if (i.q.kind === 'question' && Array.isArray(d.questions)) {
      for (const qq of d.questions) {
        body.push(el('div', { class: 'attn-question', text: qq.question }));
        if (qq.options?.length) body.push(el('ul', { class: 'attn-options' }, qq.options.map((o) => el('li', { text: o }))));
      }
    } else {
      const tg = target(d);
      if (tg) body.push(el('pre', { text: tg }));
      if (d.description && d.description !== tg) body.push(el('div', { class: 'attn-help', text: d.description }));
    }
    help = t('attn.request_help');
  } else {
    help = t('attn.' + i.kind + '_help');
  }
  const time = i.kind === 'request' ? t('attn.waiting', { d: dur(nowNs() - i.ts) }) : ago(i.ts);
  return el('article', { class: 'attn ' + i.sev },
    el('div', { class: 'attn-icon', 'aria-hidden': 'true', text: ATTN_ICON[i.kind] }),
    el('div', { class: 'attn-main' },
      el('div', { class: 'attn-title', text: attentionTitle(i) }),
      where, ...body,
      el('div', { class: 'attn-help', text: help })),
    el('div', { class: 'attn-actions' },
      el('div', { class: 'attn-time', text: time }),
      goButton(s),
      el('button', { type: 'button', class: 'btn', 'data-sid': i.sid, text: t('common.detail'), onclick: () => openDrawer(i.sid, i.aid) })));
}
function renderAttention() {
  const list = attentionItems();
  $('attention-block').hidden = list.length === 0;
  $('attn-count').textContent = list.length || '';
  $('attention').replaceChildren(...list.map(attentionCard));
}

const KIND_ORDER = { attention: 0, bad: 1, busy: 2, idle: 3, closed: 4 };
function renderSessions() {
  const all = [...S.sessions.values()].filter(shownSession);
  const hiddenN = S.sessions.size - all.length;
  const closedN = all.filter((s) => CLOSED.has(s.state) && s.state !== 'lost').length;
  $('show-ended-label').textContent = t('sessions.show_ended', { n: closedN });
  $('show-ended').parentElement.hidden = closedN === 0;
  const shown = all.filter((s) => S.showEnded || !CLOSED.has(s.state) || s.state === 'lost');
  $('session-count').textContent = shown.filter((s) => !CLOSED.has(s.state)).length || '';
  const box = $('sessions');
  const hiddenNote = hiddenN ? el('p', { class: 'hint', text: t(hiddenN === 1 ? 'sessions.hidden_one' : 'sessions.hidden', { n: hiddenN }) }) : null;
  if (!S.sessions.size) { box.replaceChildren(welcome()); return; }
  if (!shown.length) { box.replaceChildren(...[hiddenNote, all.length ? el('div', { class: 'empty', text: t('sessions.none_open') }) : null].filter(Boolean)); return; }
  const byProject = new Map();
  for (const s of shown) {
    if (!byProject.has(s.project_id)) byProject.set(s.project_id, []);
    byProject.get(s.project_id).push({ s, st: sessionStatus(s) });
  }
  const groups = [...byProject.entries()].map(([pid, list]) => {
    list.sort((x, y) => KIND_ORDER[x.st.kind] - KIND_ORDER[y.st.kind] || y.s.last_event_at - x.s.last_event_at);
    return { pid, list, best: KIND_ORDER[list[0].st.kind], last: Math.max(...list.map((x) => x.s.last_event_at)) };
  }).sort((a, b) => a.best - b.best || b.last - a.last);
  box.replaceChildren(...[hiddenNote].filter(Boolean), ...groups.map(({ pid, list }) => {
    const p = S.projects.get(pid);
    return el('section', { class: 'project' },
      el('div', { class: 'project-head' },
        el('h3', { class: 'project-name', text: projectName(p) }),
        el('span', { class: 'project-path', text: p?.root || '', title: p?.root || '' })),
      el('div', { class: 'cards' }, list.map(({ s, st }) => sessionCard(s, st))));
  }));
}
function sessionCard(s, st) {
  const agents = sessionAgents(s.session_id);
  const main = mainAgent(s.session_id);
  const helpers = agents.filter((a) => a.agent_id !== 'main' && !['finished', 'ended'].includes(a.state));
  const tools = agents.reduce((n, a) => n + a.tool_count, 0);
  const errors = agents.reduce((n, a) => n + a.error_count, 0);
  const chips = [providerBadge(s.provider)];
  if (s.branch) chips.push(el('span', { class: 'chip', title: t('chip.branch'), text: '⎇ ' + s.branch }));
  if (s.is_worktree) chips.push(el('span', { class: 'chip', title: t('chip.worktree_hint'), text: t('chip.worktree') }));
  for (const a of agents) if (a.consecutive_failures >= 3 && !CLOSED.has(s.state)) chips.push(el('span', { class: 'chip bad', text: t('chip.failing', { tool: a.last_failed_tool, n: a.consecutive_failures }) }));
  return el('article', { class: 'card k-' + st.kind, 'data-sid': s.session_id, onclick: () => openDrawer(s.session_id, 'main'), 'aria-label': `${st.label}: ${sessionTitle(s)}` },
    el('div', { class: 'card-top' }, pill(st), el('span', { class: 'card-time', title: t('card.last_event'), text: ago(s.last_event_at) })),
    el('div', { class: 'card-title', text: sessionTitle(s), title: s.title || '' }),
    el('div', { class: 'chips' }, chips),
    nowBox(s),
    helpers.length ? el('div', { class: 'helpers' },
      el('span', { class: 'helpers-title', text: t('card.helpers', { n: helpers.length }) }),
      helpers.slice(0, 3).map((a) => el('div', { class: 'helper' },
        el('span', { class: 'helper-name', text: agentName(a) }),
        el('span', { class: 'helper-what', text: a.state === 'tool' ? `${toolVerb(a.current_tool)} ${target(a.current_detail)}`.trim() : (a.description || t('state.' + a.state)) }))),
      helpers.length > 3 ? el('span', { class: 'sub', text: t('card.more_helpers', { n: helpers.length - 3 }) }) : null) : null,
    el('div', { class: 'card-foot' },
      el('span', { class: 'stats' }, t(tools === 1 ? 'card.actions_one' : 'card.actions', { n: tools }), errors ? el('span', { class: 'bad', text: ' · ' + t(errors === 1 ? 'card.errors_one' : 'card.errors', { n: errors }) }) : null,
        main && s.started_at ? ' · ' + t('card.open_for', { d: dur(nowNs() - s.started_at) }) : null),
      goButton(s, st.kind === 'attention' || st.kind === 'bad'),
      el('button', { type: 'button', class: 'btn ghost small', text: t('common.detail'), onclick: stop(() => openDrawer(s.session_id, 'main')) })));
}
function welcome() {
  return el('div', { class: 'welcome' },
    el('h3', { text: t('welcome.title') }),
    el('p', { class: 'hint', text: t('welcome.text') }),
    el('ol', {},
      el('li', {}, el('b', { text: t('welcome.step1') }), ' ', t('welcome.step1_hint')),
      el('li', {}, el('b', { text: t('welcome.step2') }), ' ', t('welcome.step2_hint')),
      el('li', {}, el('b', { text: t('welcome.step3') }), ' ', t('welcome.step3_hint'))));
}

// ---------- activity panel ----------
function legacyType(e) {
  return ({ PostToolUseFailure: 'tool.failed', StopFailure: 'turn.failed', PermissionDenied: 'permission.denied', PermissionRequest: 'permission.requested' })[e.event] || 'unknown';
}
function summary(e) {
  const d = e.detail || {};
  const tg = target(d);
  switch (e.event_type || legacyType(e)) {
    case 'session.started': return t('ev.session.started');
    case 'session.ended': return t('ev.session.ended');
    case 'turn.started': return d.system_turn ? t('ev.system_turn', { text: d.task_summary || d.task_status || '' }) : t('ev.prompt', { text: d.prompt || '' });
    case 'turn.completed': return t('ev.turn.completed', { text: d.last_message || '' });
    case 'turn.failed': return t('ev.turn.failed', { error: d.error || '' });
    case 'turn.interrupted': return t('ev.turn.interrupted');
    case 'tool.started': return `${toolVerb(e.tool_name)}${tg ? ': ' + tg : ''}`;
    case 'tool.completed': return `${toolVerb(e.tool_name, 'done')}${tg ? ': ' + tg : ''}`;
    case 'tool.failed': return t('ev.fail', { tool: e.tool_name, error: d.error || '' });
    case 'permission.requested': return t('ev.permission.requested', { what: toolVerb(e.tool_name, 'inf'), target: tg });
    case 'permission.denied': return t('ev.permission.denied', { tool: e.tool_name });
    case 'notification': return t('ev.notification', { text: d.message || d.notification_type || '' });
    case 'agent.started': return t('ev.agent.started', { type: e.agent_type || '' });
    case 'agent.stopped': return t('ev.agent.stopped', { text: d.last_message || '' });
    case 'agent.idle': return t('ev.agent.idle', { name: d.teammate_name || '' });
    case 'task.created': return t('ev.task.created', { text: d.task_subject || '' });
    case 'task.completed': return t('ev.task.completed', { text: d.task_subject || '' });
    case 'context.compacting': return t('ev.context.compacting');
    case 'context.compacted': return t('ev.context.compacted');
    case 'workspace.changed': return t('ev.workspace.changed');
    default: return t('ev.other', { name: e.event });
  }
}
const EV_ICON = { 'tool.started': '▸', 'tool.completed': '✓', 'tool.failed': '✕', 'turn.failed': '✕', 'permission.denied': '✕',
  'permission.requested': '✋', 'turn.started': '›', 'turn.completed': '■', 'session.started': '●', 'session.ended': '○',
  'agent.started': '↳', 'agent.stopped': '↲' };
function timelineItem(e, showWho = true) {
  const a = S.agents.get(akey(e));
  const s = S.sessions.get(e.session_id);
  const type = e.event_type || legacyType(e);
  const cls = 'tl' + (ERROR_TYPES.has(type) ? ' fail' : type === 'permission.requested' ? ' perm' : type === 'tool.completed' ? ' ok' : '');
  const txt = summary(e);
  return el('li', { class: cls, onclick: () => openDrawer(e.session_id, e.agent_id) },
    el('span', { class: 'tl-icon', 'aria-hidden': 'true', text: EV_ICON[type] || '·' }),
    el('span', { class: 'tl-txt', text: txt, title: txt }),
    el('span', { class: 'tl-t', text: clock(e.hook_ts), title: new Date(e.hook_ts / 1e6).toLocaleString('es') }),
    showWho ? el('span', { class: 'tl-who' }, `${projectName(S.projects.get(s?.project_id))} · ${agentName(a)} · ${sessionTitle(s, 40)}`,
      e.origin !== 'live' ? el('span', { class: 'origin', title: t('origin.' + e.origin + '.hint'), text: t('origin.' + e.origin) }) : null) : null);
}
function renderTimeline() {
  if ($('activity').hidden) return;
  const box = $('timeline');
  if (S.feed === 'errors') {
    const items = S.errors.filter((e) => shownEvent(e) && ERROR_TYPES.has(e.event_type || legacyType(e))).map((e) => timelineItem(e));
    for (const r of S.rejects) {
      items.push(el('li', { class: 'tl fail' }, el('span', { class: 'tl-icon', text: '!' }),
        el('span', { class: 'tl-txt', text: t('alerts.rejects', { n: r.count, provider: providerInfo(r.provider).name, reason: t('reject.' + r.reason), detail: r.detail }) })));
    }
    box.replaceChildren(...(items.length ? items : [el('li', { class: 'empty', text: t('activity.no_errors') })]));
    return;
  }
  const list = S.recent.filter(shownEvent).slice(0, 200);
  box.replaceChildren(...(list.length ? list.map((e) => timelineItem(e)) : [el('li', { class: 'empty', text: t('activity.empty') })]));
}
function setActivity(open) {
  $('activity').hidden = !open;
  $('layout').classList.toggle('with-activity', open);
  $('activity-btn').setAttribute('aria-expanded', String(open));
  try { localStorage.setItem('huddle.activity', open ? '1' : '0'); } catch { /* storage unavailable */ }
  if (open) renderTimeline();
}

// ---------- modal panels ----------
// The session drawer and the providers panel are modal dialogs, one at a time: Tab stays inside
// the open one, and closing it returns the focus to what opened it (the card or button may have
// been redrawn meanwhile: then it is found again by session id).
let modal = null; // {id, backdrop, opener: {el, sid}}
function modalFocusables(box) {
  return [...box.querySelectorAll('a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])')]
    .filter((n) => n.getClientRects().length > 0);
}
function trapFocus(e) {
  if (e.key !== 'Tab' || !modal) return;
  const box = $(modal.id);
  const f = modalFocusables(box); // computed now: the panels re-render with live data
  if (!f.length) { e.preventDefault(); return; }
  const first = f[0], last = f[f.length - 1], cur = document.activeElement;
  if (!box.contains(cur)) { e.preventDefault(); first.focus(); }
  else if (e.shiftKey && cur === first) { e.preventDefault(); last.focus(); }
  else if (!e.shiftKey && cur === last) { e.preventDefault(); first.focus(); }
}
function restoreFocus(o) {
  let target = o?.el?.isConnected ? o.el : null;
  if (!target && o?.sid) target = document.querySelector(`[data-sid="${CSS.escape(o.sid)}"]`);
  if (!target) { target = $('main'); target.tabIndex = -1; }
  target.focus();
}
function openModal(id, backdrop, sid) {
  if (!modal) modal = { id, backdrop, opener: { el: document.activeElement, sid } };
  $(id).hidden = false;
  $(backdrop).hidden = false;
}
function closeModal() {
  const m = modal;
  modal = null;
  $(m.id).hidden = true;
  $(m.backdrop).hidden = true;
  restoreFocus(m.opener);
}

// ---------- session detail ----------
function openDrawer(sid, aid = 'main') {
  if (!S.sessions.has(sid)) return;
  if (!S.agents.has(`${sid}|${aid}`)) aid = mainAgent(sid) ? 'main' : (sessionAgents(sid)[0]?.agent_id || 'main');
  closeProviders();
  S.drawer = { sid, aid };
  openModal('drawer', 'drawer-backdrop', sid);
  renderDrawer();
  refreshDrawerEvents();
  $('drawer-close').focus();
}
function closeDrawer() {
  if (!S.drawer) return;
  S.drawer = null;
  closeModal();
}
// Parts of the drawer that change with live data (the rest, like the label form, is not redrawn
// so typing is not interrupted).
function renderDrawerLive() {
  const s = S.sessions.get(S.drawer.sid);
  if (!s) return;
  const st = sessionStatus(s);
  $('drawer-title').replaceChildren(providerBadge(s.provider), el('span', { text: sessionTitle(s, 70) }));
  const live = $('drawer-live');
  if (!live) return;
  const agents = sessionAgents(s.session_id).sort((a, b) => (a.agent_id === 'main' ? -1 : b.agent_id === 'main' ? 1 : a.started_at - b.started_at));
  live.replaceChildren(
    el('div', { class: 'drawer-actions' }, pill(st), el('span', { class: 'meta', text: t('detail.since_last', { d: ago(s.last_event_at) }) }), el('span', { class: 'spacer' }), goButton(s)),
    nowBox(s),
    el('section', {}, el('h3', { text: t('detail.agents', { n: agents.length }) }),
      el('div', { class: 'agent-list' }, agents.map((a) => el('div', { class: 'agent-row' + (a.agent_id === S.drawer.aid ? ' sel' : ''), onclick: () => { S.drawer.aid = a.agent_id; renderDrawer(); refreshDrawerEvents(); } },
        el('span', { class: 'pill k-' + agentKind(a), text: t('state.' + a.state) }),
        el('span', {}, el('b', { text: agentName(a) }), a.role ? el('span', { class: 'tag', text: ' ' + a.role }) : null),
        el('span', { class: 'sub', text: a.description || (a.agent_id === 'main' ? t('detail.main_hint') : '') }))))));
}
function agentKind(a) {
  if (a.state === 'waiting_permission' || a.state === 'waiting_input') return 'attention';
  if (a.state === 'error' || a.state === 'lost') return 'bad';
  if (RUN.has(a.state)) return 'busy';
  if (a.state === 'idle') return 'idle';
  return 'closed';
}
function renderDrawer() {
  const { sid, aid } = S.drawer;
  const s = S.sessions.get(sid);
  const a = S.agents.get(`${sid}|${aid}`);
  const p = S.projects.get(s?.project_id);
  const kv = (k, v, mono) => [el('dt', { text: t(k) }), el('dd', { class: mono ? 'mono' : '', text: v || t('common.none') })];
  const sections = [el('div', { id: 'drawer-live', class: 'drawer-body-live' })];
  if (a) {
    const alias = el('input', { type: 'text', value: a.alias || '', maxlength: 60, placeholder: agentName({ ...a, alias: '' }) });
    const role = el('input', { type: 'text', value: a.role || '', maxlength: 60 });
    const saved = el('span', { class: 'meta' });
    const save = el('button', { class: 'btn', type: 'button', text: t('common.save'), onclick: async () => {
      const r = await fetch('api/agents/label', { method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ session_id: a.session_id, agent_id: a.agent_id, alias: alias.value, role: role.value }) });
      saved.textContent = r.ok ? t('common.saved') : 'error ' + r.status;
    } });
    sections.push(
      a.last_message ? el('section', {}, el('h3', { text: t('detail.last_message', { name: agentName(a) }) }), el('div', { class: 'msg', text: a.last_message })) : null,
      el('section', {}, el('h3', { text: t('detail.events', { name: agentName(a) }) }), el('ol', { class: 'timeline', id: 'drawer-events' })),
      el('section', {}, el('h3', { text: t('detail.labels') }), el('p', { class: 'hint', text: t('detail.labels_hint') }),
        el('div', { class: 'form-row' }, el('label', {}, t('detail.alias'), alias), el('label', {}, t('detail.role'), role), save, saved)));
  }
  const parent = a?.parent_agent_id ? S.agents.get(`${sid}|${a.parent_agent_id}`) : null;
  sections.push(el('details', { class: 'more' }, el('summary', { text: t('detail.technical') }),
    el('dl', { class: 'kv' },
      kv('detail.project', p ? `${projectName(p)} (${p.root})` : ''),
      kv('detail.cwd', s?.cwd, true),
      kv('detail.branch', s?.branch ? `${s.branch}${s.is_worktree ? ' · ' + t('chip.worktree') : ''}` : ''),
      kv('detail.mode', s?.permission_mode),
      a ? kv('detail.parent', parent ? `${agentName(parent)} — ${t('prov.' + (a.parent_provenance || (a.parent_confirmed ? 'confirmed' : 'inferred')))}` : '') : null,
      a ? kv('detail.counts_label', t('detail.counts', { tools: a.tool_count, errors: a.error_count })) : null,
      kv('detail.session_id', s?.session_id, true),
      a ? kv('detail.agent_id', a.agent_id, true) : null,
      kv('detail.pid', s?.claude_pid ? String(s.claude_pid) : '', true),
      kv('detail.transcript', a?.transcript_path || s?.transcript_path, true)),
    providerSection(s)));
  $('drawer-body').replaceChildren(...sections.filter(Boolean));
  renderDrawerLive();
}
// Capabilities a provider declares, as the adapter states them: state, note and where it was
// verified. Control functions are shown as disabled while this build keeps them off.
function capabilityList(p) {
  const caps = p.capabilities || {};
  const keys = S.capKeys || Object.keys(caps);
  const row = (k) => {
    const c = caps[k] || { state: 'unavailable', note: '' };
    const off = k.startsWith('control.') && !S.controlEnabled;
    return el('li', { class: 'cap' },
      el('span', { class: 'cap-state c-' + (off ? 'unavailable' : c.state), text: off ? t('cap.disabled') : t('cap.state.' + c.state) }),
      el('span', { text: t('cap.' + k) }),
      c.note ? el('div', { class: 'sub cap-note', text: c.note, title: c.note }) : null);
  };
  return el('ul', { class: 'caps' }, keys.map(row));
}
function providerSection(s) {
  if (!s) return null;
  const p = providerInfo(s.provider);
  return el('section', {}, el('h3', {}, providerBadge(s.provider), t('detail.provider', { name: p.name })),
    s.identity === 'legacy' ? el('div', { class: 'note', text: t('identity.legacy.hint') }) : null,
    capabilityList(p));
}
async function refreshDrawerEvents() {
  if (!S.drawer) return;
  const { sid, aid } = S.drawer;
  const r = await fetch(`api/events?session=${encodeURIComponent(sid)}&agent=${encodeURIComponent(aid)}&limit=300`, { cache: 'no-store' });
  if (!r.ok) return;
  const rows = await r.json();
  const box = document.getElementById('drawer-events');
  if (box) box.replaceChildren(...(rows.length ? rows.map((e) => timelineItem(e, false)) : [el('li', { class: 'empty', text: t('activity.empty') })]));
}

// ---------- chrome ----------
const THEMES = ['dark', 'light', 'auto'];
function applyTheme(th) {
  document.documentElement.dataset.theme = th;
  const b = $('theme-btn');
  b.textContent = { dark: '☾', light: '☀', auto: '◐' }[th];
  b.title = t('theme.' + th);
  b.setAttribute('aria-label', t('theme.' + th));
  try { localStorage.setItem('huddle.theme', th); } catch { /* storage unavailable */ }
}
function renderHelp() {
  const ex = (kind, key) => el('li', {}, el('span', {}, el('span', { class: 'pill k-' + kind, text: t(key) })), t(key + '_hint'));
  $('help-legend').replaceChildren(
    ex('attention', 'status.permission'), ex('bad', 'status.loop'), ex('busy', 'status.working'),
    ex('idle', 'status.idle'), ex('closed', 'status.ended'));
}

// UI language: a saved choice (localStorage "huddle.lang"), else the browser language. English
// for "en*", Spanish for everything else (the original language of the UI).
const LANGS = ['es', 'en'];
function pickLang() {
  try {
    const saved = localStorage.getItem('huddle.lang');
    if (LANGS.includes(saved)) return saved;
  } catch { /* storage unavailable */ }
  const nav = String((navigator.languages && navigator.languages[0]) || navigator.language || '').toLowerCase();
  return nav.startsWith('en') ? 'en' : 'es';
}
// Visible attributes come from data-i18n-<attr>="key" (for example data-i18n-aria-label).
const I18N_ATTRS = ['aria-label', 'title', 'alt', 'placeholder', 'content'];
function applyI18n() {
  document.querySelectorAll('[data-i18n]').forEach((n) => { n.textContent = t(n.dataset.i18n); });
  for (const a of I18N_ATTRS) document.querySelectorAll(`[data-i18n-${a}]`).forEach((n) => n.setAttribute(a, t(n.getAttribute(`data-i18n-${a}`))));
}

// Hooks: warn when Claude Code will not send events (hooks missing, incomplete or disabled).
async function loadHooks() {
  try {
    const r = await fetch('api/hooks', { cache: 'no-store' });
    if (r.ok) S.hooks = await r.json();
  } catch { /* offline */ }
  renderHooks();
}
function renderHooks() {
  const h = S.hooks;
  let msg = '';
  if (h?.disabled) msg = t('hooks.disabled');
  else if (h?.state === 'missing') msg = t('hooks.missing');
  else if (h?.state === 'partial') msg = t('hooks.partial', { list: (h.missing || []).join(', ') });
  else if (h?.state === 'unknown') msg = t('hooks.unknown');
  let b = $('hooks-banner');
  if (!msg) { if (b) b.hidden = true; return; }
  if (!b) {
    b = el('div', { id: 'hooks-banner', class: 'banner warn', role: 'alert' });
    $('main').prepend(b);
  }
  b.textContent = msg;
  b.hidden = false;
}

// Providers panel: only the providers registered in this build (api/providers), their
// connection state, the capabilities each adapter declares and "Mostrar en el panel". Hiding a
// provider is a display preference saved in config.json: its events are still received and stored.
// api/hooks reads Claude Code's settings.json, so the hooks state applies to that provider only.
const HOOKS_PROVIDER = 'claude-code';
function lastEventOf(id) {
  let m = 0;
  for (const s of S.sessions.values()) if (s.provider === id && s.last_event_at > m) m = s.last_event_at;
  return m;
}
function hooksLine(h) {
  if (!h) return t('providers.hooks.unknown');
  if (h.disabled) return t('providers.hooks.disabled');
  if (h.state === 'partial') return t('providers.hooks.partial', { list: (h.missing || []).join(', ') });
  return t('providers.hooks.' + (['ok', 'missing'].includes(h.state) ? h.state : 'unknown'));
}
async function setProviderShown(id, show, box) {
  if (!S.ui) await loadUI();
  const next = new Set(S.hiddenProv);
  if (show) next.delete(id); else next.add(id);
  const body = { order: S.ui?.order || [], hidden: S.ui?.hidden || [], hidden_providers: [...next] };
  try {
    const r = await fetch('api/ui', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error('api/ui ' + r.status);
    setUI(await r.json());
    toast(t('common.saved'));
  } catch {
    box.checked = !show;
    toast(t('providers.save_error'), true);
  }
  render();
}
function providerCard(p) {
  const last = lastEventOf(p.id);
  const kv = (k, v) => [el('dt', { text: t(k) }), el('dd', { text: v })];
  const show = el('input', { type: 'checkbox', checked: !S.hiddenProv.has(p.id), onchange: (e) => setProviderShown(p.id, e.target.checked, e.target) });
  const sources = [...new Set(Object.values(p.capabilities || {}).map((c) => c.source).filter(Boolean))];
  let install = null;
  if (p.id === HOOKS_PROVIDER) {
    const how = el('div', { class: 'install-how', hidden: true },
      el('p', { class: 'hint', text: t('providers.install_hint') }),
      el('pre', { text: 'huddle install-hooks' }));
    const btn = el('button', { type: 'button', class: 'btn small', 'aria-expanded': 'false', text: t('providers.install_button'), onclick: () => {
      how.hidden = !how.hidden;
      btn.setAttribute('aria-expanded', String(!how.hidden));
    } });
    install = el('div', {}, btn, how);
  }
  return el('section', { class: 'provider' },
    el('h3', {}, providerBadge(p.id), p.name),
    el('dl', { class: 'kv' },
      kv('providers.status', t('providers.status.' + p.status)),
      p.tested_versions?.length ? kv('providers.tested', p.tested_versions.join(', ')) : null,
      p.id === HOOKS_PROVIDER ? kv('providers.hooks', hooksLine(S.hooks)) : null,
      kv('providers.last_event', last ? ago(last) : t('providers.no_events'))),
    el('label', { class: 'check' }, show, ' ', t('providers.show')),
    el('p', { class: 'hint', text: t('providers.show_hint') }),
    install,
    el('details', { class: 'more' }, el('summary', { text: t('providers.capabilities') }),
      capabilityList(p),
      sources.length ? el('p', { class: 'hint', text: t('providers.verified', { source: sources.join(' · ') }) }) : null,
      S.controlEnabled ? null : el('p', { class: 'hint', text: t('providers.control_off') })));
}
function renderProviders() {
  const list = [...S.providers.values()];
  $('providers-list').replaceChildren(...(list.length ? list.map(providerCard) : [el('p', { class: 'empty', text: t('providers.none') })]));
}
async function openProviders() {
  if (modal?.id === 'providers') return;
  closeDrawer();
  await Promise.all([loadHooks(), loadUI()]);
  if (modal) return; // something else opened meanwhile
  renderProviders();
  openModal('providers', 'providers-backdrop');
  $('providers-close').focus();
}
function closeProviders() {
  if (modal?.id !== 'providers') return;
  closeModal();
  // The tray opens this panel with #providers: clear it so the next click works again.
  if (location.hash === '#providers') history.replaceState(null, '', location.pathname + location.search);
}

// Phone access (only on this PC, when Huddle runs with --lan): the access code, linked devices
// and a way to disconnect one or change the code. The server refuses these calls from the LAN.
async function lanCall(method, path, body) {
  const r = await fetch(path, method === 'GET' ? { cache: 'no-store' }
    : { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
  if (!r.ok) throw new Error(path + ' ' + r.status);
  return r.json();
}
async function loadLAN() {
  try { S.lan = await lanCall('GET', 'api/lan'); } catch { S.lan = null; }
  if (!S.lan?.enabled) return;
  if (!$('lan-btn')) {
    const b = el('button', { class: 'btn ghost', id: 'lan-btn', type: 'button', text: t('lan.button'), onclick: openLAN });
    $('help-btn').before(b);
  }
}
function renderLAN() {
  const d = $('lan-dialog');
  if (!d || !S.lan) return;
  const devs = S.lan.devices || [];
  const rows = devs.length ? devs.map((v) => el('li', { class: 'lan-dev' },
    el('span', { text: t('lan.device', { agent: v.agent || t('lan.unknown_device'), ip: v.ip, d: ago(v.created * 1e9) }) }),
    el('button', { type: 'button', class: 'btn ghost small', text: t('lan.revoke'), onclick: () => revokeLAN(v.id) })))
    : [el('li', { class: 'empty', text: t('lan.none') })];
  d.querySelector('.lan-body').replaceChildren(
    el('p', {}, t('lan.code_label'), ' ', el('strong', { class: 'lan-code', text: S.lan.code })),
    el('p', { class: 'hint', text: t('lan.rotate_hint') }),
    el('div', {}, el('button', { type: 'button', class: 'btn', text: t('lan.rotate'), onclick: rotateLAN })),
    el('h3', { text: t('lan.devices', { n: devs.length }) }),
    el('ul', { class: 'lan-devs' }, rows));
}
async function openLAN() {
  let d = $('lan-dialog');
  if (!d) {
    d = el('dialog', { id: 'lan-dialog', class: 'help', 'aria-labelledby': 'lan-title' },
      el('form', { method: 'dialog' },
        el('h2', { id: 'lan-title', text: t('lan.title') }),
        el('div', { class: 'lan-body' }),
        el('div', { class: 'dialog-actions' }, el('button', { class: 'btn primary', value: 'ok', text: t('common.close') }))));
    document.body.append(d);
  }
  await loadLAN();
  renderLAN();
  d.showModal();
}
async function rotateLAN() {
  try {
    const r = await lanCall('POST', 'api/lan/rotate');
    S.lan.code = r.code;
    renderLAN();
    toast(t('lan.rotated', { code: r.code }));
  } catch { toast(t('lan.error'), true); }
}
async function revokeLAN(id) {
  try {
    await lanCall('POST', 'api/lan/revoke', { id });
    await loadLAN();
    renderLAN();
    toast(t('lan.revoked'));
  } catch { toast(t('lan.error'), true); }
}

async function init() {
  const lang = pickLang();
  try { dict = await (await fetch(`i18n/${lang}.json`)).json(); } catch { dict = await (await fetch('i18n/es.json')).json(); }
  document.documentElement.lang = lang;
  applyI18n();
  document.addEventListener('keydown', trapFocus);

  let th = 'dark';
  try { th = localStorage.getItem('huddle.theme') || 'dark'; } catch { /* default */ }
  applyTheme(THEMES.includes(th) ? th : 'dark');
  $('theme-btn').addEventListener('click', () => applyTheme(THEMES[(THEMES.indexOf(document.documentElement.dataset.theme) + 1) % 3]));
  $('help-btn').addEventListener('click', () => { renderHelp(); $('maint').hidden = !S.local; $('help').showModal(); });
  $('backup-btn').addEventListener('click', backupNow);
  $('show-ended').addEventListener('change', (e) => { S.showEnded = e.target.checked; render(); });
  $('activity-btn').addEventListener('click', () => setActivity($('activity').hidden));
  $('activity-close').addEventListener('click', () => setActivity(false));
  document.querySelectorAll('[data-feed]').forEach((b) => b.addEventListener('click', () => {
    S.feed = b.dataset.feed;
    document.querySelectorAll('[data-feed]').forEach((x) => x.classList.toggle('active', x === b));
    renderTimeline();
  }));
  $('drawer-close').addEventListener('click', closeDrawer);
  $('drawer-backdrop').addEventListener('click', closeDrawer);
  $('providers-btn').addEventListener('click', openProviders);
  $('providers-close').addEventListener('click', closeProviders);
  $('providers-backdrop').addEventListener('click', closeProviders);
  window.addEventListener('hashchange', () => { if (location.hash === '#providers') openProviders(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') { closeDrawer(); closeProviders(); } });
  let act = window.innerWidth > 1100 ? '1' : '0';
  try { act = localStorage.getItem('huddle.activity') ?? act; } catch { /* default */ }
  setActivity(act === '1');

  $('update-install').addEventListener('click', () => updateAction('install'));
  $('update-postpone').addEventListener('click', () => updateAction('postpone'));
  $('update-disable').addEventListener('click', () => updateAction('disable'));

  await Promise.all([loadProviders().catch(console.error), loadHealth(), loadDiagnostics(), loadHooks(), loadLAN(), loadUI(), loadUpdate()]);
  try { await loadSnapshot(); } catch (e) { console.error(e); }
  connect();
  if (location.hash === '#providers') openProviders();
  setInterval(() => { if (!document.hidden) scheduleRender(); }, 1000);
  setInterval(async () => { if (!document.hidden) { await Promise.all([loadDiagnostics(), loadUpdate()]); scheduleRender(); } }, 30000);
  setInterval(() => { if (!document.hidden) loadHooks(); }, 60000);
}

init();
