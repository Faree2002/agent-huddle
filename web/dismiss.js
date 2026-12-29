// What the user chose not to see: hidden sessions and dismissed notices. Pure functions, no DOM
// and no network. It is a display choice kept on this device: the agents are never touched and
// their events are still received and stored.

export const MAX_IDS = 500;

// parseIds reads a saved list. Anything invalid counts as nothing hidden.
export function parseIds(raw) {
  let list;
  try { list = JSON.parse(raw); } catch { return new Set(); }
  if (!Array.isArray(list)) return new Set();
  return new Set(list.filter((x) => typeof x === 'string' && x).slice(-MAX_IDS));
}
export function withId(ids, id) {
  return new Set([...withoutId(ids, id), id].slice(-MAX_IDS));
}
export function withoutId(ids, id) {
  return new Set([...ids].filter((x) => x !== id));
}

// noticeKey identifies one problem: stable while it lasts, different when it happens again.
export function noticeKey(i) {
  switch (i.kind) {
    case 'request': return `request:${i.q.id}`;
    case 'lost': return `lost:${i.sid}:${i.ended || 0}`;
    case 'api': return `api:${i.sid}:${i.aid}:${i.a.state_since}`;
    default: return `${i.kind}:${i.sid}:${i.aid}:${i.a?.last_failed_tool || ''}`;
  }
}

// keepCurrent forgets the dismissed notices whose problem ended, so a repeat is announced.
export function keepCurrent(dismissed, items) {
  const now = new Set(items.map(noticeKey));
  return new Set([...dismissed].filter((k) => now.has(k)));
}

// splitNotices leaves out the sessions that are not visible and separates the dismissed notices.
export function splitNotices(items, dismissed, visible) {
  const out = { shown: [], dismissed: [] };
  for (const i of items) if (visible(i.sid)) out[dismissed.has(noticeKey(i)) ? 'dismissed' : 'shown'].push(i);
  return out;
}
