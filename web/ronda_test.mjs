// Run by dismiss_test.go with node.
import assert from 'node:assert/strict';
import { seatPlan, seatAngles, labelAbove, MAX_SEATS } from './ronda.mjs';

const items = (kind, n) => Array.from({ length: n }, (_, i) => ({ sid: kind + i, kind }));
const shape = (seats) => seats.map((s) => `${s.kind}${s.sids.length}`).join(' ');

assert.equal(shape(seatPlan([])), '');
assert.equal(shape(seatPlan([...items('idle', 1), ...items('need', 1), ...items('busy', 2)])), 'need1 busy1 busy1 idle1');
assert.equal(shape(seatPlan(items('busy', 6))), 'busy1 busy1 busy1 busy1 busy1 busy1');
assert.equal(shape(seatPlan(items('busy', 9))), 'busy1 busy1 busy1 busy1 busy1 busy4');
assert.equal(shape(seatPlan([...items('need', 9), ...items('busy', 3), ...items('idle', 3)])), 'need1 need1 need1 need6 busy3 idle3');

// Nobody is lost or repeated, and the table is never overbooked.
for (let a = 0; a <= 8; a++) for (let b = 0; b <= 8; b++) for (let c = 0; c <= 8; c++) {
  const all = [...items('need', a), ...items('busy', b), ...items('idle', c)];
  const seats = seatPlan(all);
  assert.ok(seats.length <= MAX_SEATS, `${a} ${b} ${c}: ${seats.length} seats`);
  assert.deepEqual(seats.flatMap((s) => s.sids).sort(), all.map((x) => x.sid).sort(), `${a} ${b} ${c}`);
  assert.ok(seats.every((s) => s.sids.length > 0));
}
for (let n = 1; n <= MAX_SEATS; n++) assert.equal(new Set(seatAngles(n).map((x) => Math.round(x + 720) % 360)).size, n);
assert.deepEqual(seatAngles(1), [-90]);
// With three or four at the table, the labels of the upper sides go over the heads.
assert.deepEqual(seatAngles(3).map(labelAbove), [true, true, false]);
assert.deepEqual(seatAngles(4).map(labelAbove), [true, true, false, false]);
for (const n of [1, 5, 6]) assert.ok(!seatAngles(n).some(labelAbove));
console.log('ok');
