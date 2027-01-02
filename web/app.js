// Agent Huddle UI — vanilla JS, no build step. All text from agents is inserted with textContent.
//
// Layout: a sidebar and screens chosen with hash routes (see "router"): Inicio (the round table,
// see ronda.js, and "Te necesitan"), Sesiones (a list; on a wide screen the detail is beside it),
// the detail of one session, Actividad ("Qué pasó recién"), Tareas and Ajustes.

import { parseIds, withId, withoutId, noticeKey, keepCurrent, splitNotices } from './dismiss.js';
import { seatPlan, seatAngles, labelAbove, figure, head } from './ronda.js';
import { plain, isEnvelope } from './text.js';
import { syncer, follow } from './live.js';
import { createDemo } from './demo.js';

const S = {
  cmd: 'huddle', // how to run it from a terminal; api/providers says it
  projects: new Map(), sessions: new Map(), agents: new Map(), requests: new Map(),
  recent: [], errors: [], skewMs: 0, loaded: false,
  providers: new Map(), capKeys: null, rejects: [],
  sfilter: 'working', feed: 'all', conn: 'connecting',
  route: null,       // {name, sid, aid, section} (see parseRoute)
  detail: null,      // {sid, aid, built}: the session shown on the detail screen
  pair: null,        // phone pairing QR on Ajustes → Celular (see requestPair)
  canFocus: false,   // "Ir a la sesión" works here (Windows, on this PC)
  controlEnabled: false,
  ui: null, hiddenProv: new Set(), // providers hidden from the panel (display only: still stored)
  hiddenSess: new Set(), dismissed: new Set(), // chosen on this device (see dismiss.js)
  local: false,      // this PC (not a phone on the LAN): PC-only actions such as the backup
};
// ./?demo shows example sessions (see demo.js). It is a page of its own: it never reads the real
// sessions, and nothing done in it is sent to the server or saved.
const DEMO = new URLSearchParams(location.search).has('demo');
const DEMO_STEP_MS = 3500;
let demo = null;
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
  return short(s.alias || (isEnvelope(s.title) ? t('session.relayed') : s.title) || t('session.untitled'), n);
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
  run_shell_command: 'cmd', powershell: 'cmd', bash: 'cmd',
  read_file: 'read', read_many_files: 'read', view: 'read',
  write_file: 'edit', replace: 'edit', create: 'edit', edit: 'edit',
  list_directory: 'search', glob: 'search', grep: 'search', grep_search: 'search', search_file_content: 'search',
  google_web_search: 'web', web_fetch: 'web', web_search: 'web',
  task: 'delegate', invoke_agent: 'delegate', write_todos: 'todo',
  apply_patch: 'edit', view_image: 'read', spawn_agent: 'spawn',
  TodoWrite: 'todo', TaskCreate: 'todo', TaskUpdate: 'todo',
};
function toolVerb(tool, form = 'doing') {
  const k = TOOL_VERB[tool] || (tool?.startsWith('mcp_') ? 'mcp' : '');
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
// nowText says in a few words what a session is up to.
function nowText(s, st) {
  if (st.kind !== 'busy') return st.label;
  const a = sessionAgents(s.session_id).filter((x) => x.state === 'tool').sort((x, y) => y.state_since - x.state_since)[0];
  return a ? toolVerb(a.current_tool) : st.label;
}
const MOOD = { attention: 'hand', bad: 'stuck', busy: 'busy' };
function pill(st, extra = '') { return el('span', { class: `pill k-${st.kind} ${extra}`, text: st.label }); }

// "Ahora" box: what the session is doing right now, in words, plus the concrete target.
function nowBox(s) {
  const agents = sessionAgents(s.session_id);
  const main = mainAgent(s.session_id);
  const box = el('div', { class: 'now k-' + sessionStatus(s).kind });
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
    box.append(el('span', { class: 'now-text', text: main.error_type === 'rate_limit' ? t('now.limit') : t('now.api_error', { err: main.error_type || '' }) }));
  } else {
    label(s.state === 'ended' ? 'now.label.last' : 'now.label.done');
    const msg = plain(main?.last_message);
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
  if (d.command) S.cmd = d.command;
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
  S.update = st;
  const show = st && st.state === 'available';
  $('update-banner').hidden = !show;
  if (show) $('update-title').textContent = t('update.title').replace('{version}', st.version);
  renderUpdatesSection();
}
// Ajustes → Actualizaciones: installed version, state and the same actions as the banner.
function renderUpdatesSection() {
  const box = $('updates-body');
  if (!box || settingsKind() !== 'updates') return;
  const st = S.update;
  // Polled every 30 s: redraw only on a change, so a focused button is not replaced.
  const sig = JSON.stringify(st || null);
  if (box.dataset.sig === sig && box.childElementCount) return;
  box.dataset.sig = sig;
  if (!st || st.state === 'unsupported') { box.replaceChildren(el('p', { class: 'hint', text: t('updates.unsupported') })); return; }
  const btn = (action, key, cls = 'btn') => el('button', { type: 'button', class: cls, 'data-update-action': action, text: t(key), onclick: () => updateAction(action) });
  const actions = [];
  if (st.state === 'available') actions.push(btn('install', 'update.install', 'btn primary'), btn('postpone', 'update.postpone'));
  if (st.state === 'disabled') actions.push(btn('enable', 'updates.enable'));
  else if (st.state !== 'installing') actions.push(btn('disable', 'update.disable', 'btn ghost'));
  box.replaceChildren(...[
    st.current ? el('p', { text: t('updates.current', { version: st.current }) }) : null,
    el('p', { class: 'hint', text: t('updates.state.' + st.state, { version: st.version || '' }) }),
    actions.length ? el('div', { class: 'row-actions' }, actions) : null].filter(Boolean));
}
async function updateAction(action) {
  const buttons = () => document.querySelectorAll('[data-update-action]');
  buttons().forEach((b) => { b.disabled = true; });
  try {
    if (action === 'install') toast(t('update.installing'));
    const r = await fetch('api/update', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action }) });
    if (!r.ok) { toast(t('update.error'), true); return; }
    renderUpdate(await r.json());
    if (action === 'postpone') toast(t('update.postponed'));
    if (action === 'disable') toast(t('update.disabled'));
    if (action === 'enable') toast(t('update.enabled'));
  } catch { toast(t('update.error'), true); } finally {
    buttons().forEach((b) => { b.disabled = false; });
  }
}
const sync = syncer({
  async fetchSnapshot() {
    const r = await fetch('api/snapshot', { cache: 'no-store' });
    if (r.status === 401) { location.href = 'login'; return null; }
    if (!r.ok) throw new Error('snapshot ' + r.status);
    return r.json();
  },
  replace: replaceAll,
  apply: applyUpdate,
});
async function loadSnapshot() {
  await sync.load();
  refreshDetailEvents().catch(console.error);
}
function replaceAll(snap) {
  S.skewMs = snap.now / 1e6 - Date.now();
  S.projects = new Map(snap.projects.map((p) => [p.project_id, p]));
  S.sessions = new Map(snap.sessions.map((s) => [s.session_id, s]));
  S.agents = new Map(snap.agents.map((a) => [akey(a), a]));
  S.requests = new Map(snap.requests.map((q) => [q.id, q]));
  S.recent = snap.recent;
  S.errors = snap.errors;
  S.loaded = true;
  forgetEndedNotices();
  render();
}
function applyUpdate(m) {
  if (m.tasks) { loadTasks(); return; }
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
    if (S.detail && m.event.session_id === S.detail.sid) refreshDetailEvents();
  }
  forgetEndedNotices();
  scheduleRender();
}
const connect = () => follow({
  open: () => new EventSource('api/stream'),
  onState: setConn,
  onUpdate: sync.update,
  resync: () => Promise.all([loadSnapshot(), loadTasks()]),
  probe: loadSnapshot,
});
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
  if (DEMO) { demo.answer(sid).forEach(applyUpdate); toast(t('demo.go')); return; }
  try {
    const r = await fetch('api/sessions/focus', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ session_id: sid }) });
    let reason = '';
    try { reason = (await r.json()).reason || ''; } catch { /* not JSON */ }
    toast(t('focus.' + (reason || (r.ok ? 'ok' : 'error'))), !r.ok || reason !== '');
  } catch (e) { toast(t('focus.error'), true); }
}
function goButton(s, primary = true) {
  if (!canGo(s)) return null;
  return el('button', { type: 'button', class: 'btn' + (primary ? ' primary' : ''), text: t('focus.button'), title: t('focus.title'), 'data-key': 'go:' + s.session_id, onclick: stop(() => goToSession(s.session_id)) });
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
    loadBackups();
  } catch (e) {
    toast(t('maint.error'), true);
  } finally {
    b.disabled = false;
  }
}

// confirmRow asks inside the row itself, below its text; "yes" runs once.
function confirmRow(li, text, yes, run) {
  li.querySelector('.confirm')?.remove();
  const opener = li.querySelector('button');
  const close = () => { box.remove(); opener.hidden = false; opener.focus(); };
  const ok = el('button', { type: 'button', class: 'btn primary', text: yes, onclick: async () => { ok.disabled = true; try { await run(); } finally { ok.disabled = false; } } });
  const box = el('div', { class: 'confirm' }, el('p', { text }),
    el('div', { class: 'row-actions' }, ok, el('button', { type: 'button', class: 'btn ghost', text: t('common.cancel'), onclick: close })));
  opener.hidden = true;
  li.append(box);
  ok.focus();
}
function note(id, text, bad = false) {
  const n = $(id);
  n.textContent = text;
  n.className = 'result' + (bad ? ' bad' : '');
  n.hidden = !text;
}
const localJSON = (path, body) => fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

// ---------- restore (Ajustes → Copias de seguridad, only on this PC) ----------
async function loadBackups() {
  let d;
  try { d = await (await fetch('api/backups')).json(); } catch { return; }
  if (d.last) note('restore-note', d.last.error ? t('restore.failed', d.last) : t('restore.ok', d.last), !!d.last.error);
  $('restore-hint').textContent = t(!d.can_restore ? 'restore.no_app' : d.backups.length ? 'restore.hint' : 'restore.none', { cmd: S.cmd });
  $('restore-list').replaceChildren(...(d.can_restore ? d.backups : []).map((b) => {
    const li = el('li', { class: 'row' },
      el('div', { class: 'row-main' },
        el('strong', { text: new Date(b.time / 1e6).toLocaleString() }),
        el('span', { class: 'hint', text: t('restore.kind.' + b.kind) + ' · ' + t('restore.size', { mb: (b.size / 1048576).toFixed(1) }) })),
      el('button', { type: 'button', class: 'btn', text: t('restore.button'), title: b.name, onclick: () => confirmRow(li, t('restore.confirm'), t('restore.yes'), () => restoreBackup(b.name)) }));
    return li;
  }));
}
async function restoreBackup(name) {
  note('restore-note', t('restore.working'));
  try {
    const r = await localJSON('api/restore', { name });
    if (!r.ok) note('restore-note', t(r.status === 422 ? 'restore.bad' : 'restore.error'), true);
  } catch { note('restore-note', t('restore.error'), true); }
}

// ---------- tasks for other AIs (Tareas and Ajustes → Reparto de tareas, only on this PC) ----------
// Approving, turning it on and deleting work are answered in a dialog of the app, not here.
const TASK_BAD = new Set(['failed', 'interrupted']);
async function loadTasks() {
  let d = {};
  try { d = await (await fetch('api/tasks', { cache: 'no-store' })).json(); } catch { /* shown as not available */ }
  S.tasks = d.tasks || [];
  const waiting = S.tasks.filter((x) => x.state === 'pending').length;
  S.tasksToApprove = d.available && d.on ? waiting : 0;
  scheduleRender();
  $('nav-tasks').hidden = !d.available || (!d.on && !S.tasks.length);
  $('nav-tasks-n').hidden = !waiting;
  $('nav-tasks-n').textContent = waiting || '';
  $('nav-tasks-sr').textContent = waiting ? t('tasks.waiting', { n: waiting }) : '';
  $('sharing').hidden = !d.available;
  $('sharing-app-only').hidden = !!d.available;
  $('sharing-on').checked = !!d.on;
  $('sharing-connect').hidden = !d.on || !d.command;
  $('sharing-command').textContent = d.command || '';
  S.kinds = d.kinds || [];
  showGemini(d.gemini, d.on);
  showKinds(!!d.on);
  if (S.route?.name === 'tasks') renderTasks(!!d.on);
}
async function setSharing(on) {
  $('sharing-on').disabled = true;
  try {
    const r = await localJSON('api/tasks/enable', { on });
    if (!r.ok) toast(await r.text(), true);
  } catch { toast(t('tasks.error'), true); }
  $('sharing-on').disabled = false;
  loadTasks();
}
// Gemini as a worker: Google's program is downloaded, signed in and deleted from here.
const GEMINI_STEPS = { off: ['start'], signed_out: ['start', 'off', 'remove'], downloading: ['cancel'], signing: ['cancel'], ready: ['off', 'remove'] };
function showGemini(g, on) {
  // With task sharing off it can still be turned off and deleted, but not started.
  $('gemini').hidden = !g || (!on && g.state === 'off' && !g.installed);
  if ($('gemini').hidden) return;
  const actions = (GEMINI_STEPS[g.state] || []).filter((a) => (a !== 'remove' || g.installed) && (a !== 'start' || on));
  if (g.state === 'off' && g.installed) actions.push('remove');
  $('gemini-state').textContent = t('gemini.state.' + g.state, { n: g.percent || 0 });
  $('gemini-error').textContent = g.error || '';
  $('gemini-error').hidden = !g.error;
  const box = $('gemini-actions');
  const key = [g.state, ...actions, t('gemini.do.off')].join(' '); // drawn again only when it changes: the focus stays
  if (box.dataset.drawn === key) return;
  box.dataset.drawn = key;
  box.replaceChildren(...actions.map((a) => el('button', { type: 'button', class: 'btn' + (a === 'start' ? ' primary' : ''),
    text: t('gemini.do.' + (a === 'start' && g.state === 'signed_out' ? 'again' : a)), onclick: (e) => geminiAction(a, e.currentTarget) })));
}
// Who does each kind of work. What the chosen ones lack is asked apart: it takes a few seconds.
function showKinds(on) {
  $('kinds').hidden = !on || !S.kinds.length;
  const box = $('kinds-list');
  const key = JSON.stringify([S.kinds, S.kindProblems, t('kinds.code')]); // drawn again only when it changes: the focus stays
  if (box.dataset.drawn === key) return;
  box.dataset.drawn = key;
  const focused = document.activeElement?.id;
  box.replaceChildren(...S.kinds.map((k) => {
    const problem = S.kindProblems?.[k.kind];
    return el('div', { class: 'field' },
      el('label', { for: 'kind-' + k.kind, text: t('kinds.' + k.kind) }),
      workerSelect(k, k.choice, { id: 'kind-' + k.kind, 'aria-describedby': problem ? 'kind-problem-' + k.kind : null, onchange: (e) => checkKinds({ kind: k.kind, worker: e.target.value }) }),
      problem ? el('p', { class: 'result bad', id: 'kind-problem-' + k.kind, text: t('kinds.problem', { who: workerName(k.choice), why: problem }) }) : null);
  }));
  if (focused?.startsWith('kind-')) $(focused)?.focus();
}
// The AIs that cannot do that kind of work are listed but cannot be chosen.
const workerSelect = (kind, now, attrs) => el('select', attrs, ...['codex', 'gemini'].map((id) => {
  const can = !kind || kind.can.includes(id);
  return el('option', { value: id, selected: id === now, disabled: !can, text: can ? workerName(id) : t('kinds.cannot', { who: workerName(id) }) });
}));
// Saves a choice, if there is one, and looks whether the chosen ones can start.
let kindsBusy = false;
async function checkKinds(choice) {
  if (kindsBusy && !choice) return;
  kindsBusy = true;
  $('kinds-status').textContent = t('kinds.checking');
  try {
    const r = await localJSON('api/tasks/kinds', choice || {});
    if (r.ok) { S.kindProblems = (await r.json()).problems; $('order-worker').replaceChildren(); }
    else toast(await r.text(), true);
  } catch { toast(t('tasks.error'), true); }
  kindsBusy = false;
  $('kinds-status').textContent = '';
  delete $('kinds-list').dataset.drawn; // a choice that was not saved goes back
  loadTasks();
}
async function geminiAction(action, btn) {
  btn.disabled = true;
  if (action === 'start' || action === 'remove') toast(t('tasks.look'));
  try {
    const r = await localJSON('api/tasks/gemini', { action });
    if (!r.ok) toast(await r.text(), true);
  } catch { toast(t('tasks.error'), true); }
  btn.disabled = false;
  loadTasks();
}
const workerName = (id) => (id === 'gemini' ? 'Gemini' : 'Codex');
async function taskAction(id, action, btn, more) {
  btn.disabled = true;
  if (action === 'approve') toast(t('tasks.look'));
  try {
    const r = await localJSON('api/tasks', { id, action, ...more });
    if (!r.ok) toast(await r.text(), true);
  } catch { toast(t('tasks.error'), true); }
  btn.disabled = false;
  loadTasks();
}
const PATCH_SHOWN = 200000;
async function showPatch(x, box) {
  if (!box.open || box.dataset.loaded) return;
  box.dataset.loaded = '1';
  const pre = el('pre', { class: 'code diff', tabindex: '0' });
  try {
    const r = await fetch('api/tasks/' + x.id + '/patch', { cache: 'no-store' });
    if (!r.ok) throw new Error(String(r.status));
    // An image comes as thousands of lines nobody can read.
    const text = (await r.text()).replace(/^((?:literal|delta) \d+)\n(?:[A-Za-z][^\n]*\n)+/gm, '$1 …\n');
    for (const line of text.slice(0, PATCH_SHOWN).split('\n')) {
      const kind = /^(\+\+\+|---|diff |index |@@)/.test(line) ? 'meta' : line[0] === '+' ? 'plus' : line[0] === '-' ? 'minus' : null;
      pre.append(el('span', { class: kind, text: line + '\n' }));
    }
    box.append(pre, text.length > PATCH_SHOWN ? el('p', { class: 'hint', text: t('tasks.cut') }) : '');
  } catch { delete box.dataset.loaded; box.open = false; toast(t('tasks.error'), true); }
}
function taskCard(x, on) {
  const who = workerName(x.worker);
  const btn = (action, cls) => el('button', { type: 'button', class: 'btn small ' + cls, text: t('tasks.do.' + action), onclick: (e) => taskAction(x.id, action, e.currentTarget) });
  const actions = x.state === 'pending' ? [on ? btn('approve', 'primary') : null, btn('reject', '')] : x.state === 'running' ? [btn('cancel', '')] : [btn('discard', 'ghost')];
  const more = (key, ...kids) => el('details', { 'data-more': x.id + key }, el('summary', { text: t('tasks.' + key, { who }) }), ...kids);
  const patch = x.patch ? more('changes', el('pre', { class: 'code', text: x.stat }), el('p', { class: 'hint', text: t('tasks.apply') }), el('pre', { class: 'code', tabindex: '0', text: 'git apply "' + x.patch + '"' })) : null;
  patch?.addEventListener('toggle', () => showPatch(x, patch));
  const u = x.usage;
  return el('li', { class: 'row task' },
    el('div', { class: 'row-main' },
      el('strong', { text: x.title }),
      el('span', { class: 'hint' + (TASK_BAD.has(x.state) ? ' bad' : ''), text: [t('tasks.state.' + x.state, { who }), workerName(x.worker), t('kinds.' + (x.kind || 'code')), t('tasks.mode.' + x.mode), x.repo, ago(x.ended_at || x.started_at || x.created_at)].join(' · ') }),
      x.dirty ? el('p', { class: 'hint', text: t('tasks.dirty') }) : null,
      x.error ? el('p', { class: 'result bad', text: x.error }) : null,
      x.blocked ? el('p', { class: 'result bad', text: t('tasks.blocked', { who }) }) : null,
      more('prompt', el('pre', { class: 'code', text: x.prompt })),
      x.summary ? more('summary', el('pre', { class: 'code', text: plain(x.summary) })) : null,
      patch,
      x.state === 'done' && x.mode === 'write' && !x.patch ? el('p', { class: 'hint', text: t('tasks.no_changes', { who }) }) : null,
      u ? el('p', { class: 'hint', text: t('tasks.usage', { who, input: u.input_tokens.toLocaleString(), cached: u.cached_input_tokens.toLocaleString(), output: u.output_tokens.toLocaleString() }) }) : null,
      x.state === 'pending' && on ? el('label', { class: 'field' }, t('tasks.worker'),
        workerSelect(S.kinds.find((k) => k.kind === (x.kind || 'code')), x.worker || 'codex', { onchange: (e) => taskAction(x.id, 'assign', e.target, { worker: e.target.value }) })) : null,
      el('div', { class: 'row-actions' }, ...actions)));
}
// A request written here. It is kept as one more task, and the dialog to approve it opens right away.
function showOrder(on) {
  $('order-form').hidden = !on;
  const roots = [...new Set([...S.tasks.map((x) => x.repo), ...[...S.projects.values()].map((p) => p.root)])].filter(Boolean);
  $('order-dirs').replaceChildren(...roots.map((r) => el('option', { value: r })));
  if (!$('order-worker').options.length) orderKind();
}
// Each kind of work starts with the AI chosen in Ajustes. An image is a file: reading is not enough.
function orderKind() {
  const kind = S.kinds.find((k) => k.kind === $('order-kind').value);
  if (!kind) return;
  $('order-worker').replaceChildren(...workerSelect(kind, kind.choice, {}).childNodes);
  $('order-worker').value = kind.choice; // moving the options out of their select changes which one is chosen
  $('order-mode').disabled = kind.kind === 'image';
  if (kind.kind === 'image') $('order-mode').value = 'write';
}
async function sendOrder(e) {
  e.preventDefault();
  const btn = $('order-send');
  btn.disabled = true;
  try {
    const r = await localJSON('api/tasks/new', { prompt: $('order-prompt').value, dir: $('order-dir').value, kind: $('order-kind').value, worker: $('order-worker').value, mode: $('order-mode').value });
    if (r.ok) {
      $('order-prompt').value = '';
      await taskAction((await r.json()).id, 'approve', btn);
    } else toast(await r.text(), true);
  } catch { toast(t('tasks.error'), true); }
  btn.disabled = false;
}
function renderTasks(on) {
  showOrder(on);
  const list = $('tasks-list');
  const open = new Set([...list.querySelectorAll('details[open]')].map((d) => d.dataset.more));
  const cards = S.tasks.map((x) => taskCard(x, on));
  const focus = document.activeElement;
  list.replaceChildren(...(cards.length ? cards : [el('li', { class: 'hint', text: t('tasks.none') })]));
  if (list.contains(focus) && focus !== document.activeElement) focus.focus();
  list.querySelectorAll('details').forEach((d) => { if (open.has(d.dataset.more)) d.open = true; });
}

// ---------- Windows notifications (Ajustes → Avisos, only on this PC) ----------
async function loadNotify() {
  let d = {};
  try { d = await (await fetch('api/notify')).json(); } catch { /* shown as not available */ }
  $('notify').hidden = !d.available;
  $('notify-app-only').hidden = !!d.available;
  $('notify-on').checked = !!d.on;
}
async function saveNotify(body) {
  try {
    const r = await localJSON('api/notify', body);
    if (!r.ok) throw new Error(String(r.status));
    if (body.sample) toast(t('notify.sent'));
  } catch { toast(t('notify.error'), true); }
  loadNotify();
}
// The sessions hidden in the app window do not notify either. Only that window says which ones: a
// browser on this PC has its own list.
function sendHidden() {
  if (S.local && window.chrome?.webview) localJSON('api/notify', { hidden: [...S.hiddenSess] }).catch(() => {});
}

// ---------- review and repair (Ajustes, only on this PC) ----------
function showDoctor(items) {
  const n = items.filter((i) => i.level === 'fail').length;
  note('doctor-note', n ? t('doctor.problems', { n }) : t('doctor.all_ok'), n > 0);
  const offered = new Set(); // several problems can share one repair
  const order = { fail: 0, info: 1, ok: 2 };
  $('doctor-list').replaceChildren(...[...items].sort((a, b) => order[a.level] - order[b.level]).map((i) => {
    const li = el('li', { class: 'row lv-' + i.level },
      el('div', { class: 'row-main' },
        el('strong', { text: t('doctor.level.' + i.level) + ' · ' + i.area }),
        el('span', { text: i.text }),
        i.hint ? el('span', { class: 'hint', text: i.hint }) : null));
    if (i.repair && !offered.has(i.repair)) {
      offered.add(i.repair);
      const text = i.preview + (i.repair === 'spool' ? '' : '\n' + t('doctor.fix_settings'));
      li.append(el('button', { type: 'button', class: 'btn', text: t('doctor.fix.' + i.repair), onclick: () => confirmRow(li, text, t('doctor.yes'), () => runDoctor('api/doctor/fix', { repair: i.repair })) }));
    }
    return li;
  }));
}
async function runDoctor(path = 'api/doctor', body = {}) {
  const b = $('doctor-btn');
  b.disabled = true;
  note('doctor-note', t('doctor.working'));
  try {
    const r = await localJSON(path, body);
    if (!r.ok) throw new Error(String(r.status));
    showDoctor((await r.json()).items);
    loadHooks();
  } catch { note('doctor-note', t('doctor.error'), true); } finally { b.disabled = false; }
}

// ---------- feedback (Ajustes → Ayuda, only on this PC) ----------
// The server builds the address and opens the browser; nothing is sent from Agent Huddle.
async function openFeedback(kind) {
  try {
    const r = await fetch('api/feedback', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ kind }) });
    if (!r.ok) throw new Error(String(r.status));
    toast(t('feedback.opened'));
  } catch {
    toast(t('feedback.error'), true);
  }
}
async function exportDiagnostics() {
  const b = $('diag-btn');
  b.disabled = true;
  try {
    const r = await fetch('api/diagnostics/export', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    if (!r.ok) throw new Error(String(r.status));
    $('diag-path').textContent = t('feedback.diag_ok', { path: (await r.json()).path });
    $('diag-path').hidden = false;
  } catch {
    toast(t('feedback.diag_error'), true);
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
// Only the visible screen is redrawn; the status line and the nav badge are always current.
function render() {
  keepFocus(() => {
    renderStatus();
    renderNav();
    renderSide();
    switch (S.route?.name) {
      case 'home': renderAttention(); renderHome(); break;
      case 'sessions': renderSessions(); pickFirstSession(); break;
      case 'session': if (WIDE.matches) renderSessions(); renderDetailScreen(); break;
      case 'activity': renderTimeline(); break;
    }
  });
}
// Live redraws (every second and on every event) replace cards, rows and buttons. Elements that
// can take the focus carry a stable data-key, so the keyboard focus survives the redraw.
function keepFocus(redraw) {
  const key = document.activeElement?.dataset?.key;
  redraw();
  const cur = document.activeElement;
  if (key && (!cur || cur === document.body || !cur.isConnected)) {
    document.querySelector(`[data-key="${CSS.escape(key)}"]`)?.focus({ preventScroll: true });
  }
}

// Sessions and events of a provider hidden in the providers panel are left out of every view;
// they are still received and kept in S.
const shownSession = (s) => !!s && !S.hiddenProv.has(s.provider);
// A session hidden by the user leaves every view except the "Ocultas" filter and its own detail.
const visibleSession = (s) => shownSession(s) && !S.hiddenSess.has(s.session_id);
const shownEvent = (e) => !S.hiddenProv.has(e.provider || S.sessions.get(e.session_id)?.provider) && !S.hiddenSess.has(e.session_id);
const liveSessions = () => [...S.sessions.values()].filter((s) => visibleSession(s) && !CLOSED.has(s.state));

const DISMISS_KEYS = { hiddenSess: 'huddle.hidden_sessions', dismissed: 'huddle.dismissed' };
function loadDismissed() {
  if (DEMO) return;
  for (const [field, key] of Object.entries(DISMISS_KEYS)) {
    try { S[field] = parseIds(localStorage.getItem(key)); } catch { /* storage unavailable */ }
  }
}
function saveDismissed(field, ids) {
  S[field] = ids;
  if (DEMO) return;
  if (field === 'hiddenSess') sendHidden();
  try { localStorage.setItem(DISMISS_KEYS[field], JSON.stringify([...ids])); } catch { /* storage unavailable */ }
}
function forgetEndedNotices() {
  const next = keepCurrent(S.dismissed, allNotices());
  if (next.size !== S.dismissed.size) saveDismissed('dismissed', next);
}
// The pressed button disappears with its card: the focus goes to the title of the screen.
function focusScreenTitle() {
  if (document.activeElement && document.activeElement !== document.body) return;
  document.querySelector(`[data-screen="${S.route?.name}"] .screen-title`)?.focus({ preventScroll: true });
}
function hideSession(sid) {
  saveDismissed('hiddenSess', withId(S.hiddenSess, sid));
  toast(t('sessions.hide_done'));
  render();
  focusScreenTitle();
}
function showSession(sid) {
  saveDismissed('hiddenSess', withoutId(S.hiddenSess, sid));
  toast(t('sessions.show_done'));
  render();
  focusScreenTitle();
}
function dismissNotice(i) {
  saveDismissed('dismissed', withId(S.dismissed, noticeKey(i)));
  render();
  focusScreenTitle();
}
function restoreNotices() {
  saveDismissed('dismissed', new Set());
  render();
  focusScreenTitle();
}
function hideButton(s, cls = 'btn ghost small') {
  const hidden = S.hiddenSess.has(s.session_id);
  return el('button', { type: 'button', class: cls, 'data-key': 'hide:' + s.session_id, title: t(hidden ? 'sessions.show_hint' : 'sessions.hide_hint'),
    text: t(hidden ? 'sessions.show' : 'sessions.hide'), onclick: stop(() => (hidden ? showSession : hideSession)(s.session_id)) });
}
// "Ver más" holds what the agents did, their errors and their subagents. It starts closed, and what
// the user chooses on each screen is remembered on this device.
const moreOpen = (key) => { try { return !DEMO && localStorage.getItem(key) === '1'; } catch { return false; } };
function rememberMore(box, key) {
  // "click" comes before the change, and also from the keyboard. "toggle" would also save an
  // opening the user did not choose (see renderDetail).
  box.querySelector('summary').addEventListener('click', () => {
    if (!DEMO) try { localStorage.setItem(key, box.open ? '0' : '1'); } catch { /* storage unavailable */ }
  });
}
const countText = (key, n) => t(n === 1 ? key + '_one' : key, { n });

function renderStatus() {
  const box = $('status');
  const live = liveSessions();
  const attn = attentionItems();
  const sts = live.map(sessionStatus);
  const busy = sts.filter((x) => x.kind === 'busy').length;
  const idle = sts.filter((x) => x.kind === 'idle').length;
  let kind, title, sub;
  if (S.conn === 'down') {
    [kind, title, sub] = ['bad', t('summary.down'), t('summary.down_sub')];
  } else if (attn.length) {
    const sessionsNeeding = new Set(attn.map((i) => i.sid)).size;
    kind = 'warn';
    title = sessionsNeeding === 1 ? t('summary.attention_one') : t('summary.attention_n', { n: sessionsNeeding });
    sub = attentionTitle(attn[0]) + ' · ' + projectName(S.projects.get(S.sessions.get(attn[0].sid)?.project_id));
  } else if (S.tasksToApprove) {
    [kind, title, sub] = ['warn', countText('summary.tasks', S.tasksToApprove), ''];
  } else if (!live.length) {
    [kind, title, sub] = ['', t('summary.none'), t('summary.none_sub')];
  } else {
    [kind, title] = ['ok', t('summary.ok')];
    sub = [busy ? t('summary.busy', { n: busy }) : null, idle ? countText('summary.idle', idle) : null].filter(Boolean).join(' · ');
  }
  box.className = 'status' + (S.conn === 'down' ? ' down' : '');
  $('status-title').textContent = title;
  $('status-sub').textContent = sub || '';
  // "All in order" would be false while a dismissed problem is still there.
  const aside = [];
  const dismissedN = notices().dismissed.length;
  if (kind === 'ok' && dismissedN) $('status-title').textContent = title = t('summary.ok_dismissed');
  const hiddenLive = [...S.sessions.values()].filter((s) => shownSession(s) && !visibleSession(s) && !CLOSED.has(s.state)).length;
  if (dismissedN) aside.push(countText('attention.dismissed', dismissedN));
  if (hiddenLive) aside.push(countText('sessions.user_hidden', hiddenLive));
  if (aside.length && S.conn !== 'down') $('status-sub').textContent = [sub, ...aside].filter(Boolean).join(' · ');
  S.headline = { title, sub: [busy ? t('summary.busy', { n: busy }) : null, idle ? countText('summary.idle', idle) : null].filter(Boolean).join(' · ') || (attn.length ? '' : sub), needs: S.conn === 'down' ? 0 : new Set(attn.map((i) => i.sid)).size };
  const needed = attn.length + (S.tasksToApprove || 0);
  document.title = (needed ? `(${needed}) ` : '') + 'Agent Huddle';
  setFavicon(needed > 0);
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
const notices = () => splitNotices(allNotices(), S.dismissed, (sid) => visibleSession(S.sessions.get(sid)));
const attentionItems = () => notices().shown;
function allNotices() {
  const items = [];
  for (const q of S.requests.values()) {
    const s = S.sessions.get(q.session_id);
    if (s && !CLOSED.has(s.state)) items.push({ kind: 'request', sev: 'warn', ts: q.created_at, q, sid: q.session_id, aid: q.agent_id });
  }
  for (const s of S.sessions.values()) {
    if (s.state === 'lost') items.push({ kind: 'lost', sev: 'bad', ts: s.ended_at || s.last_event_at, ended: s.ended_at, sid: s.session_id, aid: 'main' });
  }
  for (const a of S.agents.values()) {
    const s = S.sessions.get(a.session_id);
    if (!s || CLOSED.has(s.state)) continue;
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
    case 'api': return i.a.error_type === 'rate_limit' ? t('attn.limit') : t('attn.api', { err: i.a.error_type || '' });
    case 'loop': return t('attn.loop', { tool: i.a.last_failed_tool, n: i.a.consecutive_failures });
  }
  return '';
}
function attentionCard(i) {
  const s = S.sessions.get(i.sid);
  const p = S.projects.get(s?.project_id);
  const a = S.agents.get(`${i.sid}|${i.aid}`);
  const where = el('div', { class: 'attn-where' }, projectName(p), ', ', providerInfo(s?.provider).name,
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
  } else {
    help = t('attn.' + i.kind + '_help');
  }
  const time = i.kind === 'request' ? t('attn.waiting', { d: dur(nowNs() - i.ts) }) : ago(i.ts);
  return el('article', { class: 'attn' },
    el('div', { class: 'attn-top' }, where, el('div', { class: 'attn-time', text: time })),
    el('h3', { class: 'attn-title', text: attentionTitle(i) }),
    el('div', { class: 'attn-session', text: sessionTitle(s, 80) }),
    ...body,
    help ? el('div', { class: 'attn-help', text: help }) : null,
    el('div', { class: 'attn-actions' },
      goButton(s),
      el('button', { type: 'button', class: 'btn', 'data-sid': i.sid, 'data-key': `attn:${i.kind}:${i.sid}:${i.aid}`, text: t('common.detail'), onclick: () => openSession(i.sid, i.aid) }),
      el('button', { type: 'button', class: 'btn ghost', 'data-key': 'dismiss:' + noticeKey(i), title: t('attention.dismiss_hint'), text: t('attention.dismiss'), onclick: () => dismissNotice(i) })));
}
function renderAttention() {
  const { shown: list, dismissed } = notices();
  $('attention-hint').hidden = !list.some((i) => i.kind === 'request');
  const tasks = S.tasksToApprove || 0;
  $('attn-count').textContent = list.length + tasks || '';
  const rows = list.map(attentionCard);
  if (tasks) {
    rows.push(el('article', { class: 'attn' }, el('h3', { class: 'attn-title', text: countText('summary.tasks', tasks) }),
      el('div', { class: 'attn-help', text: t('attn.tasks_help') }),
      el('div', { class: 'attn-actions' }, el('a', { class: 'btn', href: '#/tareas', 'data-key': 'attn:tasks', text: t('attn.tasks_open') }))));
  }
  if (!rows.length) rows.push(el('p', { class: 'calm', text: t(dismissed.length ? 'attention.empty_dismissed' : 'attention.empty') }));
  if (dismissed.length) {
    rows.push(el('div', { class: 'aside-row' }, el('span', { class: 'hint', text: countText('attention.dismissed', dismissed.length) }),
      el('button', { type: 'button', class: 'btn ghost small', 'data-key': 'restore-notices', text: t('attention.restore'), onclick: restoreNotices })));
  }
  $('attention').replaceChildren(...rows);
}
// Nav badge on Inicio: how many sessions need you (S2), not how many items.
function renderNav() {
  const n = new Set(attentionItems().map((i) => i.sid)).size;
  const badge = $('nav-attn');
  badge.hidden = n === 0;
  badge.textContent = n ? String(n) : '';
  $('nav-attn-sr').textContent = n ? ' · ' + (n === 1 ? t('summary.attention_one') : t('summary.attention_n', { n })) : '';
}
// Sidebar: projects with open sessions, and the usage limits that some provider reported.
function renderSide() {
  const count = new Map();
  for (const s of liveSessions()) count.set(s.project_id, (count.get(s.project_id) || 0) + 1);
  const rows = [...count].map(([id, n]) => [projectName(S.projects.get(id)), n]).sort((a, b) => a[0].localeCompare(b[0]));
  $('side-projects').hidden = !rows.length;
  $('side-projects-list').replaceChildren(...rows.map(([name, n]) => el('li', {}, el('span', { class: 'cut', text: name, title: name }), el('span', { class: 'n', text: String(n) }))));
  const now = Date.now() / 1000;
  const bars = [];
  for (const [id, l] of Object.entries(S.limits || {})) {
    const w = (l?.reading?.windows || []).find((x) => !x.resets_at || x.resets_at > now);
    if (!w || S.hiddenProv.has(id)) continue;
    const pct = Math.min(100, Math.max(0, Math.round(w.used_percent)));
    const fill = el('span', { class: 'usage-fill' });
    fill.style.setProperty('width', pct + '%');
    bars.push(el('div', { class: 'usage-row', title: t('limits.read_at', { when: ago(l.reading.read_at) }) },
      el('span', {}, `${providerInfo(id).name}, ${windowName(w.minutes)}`), el('span', { class: 'n', text: t('side.used', { pct }) }),
      el('span', { class: 'usage-bar', 'aria-hidden': 'true' }, fill)));
  }
  $('side-usage').hidden = !bars.length;
  $('side-usage').replaceChildren(...bars);
}

// Inicio: the round table. Each open session is someone sitting there; those who need you raise a
// hand. It is redrawn only when something changes, so the focus and the wave are not cut short.
function renderRonda() {
  const needs = new Set(attentionItems().map((i) => i.sid));
  const st = new Map();
  for (const s of S.sessions.values()) if (visibleSession(s) && (!CLOSED.has(s.state) || needs.has(s.session_id))) st.set(s.session_id, sessionStatus(s));
  const items = [...st].map(([sid, x]) => ({ sid, kind: needs.has(sid) ? 'need' : x.kind === 'busy' ? 'busy' : 'idle' }))
    .sort((a, b) => S.sessions.get(a.sid).started_at - S.sessions.get(b.sid).started_at || a.sid.localeCompare(b.sid));
  const seats = seatPlan(items);
  const view = seats.map((x) => {
    const s = S.sessions.get(x.sids[0]);
    const n = x.sids.length;
    return { ...x, n, provider: s.provider, colors: x.sids.slice(0, 5).map((sid) => providerInfo(S.sessions.get(sid).provider).color),
      mood: x.kind === 'need' ? (st.get(x.sids[0]).kind === 'attention' ? 'hand' : 'stuck') : x.kind,
      name: n > 1 ? t('ronda.more_' + x.kind, { n }) : projectName(S.projects.get(s.project_id)),
      title: n > 1 ? '' : sessionTitle(s), text: n > 1 ? '' : nowText(s, st.get(s.session_id)) };
  });
  const hl = S.headline || { title: '', sub: '', needs: 0 };
  const title = hl.needs ? t(hl.needs <= 4 ? 'ronda.hands_' + hl.needs : 'ronda.hands', { n: hl.needs }) : S.loaded && !view.length && S.conn !== 'down' ? t('ronda.empty') : hl.title;
  const sig = JSON.stringify([view, title, hl.sub, [...S.providers.values()].map((p) => p.color)]);
  const box = $('ronda');
  if (box.dataset.sig === sig) return;
  box.dataset.sig = sig;
  box.classList.toggle('empty', S.loaded && !S.sessions.size);
  $('ronda-title').textContent = title;
  $('ronda-sub').textContent = hl.sub || '';
  const angles = seatAngles(view.length);
  const before = new Set([...document.querySelectorAll('#ronda-seats .need')].map((n) => n.dataset.key));
  $('ronda-seats').replaceChildren(...view.map((x, i) => {
    const key = 'seat:' + (x.n > 1 ? x.kind : x.sids[0]);
    const group = x.n > 1;
    const a = el('a', { class: `seat ${x.kind}` + (before.has(key) ? '' : ' new'), 'data-key': key, title: x.title || null,
      href: group ? ROUTE.sessions : sessionRoute(x.sids[0]), onclick: group ? () => setSessionFilter(x.kind === 'idle' ? 'waiting' : 'working') : null },
      el('span', { class: 'seat-fig' }, figure(providerInfo(x.provider).color, angles[i], x.mood)),
      el('span', { class: 'seat-label' }, group ? el('span', { class: 'seat-heads' }, x.colors.map((c) => head(c, x.mood))) : null, el('strong', { class: 'cut' }, group ? null : providerBadge(x.provider), ' ', x.name), x.text ? el('span', { class: 'cut', text: x.text }) : null));
    const rad = angles[i] * Math.PI / 180;
    const li = el('li', { class: labelAbove(angles[i]) ? 'above' : '' }, a);
    li.style.setProperty('--x', Math.cos(rad).toFixed(4));
    li.style.setProperty('--y', Math.sin(rad).toFixed(4));
    return li;
  }));
}
function renderHome() {
  renderRonda();
  const empty = S.loaded && !S.sessions.size;
  const w = $('home-welcome');
  if (!empty) w.replaceChildren();
  else if (!w.childElementCount) w.append(welcome());
  const list = S.recent.filter(shownEvent).slice(0, 6);
  $('home-recent').replaceChildren(...(list.length ? list.map((e) => timelineItem(e)) : [el('li', { class: 'empty', text: t('activity.empty') })]));
}

// Sesiones filter: working (busy, needs you or broken), waiting (idle, open) and ended (closed or
// lost). The choice is remembered in localStorage "huddle.sfilter".
// "hidden" holds the sessions the user put away; no other filter counts them.
const SFILTERS = ['working', 'waiting', 'ended', 'all', 'hidden'];
function sessionBucket(s, st) {
  if (CLOSED.has(s.state)) return 'ended';
  return st.kind === 'idle' ? 'waiting' : 'working';
}
function setSessionFilter(f) {
  S.sfilter = SFILTERS.includes(f) ? f : 'working';
  if (!DEMO) try { localStorage.setItem('huddle.sfilter', S.sfilter); } catch { /* storage unavailable */ }
  document.querySelectorAll('[data-sfilter]').forEach((b) => {
    b.classList.toggle('active', b.dataset.sfilter === S.sfilter);
    b.setAttribute('aria-pressed', String(b.dataset.sfilter === S.sfilter));
  });
}
function renderSessions() {
  const all = [...S.sessions.values()].filter(shownSession).map((s) => {
    const st = sessionStatus(s);
    return { s, st, bucket: visibleSession(s) ? sessionBucket(s, st) : 'hidden' };
  });
  const hiddenN = S.sessions.size - all.length;
  const counts = { working: 0, waiting: 0, ended: 0, all: 0, hidden: 0 };
  for (const x of all) { counts[x.bucket]++; if (x.bucket !== 'hidden') counts.all++; }
  document.querySelector('[data-sfilter="hidden"]').hidden = !counts.hidden;
  if (S.loaded && S.sfilter === 'hidden' && !counts.hidden) setSessionFilter('all');
  for (const f of SFILTERS) $('sf-' + f).textContent = String(counts[f]);
  const shown = S.sfilter === 'all' ? all.filter((x) => x.bucket !== 'hidden') : all.filter((x) => x.bucket === S.sfilter);
  $('session-count').textContent = (counts.working + counts.waiting) || '';
  const box = $('sessions');
  const hiddenNote = hiddenN ? el('p', { class: 'hint', text: t(hiddenN === 1 ? 'sessions.hidden_one' : 'sessions.hidden', { n: hiddenN }) }) : null;
  if (!S.sessions.size) { box.replaceChildren(welcome()); return; }
  if (!shown.length) {
    const empty = { working: t('sessions.empty_working'), waiting: t('sessions.empty_waiting'), ended: t('sessions.empty_ended'), all: t('sessions.empty_all') }[S.sfilter] || '';
    box.replaceChildren(...[hiddenNote, all.length ? el('div', { class: 'empty', text: empty }) : null].filter(Boolean));
    return;
  }
  // Grouped by what each session needs; inside a group, the latest first.
  const groups = [['attention', 'attention.title'], ['busy', 'status.working'], ['idle', 'sessions.f_waiting'], ['ended', 'sessions.f_ended']].map(([kind, title]) => ({ kind, title, list: [] }));
  for (const x of shown) {
    const kind = CLOSED.has(x.s.state) ? 'ended' : x.st.kind === 'bad' ? 'attention' : x.st.kind;
    groups.find((g) => g.kind === kind).list.push(x);
  }
  box.replaceChildren(...[hiddenNote].filter(Boolean), ...groups.filter((g) => g.list.length).map(({ kind, title, list }) => {
    list.sort((x, y) => y.s.last_event_at - x.s.last_event_at);
    return el('section', { class: 'group' },
      el('h2', { class: 'group-title', id: 'group-' + kind, text: `${t(title)} · ${list.length}` }),
      el('div', { class: 'session-rows', role: 'group', 'aria-labelledby': 'group-' + kind }, list.map(({ s, st }) => sessionRow(s, st))));
  }));
}
function sessionRow(s, st) {
  const sel = S.route?.name === 'session' && S.route.sid === s.session_id;
  return el('a', { class: 'srow k-' + st.kind, href: sessionRoute(s.session_id), 'data-sid': s.session_id, 'data-key': 'card:' + s.session_id, 'aria-current': sel ? 'true' : null },
    head(providerInfo(s.provider).color, MOOD[st.kind] || 'idle'),
    el('span', { class: 'srow-main' },
      el('span', { class: 'srow-title cut', text: sessionTitle(s), title: isEnvelope(s.title) ? null : s.title || null }),
      el('span', { class: 'srow-sub cut' }, providerBadge(s.provider), ` ${projectName(S.projects.get(s.project_id))} · ${nowText(s, st)}`)),
    el('span', { class: 'srow-time', text: dur(nowNs() - s.last_event_at) }));
}
// On a wide screen Sesiones always shows one: the first of the list, chosen once so that it does
// not change under the reader when the order does.
const WIDE = window.matchMedia('(min-width: 1100px)');
function pickFirstSession() {
  const first = WIDE.matches && S.loaded && document.querySelector('#sessions .srow');
  if (!first) return;
  history.replaceState(null, '', first.getAttribute('href'));
  applyRoute(false);
}
function welcome() {
  return el('div', { class: 'welcome' },
    el('h3', { text: t('welcome.title') }),
    el('p', { class: 'hint', text: t('welcome.text') }),
    el('ol', {},
      el('li', {}, el('b', { text: t('welcome.step1') }), ' ', t('welcome.step1_hint')),
      el('li', {}, el('b', { text: t('welcome.step2') }), ' ', t('welcome.step2_hint')),
      el('li', {}, el('b', { text: t('welcome.step3') }), ' ', t('welcome.step3_hint'))),
    el('div', { class: 'row-actions' }, el('a', { class: 'btn', href: './?demo', text: t('demo.open') })));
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
    case 'turn.started': return d.system_turn ? t('ev.system_turn', { text: d.task_summary || d.task_status || '' }) : isEnvelope(d.prompt) ? t('session.relayed') : t('ev.prompt', { text: d.prompt || '' });
    case 'turn.completed': return d.last_message ? t('ev.turn.completed', { text: plain(d.last_message) }) : t('ev.turn.completed_plain');
    case 'turn.failed': return d.error === 'rate_limit' ? t('attn.limit') : t('ev.turn.failed', { error: d.error || '' });
    case 'turn.interrupted': return t('ev.turn.interrupted');
    case 'tool.started': return `${toolVerb(e.tool_name)}${tg ? ': ' + tg : ''}`;
    case 'tool.completed': return `${toolVerb(e.tool_name, 'done')}${tg ? ': ' + tg : ''}`;
    case 'tool.failed': return t('ev.fail', { tool: e.tool_name, error: d.error || '' });
    case 'permission.requested': return d.questions ? t('attn.question') : t('ev.permission.requested', { what: toolVerb(e.tool_name, 'inf'), target: tg });
    case 'permission.denied': return t('ev.permission.denied', { tool: e.tool_name });
    case 'notification': return d.error ? (d.error === 'rate_limit' ? t('attn.limit') : t('ev.retry')) : t('ev.notification', { text: d.message || d.notification_type || '' });
    case 'agent.started': return t('ev.agent.started', { type: e.agent_type || '' });
    case 'agent.stopped': return t('ev.agent.stopped', { text: plain(d.last_message) });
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
  return el('li', { class: cls, 'data-key': 'ev:' + e.id, onclick: () => openSession(e.session_id, e.agent_id) },
    el('span', { class: 'tl-icon', 'aria-hidden': 'true', text: EV_ICON[type] || '·' }),
    el('span', { class: 'tl-txt', text: txt, title: txt }),
    el('span', { class: 'tl-t', text: clock(e.hook_ts), title: new Date(e.hook_ts / 1e6).toLocaleString('es') }),
    showWho ? el('span', { class: 'tl-who' }, `${projectName(S.projects.get(s?.project_id))} · ${agentName(a)} · ${sessionTitle(s, 40)}`,
      e.origin !== 'live' ? el('span', { class: 'origin', title: t('origin.' + e.origin + '.hint'), text: t('origin.' + e.origin) }) : null) : null);
}
function renderTimeline() {
  if (S.route?.name !== 'activity') return;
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

// ---------- session detail (#/sesiones/<session_id>[/<agent_id>]) ----------
function sessionRoute(sid, aid) {
  return ROUTE.sessions + '/' + encodeURIComponent(sid) + (aid && aid !== 'main' ? '/' + encodeURIComponent(aid) : '');
}
function openSession(sid, aid = 'main') { location.hash = sessionRoute(sid, aid); }
// The detail is built once per session and agent (so the label form is not redrawn while typing);
// its live parts follow every render. A deep link can arrive before the snapshot: it says
// "loading" until the data is there. A session of a hidden provider counts as not found.
function renderDetailScreen() {
  const { sid } = S.route;
  const s = S.sessions.get(sid);
  if (!shownSession(s)) {
    S.detail = null;
    $('detail-title').textContent = t(S.loaded ? 'detail.not_found_title' : 'detail.loading');
    $('detail-body').replaceChildren(...(S.loaded ? [el('p', { class: 'empty', text: t('detail.not_found') })] : []));
    return;
  }
  let aid = S.route.aid || 'main';
  if (!S.agents.has(`${sid}|${aid}`)) aid = mainAgent(sid) ? 'main' : (sessionAgents(sid)[0]?.agent_id || 'main');
  const hasAgent = S.agents.has(`${sid}|${aid}`);
  const d = S.detail;
  if (!d || d.sid !== sid || d.aid !== aid || (!d.hasAgent && hasAgent)) {
    S.detail = { sid, aid, hasAgent };
    renderDetail();
    refreshDetailEvents();
  } else {
    renderDetailLive();
  }
}
// Choosing another agent of the same session replaces the history entry (Back returns to the
// list, not to every agent visited) and keeps the focus on the chosen row.
function selectAgent(aid) {
  history.replaceState(null, '', sessionRoute(S.route.sid, aid));
  S.route.aid = aid;
  renderDetailScreen();
  document.querySelector('.agent-row.sel')?.focus();
}
// Parts of the detail that change with live data.
function renderDetailLive() {
  const s = S.sessions.get(S.detail.sid);
  if (!s) return;
  const st = sessionStatus(s);
  $('detail-title').replaceChildren(head(providerInfo(s.provider).color, MOOD[st.kind] || 'idle'), el('span', { text: sessionTitle(s, 120) }));
  const live = $('detail-live');
  const more = $('detail-agents');
  if (!live || !more) return;
  const agents = sessionAgents(s.session_id).sort((a, b) => (a.agent_id === 'main' ? -1 : b.agent_id === 'main' ? 1 : a.started_at - b.started_at));
  const active = agents.filter((a) => !subagentDone(a));
  // Most recent first: what just finished is what you look for.
  const done = agents.filter(subagentDone).sort((a, b) => (b.ended_at || b.last_event_at) - (a.ended_at || a.last_event_at));
  const row = (a, extra) => el('div', { class: 'agent-row' + (a.agent_id === S.detail.aid ? ' sel' : ''), 'data-key': 'agent:' + a.agent_id, 'aria-current': a.agent_id === S.detail.aid ? 'true' : null, onclick: () => selectAgent(a.agent_id) },
    el('span', { class: 'pill k-' + agentKind(a), text: t('state.' + a.state) }),
    el('span', {}, el('b', { text: agentName(a) }), a.role ? el('span', { class: 'tag', text: ' ' + a.role }) : null),
    el('span', { class: 'sub', text: a.description || (a.agent_id === 'main' ? t('detail.main_hint') : '') }),
    extra);
  const sum = (k) => agents.reduce((n, a) => n + a[k], 0);
  const [tools, errors] = [sum('tool_count'), sum('error_count')];
  const chips = [el('b', { text: projectName(S.projects.get(s.project_id)) }), el('span', { text: providerInfo(s.provider).name })];
  const extra = [];
  if (s.branch) extra.push(el('span', { class: 'chip', title: t('chip.branch'), text: '⎇ ' + s.branch }));
  if (s.is_worktree) extra.push(el('span', { class: 'chip', title: t('chip.worktree_hint'), text: t('chip.worktree') }));
  if (done.length) extra.push(el('span', { class: 'chip', text: t(done.length === 1 ? 'card.helpers_done_one' : 'card.helpers_done', { n: done.length }) }));
  for (const a of agents) if (a.consecutive_failures >= 3 && !CLOSED.has(s.state)) chips.push(el('span', { class: 'chip bad', text: t('chip.failing', { tool: a.last_failed_tool, n: a.consecutive_failures }) }));
  // The problem of a subagent is said here too: its row is inside "Ver más".
  for (const i of allNotices()) if (i.kind === 'api' && i.sid === s.session_id && i.aid !== 'main') chips.push(el('span', { class: 'chip bad', text: attentionTitle(i) + ' · ' + t('attn.helper', { name: agentName(i.a) }) }));
  live.replaceChildren(...[
    el('div', { class: 'chips' }, chips),
    nowBox(s),
    el('div', { class: 'detail-actions' }, goButton(s), hideButton(s, 'btn'), pill(st))].filter(Boolean));
  more.replaceChildren(...[
    extra.length ? el('div', { class: 'chips' }, extra) : null,
    el('p', { class: 'meta', text: [t('detail.since_last', { d: ago(s.last_event_at) }), t(tools === 1 ? 'card.actions_one' : 'card.actions', { n: tools }),
      errors ? t(errors === 1 ? 'card.errors_one' : 'card.errors', { n: errors }) : null, s.started_at && !CLOSED.has(s.state) ? t('card.open_for', { d: dur(nowNs() - s.started_at) }) : null].filter(Boolean).join(' · ') }),
    el('section', {}, el('h2', { text: t('detail.agents', { n: active.length }) }),
      el('div', { class: 'agent-list' }, active.map((a) => row(a)))),
    done.length ? el('section', {}, el('h2', { text: t('detail.subagents_done', { n: done.length }) }),
      el('div', { class: 'agent-list done' }, done.map((a) => row(a, el('span', { class: 'agent-done' },
        el('span', { class: 'meta', text: doneText(a) }),
        a.last_message ? el('span', { class: 'agent-result', text: plain(a.last_message), title: plain(a.last_message) }) : null))))) : null].filter(Boolean));
  renderDetailData(s);
}
// The last message and the technical data, redrawn only when they change: the text may be selected.
function renderDetailData(s) {
  const { sid, aid } = S.detail;
  const a = S.agents.get(`${sid}|${aid}`);
  const p = S.projects.get(s.project_id);
  const kv = (k, v, mono) => [el('dt', { text: t(k) }), el('dd', { class: mono ? 'mono' : '', text: v || t('common.none') })];
  const parent = a?.parent_agent_id ? S.agents.get(`${sid}|${a.parent_agent_id}`) : null;
  const put = (id, nodes) => {
    const box = $(id);
    const sig = nodes.map((n) => n.textContent).join('\n');
    if (!box || box.dataset.sig === sig) return;
    box.dataset.sig = sig;
    box.hidden = !nodes.length;
    box.replaceChildren(...nodes);
  };
  const msg = plain(a?.last_message || '');
  put('detail-message', msg ? [el('h2', { text: t('detail.last_message', { name: agentName(a) }) }), el('div', { class: 'msg', text: msg })] : []);
  put('detail-data', [
    kv('detail.project', p ? `${projectName(p)} (${p.root})` : ''),
    kv('detail.cwd', s.cwd, true),
    kv('detail.branch', s.branch ? `${s.branch}${s.is_worktree ? ' · ' + t('chip.worktree') : ''}` : ''),
    kv('detail.mode', s.permission_mode),
    a ? kv('detail.parent', parent ? `${agentName(parent)} — ${t('prov.' + (a.parent_provenance || (a.parent_confirmed ? 'confirmed' : 'inferred')))}` : '') : null,
    a ? kv('detail.counts_label', t('detail.counts', { tools: a.tool_count, errors: a.error_count })) : null,
    kv('detail.session_id', s.session_id, true),
    a ? kv('detail.agent_id', a.agent_id, true) : null,
    kv('detail.pid', s.claude_pid ? String(s.claude_pid) : '', true),
    kv('detail.transcript', a?.transcript_path || s.transcript_path, true)].filter(Boolean).flat());
}
// What a finished subagent did, how long it took and when it ended. One that left no start time of
// its own (a summary, for example) has no duration to show.
function doneText(a) {
  const end = a.ended_at || a.last_event_at;
  const took = end - a.started_at;
  return [t(a.tool_count === 1 ? 'card.actions_one' : 'card.actions', { n: a.tool_count }),
    took >= 1e9 ? t('detail.took', { d: dur(took) }) : null, t('detail.ended_ago', { d: ago(end) })].filter(Boolean).join(' · ');
}
// A subagent that already finished its job (the main conversation never counts as one).
function subagentDone(a) { return a.agent_id !== 'main' && (a.state === 'finished' || a.state === 'ended'); }
function agentKind(a) {
  if (a.state === 'waiting_permission' || a.state === 'waiting_input') return 'attention';
  if (a.state === 'error' || a.state === 'lost') return 'bad';
  if (RUN.has(a.state)) return 'busy';
  if (a.state === 'idle') return 'idle';
  return 'closed';
}
function renderDetail() {
  const { sid, aid } = S.detail;
  const s = S.sessions.get(sid);
  const a = S.agents.get(`${sid}|${aid}`);
  const sections = [el('div', { id: 'detail-agents', class: 'detail-live' })];
  const events = el('section', {}, el('h2', { text: t('detail.events', { name: agentName(a) }) }), el('ol', { class: 'timeline flat', id: 'detail-events' }));
  if (a && DEMO) sections.push(el('section', { id: 'detail-message', hidden: true }), events); // no labels: they are saved
  else if (a) {
    const alias = el('input', { type: 'text', value: a.alias || '', maxlength: 60, placeholder: agentName({ ...a, alias: '' }) });
    const role = el('input', { type: 'text', value: a.role || '', maxlength: 60 });
    const saved = el('span', { class: 'meta' });
    const save = el('button', { class: 'btn', type: 'button', text: t('common.save'), onclick: async () => {
      let ok = false;
      try {
        ok = (await fetch('api/agents/label', { method: 'POST', headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ session_id: a.session_id, agent_id: a.agent_id, alias: alias.value, role: role.value }) })).ok;
      } catch { /* told below */ }
      saved.textContent = t(ok ? 'common.saved' : 'notify.error');
    } });
    sections.push(
      el('section', { id: 'detail-message', hidden: true }),
      events,
      el('section', {}, el('h2', { text: t('detail.labels') }), el('p', { class: 'hint', text: t('detail.labels_hint') }),
        el('div', { class: 'form-row' }, el('label', {}, t('detail.alias'), alias), el('label', {}, t('detail.role'), role), save, saved)));
  }
  sections.push(el('details', { class: 'more' }, el('summary', { text: t('detail.technical') }),
    el('dl', { class: 'kv', id: 'detail-data' }), providerSection(s)));
  const old = $('detail-more');
  // A link to a subagent, or choosing one, has to show it. Choosing another keeps it open.
  const open = aid !== 'main' || (old?.dataset.sid === sid ? old.open : moreOpen('huddle.more_detail'));
  const more = el('details', { class: 'see-more', id: 'detail-more', 'data-sid': sid, open },
    el('summary', { 'data-key': 'detail-more' }, el('span', { class: 'when-closed', text: t('more.open') }), el('span', { class: 'when-open', text: t('more.close') })),
    el('div', { class: 'detail-body' }, sections));
  rememberMore(more, 'huddle.more_detail');
  $('detail-body').replaceChildren(el('div', { id: 'detail-live', class: 'detail-live' }), more);
  renderDetailLive();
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
  return el('section', {}, el('h2', {}, providerBadge(s.provider), t('detail.provider', { name: p.name })),
    s.identity === 'legacy' ? el('div', { class: 'note', text: t('identity.legacy.hint', { cmd: S.cmd }) }) : null,
    capabilityList(p));
}
async function refreshDetailEvents() {
  if (!S.detail) return;
  const { sid, aid } = S.detail;
  let rows = S.recent.filter((e) => e.session_id === sid && e.agent_id === aid);
  if (!DEMO) {
    const r = await fetch(`api/events?session=${encodeURIComponent(sid)}&agent=${encodeURIComponent(aid)}&limit=300`, { cache: 'no-store' });
    if (!r.ok) return;
    rows = await r.json();
  }
  if (S.detail?.sid !== sid || S.detail?.aid !== aid) return; // another session or agent was opened meanwhile
  const box = document.getElementById('detail-events');
  if (box) keepFocus(() => box.replaceChildren(...(rows.length ? rows.map((e) => timelineItem(e, false)) : [el('li', { class: 'empty', text: t('activity.empty') })])));
}

// ---------- chrome ----------
const THEMES = ['dark', 'light', 'auto'];
const THEME_ICON = {
  dark: 'M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5z',
  light: 'M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM12 2.5V5M12 19v2.5M2.5 12H5M19 12h2.5M5.3 5.3 7 7M17 17l1.7 1.7M18.7 5.3 17 7M7 17l-1.7 1.7',
  auto: 'M20.5 12a8.5 8.5 0 1 1-17 0 8.5 8.5 0 0 1 17 0zM12 3.5v17M12 7.5l6-1M12 12h8M12 16.5l6 1',
};
function applyTheme(th) {
  document.documentElement.dataset.theme = th;
  const b = $('theme-btn');
  b.replaceChildren(svgEl('svg', { class: 'nav-icon', viewBox: '0 0 24 24', 'aria-hidden': 'true' }));
  b.firstChild.append(svgEl('path', { d: THEME_ICON[th] }));
  b.title = t('theme.' + th);
  b.setAttribute('aria-label', t('theme.' + th));
  document.querySelector('meta[name="theme-color"]').content = getComputedStyle(document.documentElement).getPropertyValue('--side').trim();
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
  let connect = false; // something the user can fix in Ajustes → Proveedores
  if (h?.disabled) msg = t('hooks.disabled');
  else if (h?.state === 'missing') [msg, connect] = [t('hooks.missing'), true];
  else if (h?.state === 'partial') [msg, connect] = [t('hooks.partial', { list: (h.missing || []).join(', ') }), true];
  else if (h?.state === 'unknown') msg = t('hooks.unknown');
  // Someone who only uses another tool does not need the Claude Code hooks.
  const cx = h?.codex;
  if (h?.state === 'missing' && ['codex', 'gemini-cli', 'copilot-cli'].some((id) => h[id]?.installed)) msg = '';
  if (!msg && cx?.installed) {
    if (cx.disabled) msg = t('hooks.codex_disabled');
    else if (cx.state === 'review') msg = t('hooks.codex_review');
    else if (cx.state === 'partial') [msg, connect] = [t('hooks.codex_partial', { list: cx.missing.join(', ') }), true];
  }
  let b = $('hooks-banner');
  if (!msg) { if (b) b.hidden = true; return; }
  if (!b) {
    b = el('div', { id: 'hooks-banner', class: 'banner warn', role: 'alert' });
    $('main').prepend(b);
  }
  b.replaceChildren(el('span', { text: msg }));
  if (connect && S.local) b.append(' ', el('a', { class: 'btn small primary', href: '#/ajustes/proveedores', text: t('providers.connect') }));
  b.hidden = false;
}

// Providers panel: only the providers registered in this build (api/providers), their
// connection state, the capabilities each adapter declares and "Mostrar en el panel". Hiding a
// provider is a display preference saved in config.json: its events are still received and stored.
// How each provider's hooks are read from api/hooks, and what to know after connecting it.
const HOOKS = {
  'claude-code': { state: () => S.hooks, after: 'providers.after' },
  codex: { state: () => S.hooks?.codex, after: 'providers.after_codex' },
  'gemini-cli': { state: () => S.hooks?.['gemini-cli'], after: 'providers.after_slow' },
  'copilot-cli': { state: () => S.hooks?.['copilot-cli'], after: 'providers.after_slow' },
};
function lastEventOf(id) {
  let m = 0;
  for (const s of S.sessions.values()) if (s.provider === id && s.last_event_at > m) m = s.last_event_at;
  return m;
}
function hooksLine(id) {
  const h = HOOKS[id].state();
  if (!h) return t('providers.hooks.unknown');
  if (h.disabled) return t({ codex: 'providers.hooks.codex_disabled', 'claude-code': 'providers.hooks.disabled' }[id] || 'providers.hooks.off');
  if (h.state === 'partial') return t('providers.hooks.partial', { list: (h.missing || []).join(', ') });
  return t('providers.hooks.' + (['ok', 'missing', 'review'].includes(h.state) ? h.state : 'unknown'));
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
// connectView has the buttons that connect or disconnect a provider. The change is shown first and
// only happens after the confirmation. A phone sees the state but cannot change it.
function connectView(p, hooks) {
  const h = hooks.state();
  const found = S.hooks?.detected?.[p.id];
  const box = el('div', { class: 'connect' });
  if (h?.state === 'missing' && !found) {
    box.append(el('p', { class: 'hint', text: t('providers.not_found', { name: p.name }) }));
    return box;
  }
  if (!S.local) return box;
  const change = (remove, key, cls) => {
    const row = el('div', {});
    const btn = el('button', { type: 'button', class: 'btn small ' + cls, text: t(key), onclick: async () => {
      btn.disabled = true;
      try {
        const { text } = await changeHooks({ provider: p.id, remove });
        const more = remove ? t('providers.disconnect_note') : t(hooks.after);
        confirmRow(row, more + '\n\n' + text, t(remove ? 'providers.disconnect_yes' : 'providers.connect_yes'), async () => {
          try {
            await changeHooks({ provider: p.id, remove, apply: true });
            toast(t(remove ? 'providers.disconnected' : 'providers.connected', { name: p.name }));
          } catch (e) { toast(t('providers.connect_error', { reason: e.message }), true); }
          await loadHooks();
          renderProviders();
        });
      } catch (e) { toast(t('providers.connect_error', { reason: e.message }), true); } finally { btn.disabled = false; }
    } });
    row.append(btn);
    return row;
  };
  if (h?.state === 'missing') box.append(el('p', { class: 'hint', text: t('providers.found') }));
  if (h?.state === 'missing' || h?.state === 'partial') box.append(change(false, h.state === 'partial' ? 'providers.complete' : 'providers.connect', 'primary'));
  if (p.id === 'codex' && h?.state === 'review') box.append(el('p', { text: t('providers.codex_steps') }));
  if (h?.installed) box.append(change(true, 'providers.disconnect', 'ghost'));
  return box;
}
async function changeHooks(body) {
  const r = await localJSON('api/hooks', body);
  if (!r.ok) throw new Error((await r.text()).trim());
  return r.json();
}
function providerCard(p) {
  const last = lastEventOf(p.id);
  const kv = (k, v) => [el('dt', { text: t(k) }), el('dd', { text: v })];
  const show = el('input', { type: 'checkbox', checked: !S.hiddenProv.has(p.id), onchange: (e) => setProviderShown(p.id, e.target.checked, e.target) });
  const sources = [...new Set(Object.values(p.capabilities || {}).map((c) => c.source).filter(Boolean))];
  let install = null;
  const hooks = HOOKS[p.id];
  if (hooks) {
    install = connectView(p, hooks);
  }
  return el('section', { class: 'provider' },
    el('h3', {}, head(p.color, 'busy'), el('span', { text: p.name }), providerBadge(p.id)),
    el('dl', { class: 'kv' },
      kv('providers.status', t('providers.status.' + p.status)),
      p.tested_versions?.length ? kv('providers.tested', p.tested_versions.join(', ')) : null,
      hooks ? kv('providers.hooks', hooksLine(p.id)) : null,
      p.id in HOOKS ? [el('dt', { text: t('limits.title') }), limitsView(p.id)] : null,
      kv('providers.last_event', last ? ago(last) : t('providers.no_events'))),
    el('label', { class: 'check' }, show, ' ', t('providers.show')),
    el('p', { class: 'hint', text: t('providers.show_hint') }),
    install,
    el('details', { class: 'more' }, el('summary', { text: t('providers.capabilities') }),
      capabilityList(p),
      sources.length ? el('p', { class: 'hint', text: t('providers.verified', { source: sources.join(' · ') }) }) : null,
      S.controlEnabled ? null : el('p', { class: 'hint', text: t('providers.control_off') })));
}
// ---------- usage limits ----------
// Only what each tool reports (api/limits). No number is shown when there is none, or when its
// window was already reset.
async function loadLimits() {
  try {
    const r = await fetch('api/limits', { cache: 'no-store' });
    if (r.ok) S.limits = await r.json();
  } catch { /* the panel keeps saying there is no data */ }
}
async function askCodexLimits(btn) {
  btn.disabled = true;
  try {
    const r = await fetch('api/limits/codex', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}' });
    if (!r.ok) throw new Error((await r.text()).trim());
    await loadLimits();
    renderProviders();
  } catch (e) {
    toast(t('limits.error', { reason: e.message }), true);
    btn.disabled = false;
  }
}
const nsDate = (ns) => new Date(ns / 1e6).toLocaleString(document.documentElement.lang || 'es', { weekday: 'short', hour: '2-digit', minute: '2-digit' });
function windowName(min) {
  if (!min) return t('limits.window');
  return min % 1440 === 0 ? t('limits.days', { n: min / 1440 }) : t('limits.hours', { n: Math.round(min / 6) / 10 });
}
function limitsView(id) {
  const l = S.limits?.[id];
  const lines = [];
  const now = Date.now() / 1000;
  for (const w of l?.reading?.windows || []) {
    if (w.resets_at && w.resets_at <= now) { lines.push(t('limits.was_reset', { window: windowName(w.minutes) })); continue; }
    const used = t('limits.used', { window: windowName(w.minutes), pct: Math.round(w.used_percent) });
    lines.push(w.resets_at ? used + ' · ' + t('limits.resets', { when: nsDate(w.resets_at * 1e9) }) : used);
  }
  if (lines.length) lines.push(t('limits.read_at', { when: ago(l.reading.read_at) }));
  if (l?.hit_at) lines.push(t(l.hit_over ? 'limits.hit_past' : 'limits.hit', { when: nsDate(l.hit_at) }));
  const box = el('dd', {}, ...(lines.length ? lines : [t('limits.none')]).map((x) => el('div', { text: x })));
  if (id === 'codex' && S.local) box.append(el('button', { type: 'button', class: 'btn small', text: t('limits.ask_codex'), title: t('limits.ask_codex_hint'), onclick: (e) => askCodexLimits(e.currentTarget) }));
  if (id === 'claude-code' && !l?.reading) box.append(el('div', { class: 'hint', text: t('limits.claude_how', { cmd: S.cmd }) }));
  return box;
}

function renderProviders() {
  const list = [...S.providers.values()];
  $('providers-list').replaceChildren(...(list.length ? list.map(providerCard) : [el('p', { class: 'empty', text: t('providers.none') })]));
}

// Phone access (Ajustes → Celular; only on this PC, when Huddle runs with --lan): pairing with a
// QR, the access code, linked devices and a way to disconnect one or change the code. The server
// refuses these calls from the LAN.
async function lanCall(method, path, body) {
  const r = await fetch(path, method === 'GET' ? { cache: 'no-store' }
    : { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body || {}) });
  if (!r.ok) {
    const err = new Error(path + ' ' + r.status);
    err.status = r.status;
    throw err;
  }
  return r.json();
}
async function loadLAN() {
  try { S.lan = await lanCall('GET', 'api/lan'); } catch { S.lan = null; }
}
function lanOff() {
  return el('div', { class: 'note' },
    el('p', { text: t('lan.off') }),
    el('p', { text: t('lan.off_how') }),
    el('pre', { text: 'huddlew.exe app --lan' }));
}
function renderLAN() {
  const box = $('lan-body');
  if (!box || settingsKind() !== 'phone') return;
  // On a phone the section only explains: pairing another phone is done from the PC.
  if (!S.local) { box.replaceChildren(el('p', { class: 'note', text: t('lan.phone_view') })); return; }
  if (!S.lan) { box.replaceChildren(el('p', { class: 'hint', text: t('lan.load_error') })); return; }
  if (!S.lan.enabled) { box.replaceChildren(lanOff()); return; }
  const devs = S.lan.devices || [];
  const rows = devs.length ? devs.map((v) => el('li', { class: 'lan-dev' },
    el('span', { text: t('lan.device', { agent: v.agent || t('lan.unknown_device'), ip: v.ip, d: ago(v.created * 1e9) }) }),
    el('button', { type: 'button', class: 'btn ghost small', text: t('lan.revoke'), onclick: () => revokeLAN(v.id) })))
    : [el('li', { class: 'empty', text: t('lan.none') })];
  box.replaceChildren(
    el('section', { class: 'lan-part' },
      el('h3', { text: t('pair.title') }),
      el('p', { class: 'hint', text: t('pair.intro') }),
      el('div', { id: 'pair-box', class: 'pair-box' })),
    el('section', { class: 'lan-part' },
      el('h3', { text: t('lan.code_title') }),
      el('p', {}, el('strong', { class: 'lan-code', text: S.lan.code })),
      el('p', { class: 'hint', text: t('lan.rotate_hint') }),
      el('div', {}, el('button', { type: 'button', class: 'btn', text: t('lan.rotate'), onclick: rotateLAN }))),
    el('section', { class: 'lan-part' },
      el('h3', { text: t('lan.devices', { n: devs.length }) }),
      el('ul', { class: 'lan-devs' }, rows)));
  renderPair();
}
// Changing the code or disconnecting a device also invalidates the QR on screen (S4).
async function rotateLAN() {
  try {
    const r = await lanCall('POST', 'api/lan/rotate');
    S.lan.code = r.code;
    stopPair();
    renderLAN();
    toast(t('lan.rotated', { code: r.code }));
  } catch { toast(t('lan.error'), true); }
}
async function revokeLAN(id) {
  try {
    await lanCall('POST', 'api/lan/revoke', { id });
    stopPair();
    await loadLAN();
    renderLAN();
    toast(t('lan.revoked'));
  } catch { toast(t('lan.error'), true); }
}

// ---------- "Conectar un celular": one-time QR ----------
// POST api/lan/pair returns {expires_at, options: [{addr, url, modules}]}: one option per private
// address of this PC, all with the same one-time token. modules are the rows of the QR matrix
// ('1' = dark module, no quiet zone); the QR is drawn here with DOM APIs, never from server HTML.
const SVG_NS = 'http://www.w3.org/2000/svg';
const QR_QUIET = 4; // modules of white border required around a QR code
function validQR(o) {
  const m = o?.modules;
  return typeof o?.url === 'string' && Array.isArray(m) && m.length >= 21 && m.length <= 177 &&
    m.every((row) => typeof row === 'string' && row.length === m.length && /^[01]+$/.test(row));
}
function svgEl(tag, attrs) {
  const e = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
}
function qrSVG(modules, label) {
  const n = modules.length, size = n + 2 * QR_QUIET;
  let d = '';
  modules.forEach((row, y) => {
    for (let x = 0; x < n;) {
      if (row[x] !== '1') { x++; continue; }
      let w = 1;
      while (x + w < n && row[x + w] === '1') w++;
      d += `M${x + QR_QUIET} ${y + QR_QUIET}h${w}v1h-${w}z`;
      x += w;
    }
  });
  const svg = svgEl('svg', { viewBox: `0 0 ${size} ${size}`, width: 240, height: 240, 'shape-rendering': 'crispEdges', role: 'img', 'aria-label': label, class: 'qr' });
  // Black on white in every theme: scanners need the contrast, and the white border is the quiet zone.
  svg.append(svgEl('rect', { x: 0, y: 0, width: size, height: size, fill: '#ffffff' }), svgEl('path', { d, fill: '#000000' }));
  return svg;
}
const pairLeftMs = (p) => p.expires * 1000 - (Date.now() + S.skewMs);
function countdownText(p) {
  const s = Math.max(0, Math.ceil(pairLeftMs(p) / 1000));
  return t('pair.expires_in', { time: `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}` });
}
function renderPair() {
  const box = $('pair-box');
  if (!box) return;
  const p = S.pair;
  const ready = !!p?.options;
  const button = (primary) => el('button', { type: 'button', class: 'btn' + (primary ? ' primary' : ''), disabled: !!p?.loading, text: t(ready ? 'pair.again' : 'pair.button'), onclick: requestPair });
  if (!p) { box.replaceChildren(button(true)); return; }
  if (p.loading) { box.replaceChildren(el('p', { class: 'hint', role: 'status', text: t('pair.loading') }), button(true)); return; }
  if (p.error) {
    box.replaceChildren(p.error === 'off' ? lanOff() : el('p', { class: 'note', role: 'status', text: t(p.error === 'empty' ? 'pair.empty' : 'pair.error') }), button(true));
    return;
  }
  const opt = p.options[p.sel] || p.options[0];
  const parts = [];
  if (p.options.length > 1) {
    const select = el('select', { id: 'pair-addr', onchange: (e) => { p.sel = Number(e.target.value) || 0; renderPair(); $('pair-addr')?.focus(); } },
      p.options.map((o, i) => el('option', { value: String(i), selected: i === p.sel, text: o.addr || o.url })));
    parts.push(el('label', { class: 'field' }, el('span', { text: t('pair.address') }), select));
  }
  if (p.expired) {
    parts.push(el('p', { class: 'note', role: 'status', text: t('pair.expired') }));
  } else {
    parts.push(
      el('figure', { class: 'qr-wrap' }, qrSVG(opt.modules, t('pair.qr_label')),
        el('figcaption', {}, el('span', { class: 'hint', text: t('pair.url_hint') }), el('code', { class: 'qr-url', text: opt.url }))),
      el('p', { class: 'meta', id: 'pair-countdown', text: countdownText(p) }));
  }
  parts.push(el('div', { class: 'row-actions' }, button(p.expired)));
  box.replaceChildren(...parts);
}
async function requestPair() {
  stopPairTimer();
  S.pair = { loading: true };
  renderPair();
  let next;
  try {
    const d = await lanCall('POST', 'api/lan/pair');
    const options = (Array.isArray(d?.options) ? d.options : []).filter(validQR);
    next = options.length
      ? { expires: Number(d.expires_at) || 0, options, sel: 0, known: new Set((S.lan?.devices || []).map((v) => v.id)) }
      : { error: 'empty' };
  } catch (e) {
    next = { error: e.status === 409 ? 'off' : 'fail' };
  }
  if (settingsKind() !== 'phone') return; // the user left Ajustes → Celular meanwhile
  S.pair = next;
  renderPair();
  if (next.options) startPairTimer();
  $('pair-box')?.querySelector('.row-actions button, button')?.focus();
}
// Every second: the countdown (and "expired" at zero; no new QR is made on its own). Every 3 s
// the device list is read again, so a phone that used the QR shows up and the QR goes away.
let pairTimer = 0;
function startPairTimer() {
  stopPairTimer();
  let tick = 0;
  pairTimer = setInterval(async () => {
    const p = S.pair;
    if (!p?.options || p.expired) { stopPairTimer(); return; }
    if (pairLeftMs(p) <= 0) { p.expired = true; stopPairTimer(); renderPair(); return; }
    const c = $('pair-countdown');
    if (c) c.textContent = countdownText(p);
    if (++tick % 3) return;
    await loadLAN();
    if (S.pair !== p) return;
    if ((S.lan?.devices || []).some((v) => !p.known.has(v.id))) {
      stopPair();
      renderLAN();
      toast(t('pair.done'));
    }
  }, 1000);
}
function stopPairTimer() { clearInterval(pairTimer); pairTimer = 0; }
function stopPair() { stopPairTimer(); S.pair = null; }

// ---------- router ----------
// Screens are chosen by the URL hash, so Back/Forward and links work: #/inicio, #/sesiones,
// #/sesiones/<session_id>[/<agent_id>], #/actividad, #/tareas, #/ajustes, #/ajustes/<section>. The old
// #providers (used by the tray) opens Ajustes → Proveedores; anything unknown goes to Inicio.
const ROUTE = { home: '#/inicio', sessions: '#/sesiones', activity: '#/actividad', tasks: '#/tareas', settings: '#/ajustes' };
const LEGACY_PROVIDERS = '#providers';
const PROVIDERS_ROUTE = '#/ajustes/proveedores';
const sectionEl = (slug) => document.querySelector(`[data-section="${CSS.escape(slug)}"]`);
// settingsKind is the open Ajustes section by its stable kind (providers, phone, backup, updates,
// help), or null when another screen is shown.
function settingsKind() {
  return S.route?.name === 'settings' && S.route.section ? sectionEl(S.route.section)?.dataset.kind || null : null;
}
function parseRoute(hash) {
  if (hash === '' || hash === '#' || hash === '#/') return { name: 'home' };
  if (!hash.startsWith('#/')) return null;
  let parts;
  try { parts = hash.slice(2).split('/').map(decodeURIComponent); } catch { return null; }
  for (const [name, prefix] of Object.entries(ROUTE)) {
    if (hash === prefix) return { name };
    if (!hash.startsWith(prefix + '/')) continue;
    const rest = parts.slice(1);
    if (name === 'sessions' && rest[0] && rest.length <= 2) return { name: 'session', sid: rest[0], aid: rest[1] || '' };
    if (name === 'settings' && rest.length === 1 && rest[0] && sectionEl(rest[0])) return { name: 'settings', section: rest[0] };
  }
  return null;
}
function setCurrent(nodes, isCurrent) {
  nodes.forEach((n) => { if (isCurrent(n)) n.setAttribute('aria-current', 'page'); else n.removeAttribute('aria-current'); });
}
function applyRoute(focus) {
  if (location.hash === LEGACY_PROVIDERS) history.replaceState(null, '', PROVIDERS_ROUTE);
  let r = parseRoute(location.hash);
  if (!r) { history.replaceState(null, '', ROUTE.home); r = { name: 'home' }; }
  // Tareas and Ajustes are always the real ones. The app can also open a real session (a notice).
  if (DEMO && (r.name === 'tasks' || r.name === 'settings' || (r.name === 'session' && !S.sessions.has(r.sid)))) { location.replace('./' + location.hash); return; }
  const wasPhone = settingsKind() === 'phone';
  const inSessions = WIDE.matches && S.route?.name === 'session' && r.name === 'session';
  S.route = r;
  if (wasPhone && settingsKind() !== 'phone') stopPair();
  if (r.name !== 'session') S.detail = null;
  document.querySelectorAll('[data-screen]').forEach((sc) => { sc.hidden = sc.dataset.screen !== r.name && !(WIDE.matches && r.name === 'session' && sc.dataset.screen === 'sessions'); });
  $('main').dataset.route = r.name;
  const navName = r.name === 'session' ? 'sessions' : r.name;
  setCurrent(document.querySelectorAll('[data-route]'), (a) => a.dataset.route === navName);
  if (r.name === 'settings') showSettings();
  if (r.name === 'tasks') loadTasks();
  render();
  // Beside the list, choosing another session keeps the list where it was.
  if (inSessions) document.querySelector('[data-screen="session"]').scrollTop = 0; else $('main').scrollTop = 0;
  if (focus) {
    const h = r.name === 'settings' && r.section
      ? sectionEl(r.section)?.querySelector('.section-title')
      : document.querySelector(`[data-screen="${r.name}"] .screen-title`);
    h?.focus({ preventScroll: inSessions });
  }
}
// Ajustes: without a section it is the list of sections; with one, the list stays beside it on
// a wide screen and gives way to a "back" link on a phone.
function showSettings() {
  const slug = S.route.section || '';
  $('settings').classList.toggle('has-section', !!slug);
  document.querySelectorAll('[data-section]').forEach((sec) => { sec.hidden = sec.dataset.section !== slug; });
  setCurrent(document.querySelectorAll('[data-section-link]'), (a) => a.dataset.sectionLink === slug);
  enterSection(settingsKind());
}
async function enterSection(kind) {
  switch (kind) {
    case 'providers':
      renderProviders();
      await Promise.all([loadHooks(), loadUI(), loadLimits()]);
      if (settingsKind() === 'providers') renderProviders();
      break;
    case 'phone':
      renderLAN();
      if (S.local) { await loadLAN(); renderLAN(); }
      break;
    case 'backup':
      $('maint').hidden = !S.local;
      $('maint-pc-only').hidden = S.local;
      if (S.local) await loadBackups();
      break;
    case 'notify':
      await loadNotify();
      break;
    case 'sharing':
      await loadTasks();
      if (!$('kinds').hidden) checkKinds();
      break;
    case 'doctor':
      $('doctor').hidden = !S.local;
      $('doctor-pc-only').hidden = S.local;
      break;
    case 'updates':
      renderUpdatesSection();
      await loadUpdate();
      break;
    case 'help':
      renderHelp();
      $('feedback').hidden = !S.local;
      $('feedback-pc-only').hidden = S.local;
      break;
  }
}

// startDemo fills the table with the example; runDemo keeps it moving.
async function startDemo() {
  $('demo-banner').hidden = false;
  $('help-btn').hidden = true;
  document.querySelector('[data-route="settings"]').hidden = true;
  await loadProviders().catch(console.error); // names and colors
  demo = createDemo(t, () => Date.now() * 1e6);
  S.limits = demo.limits();
  setConn('demo');
  replaceAll(demo.snapshot());
}
function runDemo() {
  setInterval(() => { if (!document.hidden) demo.step().forEach(applyUpdate); }, DEMO_STEP_MS);
  setInterval(() => { if (!document.hidden) scheduleRender(); }, 1000);
}

async function init() {
  const lang = pickLang();
  try { dict = await (await fetch(`i18n/${lang}.json`)).json(); } catch { dict = await (await fetch('i18n/es.json')).json(); }
  document.documentElement.lang = lang;
  applyI18n();

  let th = 'auto';
  try { th = localStorage.getItem('huddle.theme') || th; } catch { /* default */ }
  applyTheme(THEMES.includes(th) ? th : 'auto');
  $('theme-btn').addEventListener('click', () => applyTheme(THEMES[(THEMES.indexOf(document.documentElement.dataset.theme) + 1) % 3]));
  $('backup-btn').addEventListener('click', backupNow);
  $('notify-on').addEventListener('change', (ev) => saveNotify({ on: ev.target.checked }));
  $('notify-sample').addEventListener('click', () => saveNotify({ sample: true }));
  $('order-form').addEventListener('submit', sendOrder);
  $('home-more').open = moreOpen('huddle.more_home');
  rememberMore($('home-more'), 'huddle.more_home');
  $('order-kind').addEventListener('change', orderKind);
  $('sharing-on').addEventListener('change', (ev) => setSharing(ev.target.checked));
  $('doctor-btn').addEventListener('click', () => runDoctor());
  document.querySelectorAll('[data-feedback]').forEach((b) => b.addEventListener('click', () => openFeedback(b.dataset.feedback)));
  $('diag-btn').addEventListener('click', exportDiagnostics);
  loadDismissed();
  window.addEventListener('storage', (ev) => { if (Object.values(DISMISS_KEYS).includes(ev.key)) { loadDismissed(); scheduleRender(); } });
  let sf = 'working';
  try { sf = localStorage.getItem('huddle.sfilter') || sf; } catch { /* default */ }
  setSessionFilter(sf);
  document.querySelectorAll('[data-sfilter]').forEach((b) => b.addEventListener('click', () => { setSessionFilter(b.dataset.sfilter); render(); }));
  document.querySelectorAll('[data-feed]').forEach((b) => b.addEventListener('click', () => {
    S.feed = b.dataset.feed;
    document.querySelectorAll('[data-feed]').forEach((x) => {
      x.classList.toggle('active', x === b);
      x.setAttribute('aria-pressed', String(x === b));
    });
    renderTimeline();
  }));
  document.querySelectorAll('#update-banner [data-update-action]').forEach((b) => b.addEventListener('click', () => updateAction(b.dataset.updateAction)));
  await loadHealth(); // first: Ajustes shows different things on this PC and on a phone
  if (DEMO) await startDemo(); else sendHidden();
  window.addEventListener('hashchange', () => applyRoute(true));
  WIDE.addEventListener('change', () => applyRoute(false));
  applyRoute(false);
  if (DEMO) { runDemo(); return; }

  await Promise.all([loadProviders().then(renderHooks).catch(console.error), loadDiagnostics(), loadHooks(), loadUI(), loadUpdate(), loadTasks(), loadLimits()]);
  try { await loadSnapshot(); } catch (e) { console.error(e); }
  connect();
  if (S.route.name === 'settings') showSettings(); // again, now that the providers are loaded
  setInterval(() => { if (!document.hidden) scheduleRender(); }, 1000);
  setInterval(async () => { if (!document.hidden) { await Promise.all([loadDiagnostics(), loadUpdate()]); scheduleRender(); } }, 30000);
  setInterval(() => { if (!document.hidden) { loadHooks(); loadLimits(); } }, 60000);
}

init();
