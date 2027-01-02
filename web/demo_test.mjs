// Run by dismiss_test.go with node.
import assert from 'node:assert/strict';
import { createDemo } from './demo.mjs';

let clock = 1e18;
const demo = createDemo((k) => k, () => clock);
const first = demo.snapshot();
assert.equal(first.requests.length, 1, 'someone needs you from the start');
assert.equal(first.sessions.filter((s) => s.state === 'ended').length, 1);
assert.ok(first.recent.every((e, i, all) => e.hook_ts <= clock && (!i || all[i - 1].hook_ts >= e.hook_ts)), 'newest first, none in the future');

// The story goes on by itself, but a request stays until it is answered.
const open = new Map(first.requests.map((q) => [q.id, q]));
const play = (steps) => {
  let n = 0;
  for (let i = 0; i < steps; i++) {
    clock += 3.5e9;
    for (const m of demo.step()) {
      n++;
      assert.ok(m.project && m.session && m.event && m.agents.length);
      for (const [id, q] of open) if (q.session_id === m.session.session_id) open.delete(id);
      for (const q of m.requests) open.set(q.id, q);
      for (const q of m.requests) assert.match(m.agents.find((a) => a.agent_id === q.agent_id).state, /^waiting_/);
    }
  }
  return n;
};
assert.ok(play(100) > 50);
assert.deepEqual([...open.values()].map((q) => q.session_id).sort(), ['api', 'mobile']);
assert.ok(open.has(first.requests[0].id));

const [m] = demo.answer('mobile');
assert.equal(m.requests.length, 0);
assert.equal(m.agents[0].state, 'working');
assert.deepEqual(demo.answer('mobile'), []);
open.clear();
play(30);
const again = demo.snapshot().requests.find((q) => q.session_id === 'mobile');
assert.equal(again.kind, 'permission', 'the next request is another one');
assert.ok(demo.snapshot().recent.length <= 200);
console.log('ok');
