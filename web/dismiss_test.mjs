// Run by TestDismissLogic (dismiss_test.go) with node. dismiss.js has no DOM, so it runs as is.
import assert from 'node:assert/strict';
import { MAX_IDS, parseIds, withId, withoutId, noticeKey, keepCurrent, splitNotices } from './dismiss.mjs';

// parseIds: whatever is in localStorage never breaks the UI.
for (const bad of [null, '', '{', '{}', '3', '"x"', 'null']) assert.deepEqual([...parseIds(bad)], [], String(bad));
assert.deepEqual([...parseIds('["a",1,null,"","b","a"]')], ['a', 'b']);

// withId / withoutId do not change their input, and the list is bounded: the oldest goes first.
const base = new Set(['a']);
assert.deepEqual([...withId(base, 'b')], ['a', 'b']);
assert.deepEqual([...withoutId(base, 'a')], []);
assert.deepEqual([...base], ['a']);
let big = new Set();
for (let i = 0; i <= MAX_IDS; i++) big = withId(big, 's' + i);
assert.equal(big.size, MAX_IDS);
assert.equal(big.has('s0'), false);
assert.equal(big.has('s' + MAX_IDS), true);

// noticeKey: the same problem keeps its key while it grows; a new one gets another key.
const req = (id) => ({ kind: 'request', sid: 's', aid: 'main', q: { id } });
assert.notEqual(noticeKey(req(1)), noticeKey(req(2)));
const api = (since) => ({ kind: 'api', sid: 's', aid: 'main', a: { state_since: since } });
assert.equal(noticeKey(api(5)), noticeKey(api(5)));
assert.notEqual(noticeKey(api(5)), noticeKey(api(9)));
const loop = (tool, n, aid = 'main') => ({ kind: 'loop', sid: 's', aid, ts: n, a: { last_failed_tool: tool, consecutive_failures: n } });
assert.equal(noticeKey(loop('Bash', 3)), noticeKey(loop('Bash', 8)));
assert.notEqual(noticeKey(loop('Bash', 3)), noticeKey(loop('Edit', 3)));
assert.notEqual(noticeKey(loop('Bash', 3)), noticeKey(loop('Bash', 3, 'sub')));
const lost = (sid, ended) => ({ kind: 'lost', sid, aid: 'main', ended });
assert.notEqual(noticeKey(lost('s', 1)), noticeKey(lost('z', 1)));
assert.notEqual(noticeKey(lost('s', 1)), noticeKey(lost('s', 2)));

// A dismissed problem that ended is forgotten, so it is announced if it happens again.
let dismissed = new Set([noticeKey(loop('Bash', 3)), noticeKey(req(1))]);
dismissed = keepCurrent(dismissed, [loop('Bash', 4), req(1)]);
assert.equal(dismissed.size, 2);
dismissed = keepCurrent(dismissed, [req(1)]);
assert.deepEqual([...dismissed], [noticeKey(req(1))]);

// splitNotices: hidden sessions give no notices; dismissed ones are counted, not lost.
const items = [req(1), req(2), { ...req(3), sid: 'hidden' }];
const out = splitNotices(items, dismissed, (sid) => sid !== 'hidden');
assert.deepEqual(out.shown, [items[1]]);
assert.deepEqual(out.dismissed, [items[0]]);
console.log('ok');
