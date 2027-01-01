import assert from 'node:assert/strict';
import { mock } from 'node:test';
import { syncer, follow } from './live.mjs';

const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); };

// An update that arrives while an older snapshot is on its way is not lost.
{
  let state = '';
  const answers = [];
  const s = syncer({
    fetchSnapshot: () => new Promise((ok, no) => answers.push({ ok, no })),
    replace: (x) => { state = x; },
    apply: (m) => { state = m; },
  });
  let p = s.load();
  s.update('finished');
  assert.equal(state, 'finished');
  answers[0].ok('working');
  await p;
  assert.equal(state, 'finished');

  // Two at once: the one asked for first does not win by arriving last.
  p = Promise.all([s.load(), s.load()]);
  answers[2].ok('new');
  await settle();
  answers[1].ok('old');
  await p;
  assert.equal(state, 'new');

  // One that fails leaves things as they were, and the next one starts clean.
  p = s.load();
  s.update('later');
  answers[3].no(new Error('down'));
  await assert.rejects(p);
  p = s.load();
  answers[4].ok('fresh');
  await p;
  assert.equal(state, 'fresh');
}

// The stream starts over when the browser gives up and when it goes silent.
{
  mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'] });
  const streams = [];
  const states = [];
  let synced = 0;
  let probed = 0;
  let broken = false;
  class Fake {
    constructor() { this.readyState = 1; this.on = {}; streams.push(this); }
    addEventListener(k, f) { this.on[k] = f; }
    close() { this.readyState = 2; }
  }
  const got = [];
  follow({
    open: () => new Fake(), onState: (s) => states.push(s), onUpdate: (m) => got.push(m),
    resync: async () => { synced++; if (broken) throw new Error('snapshot'); }, probe: async () => { probed++; },
  });
  const last = () => streams.at(-1);
  const wait = async (ms) => { mock.timers.tick(ms); await settle(); };
  last().on.hello();
  last().onmessage({ data: '{"a":1}' });
  assert.deepEqual([got, synced, states.at(-1)], [[{ a: 1 }], 1, 'live']);

  // A cut the browser handles: the same stream comes back and everything is read again.
  last().readyState = 0;
  last().onerror();
  await wait(10000);
  assert.deepEqual([streams.length, states.at(-1)], [1, 'down']);
  last().readyState = 1;
  last().on.hello();
  assert.deepEqual([synced, states.at(-1)], [2, 'live']);

  // An answer that was an error closes it for good.
  last().readyState = 2;
  last().onerror();
  await wait(3000);
  assert.deepEqual([streams.length, probed], [2, 1]);

  // Pings keep it; silence does not.
  last().on.hello();
  for (let i = 0; i < 6; i++) { await wait(25000); last().on.ping(); }
  assert.equal(streams.length, 2);
  await wait(65000);
  assert.equal(states.at(-1), 'down');
  await wait(3000);
  assert.equal(streams.length, 3);

  // Connected, but without a snapshot: try again instead of staying empty.
  const error = mock.method(console, 'error', () => {});
  broken = true;
  last().on.hello();
  await settle();
  error.mock.restore();
  await wait(3000);
  assert.equal(streams.length, 4);
  mock.timers.reset();
}
console.log('ok');
