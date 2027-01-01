// Run by dismiss_test.go with node.
import assert from 'node:assert/strict';
import { plain, isEnvelope } from './text.mjs';

for (const [from, to] of [
  ['<summary>\n1. Primary Request and Intent:\n- **Overall:** listo\n</summary>', '1. Primary Request and Intent:\n- Overall: listo'],
  ['## Qué cambié\n\nEdité `web/app.js` y **dos** archivos.', 'Qué cambié\n\nEdité web/app.js y dos archivos.'],
  ['Mirá [el PR](https://example.com/1).', 'Mirá el PR.'],
  ['**uno** y **dos**', 'uno y dos'],
  // Code and things that only look like marks are kept.
  ['```js\n# no es título\na ** b\n```', '# no es título\na ** b'],
  ['```\n**cortado', '**cortado'],
  ['`**x**` y 2**3**2', '**x** y 2**3**2'],
  ['ignora **/web/** y usa <button>', 'ignora **/web/** y usa <button>'],
  ['a * b * c', 'a * b * c'],
  ['arr[0](x)', 'arr[0](x)'],
  ['', ''], [null, ''],
]) assert.equal(plain(from), to);
assert.ok(isEnvelope('<relay from="coordinator" session="x'));
for (const s of ['el <relay> no anda', '<button>', '', null]) assert.ok(!isEnvelope(s));
console.log('ok');
