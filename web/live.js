// What keeps the screen equal to the server: a snapshot, the updates that follow it and the
// connection that brings them. No DOM here, so that it can be tested with node.

// syncer joins snapshots and updates. fetchSnapshot returns a snapshot, or null when there is none to
// show; replace puts it in place of everything; apply adds one update to it.
// Updates that arrive while a snapshot is on its way are applied again on top of it: it may be older
// than them. When two snapshots overlap, only the last one asked for counts.
export function syncer({ fetchSnapshot, replace, apply }) {
  let asked = 0;
  let missed = null;
  return {
    update(m) { missed?.push(m); apply(m); },
    async load() {
      const n = ++asked;
      missed ||= [];
      let snap = null;
      try { snap = await fetchSnapshot(); } finally { if (!snap && n === asked) missed = null; }
      if (!snap || n !== asked) return;
      const again = missed;
      missed = null;
      replace(snap);
      again.forEach(apply);
    },
  };
}

const RETRY_MS = 3000;
const SILENCE_MS = 60000; // the server sends a ping every 25 s

// follow keeps a stream of updates open for as long as the page lives. open starts one (an
// EventSource); resync brings everything up to date each time it connects; probe runs before
// starting over, and is what tells a phone whose access was removed to sign in again.
export function follow({ open, onState, onUpdate, resync, probe }) {
  onState('connecting');
  const es = open();
  let heard = Date.now();
  let done = false;
  const startOver = () => {
    if (done) return;
    done = true;
    clearInterval(watch);
    es.close();
    onState('down');
    setTimeout(async () => {
      try { await probe(); } catch { /* still down: the next stream tells */ }
      follow({ open, onState, onUpdate, resync, probe });
    }, RETRY_MS);
  };
  // A phone that changes networks can keep a dead connection that never reports an error.
  const watch = setInterval(() => { if (Date.now() - heard > SILENCE_MS) startOver(); }, 5000);
  es.addEventListener('hello', async () => {
    heard = Date.now();
    onState('live');
    try { await resync(); } catch (e) { console.error(e); startOver(); }
  });
  es.addEventListener('ping', () => { heard = Date.now(); });
  es.onmessage = (ev) => {
    heard = Date.now();
    try { onUpdate(JSON.parse(ev.data)); } catch (e) { console.error(e); }
  };
  // The browser reconnects by itself after a cut, but not when the answer was an error.
  es.onerror = () => {
    if (done) return;
    onState('down');
    if (es.readyState === 2) startOver(); // closed
  };
}
