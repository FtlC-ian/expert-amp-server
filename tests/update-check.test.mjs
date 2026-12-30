import {test} from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

const context = vm.createContext({});
vm.runInContext(fs.readFileSync(new URL('../cmd/server/web/update-check.js', import.meta.url), 'utf8') + ';globalThis.check = UpdateCheck;', context);
const {compare} = context.check;

test('stable release comparator orders numeric components without precision loss', () => {
  for (const [a, b, expected] of [
    ['v0.5.4', 'v0.5.3', 1], ['v0.5.3', 'v0.5.3', 0], ['v0.5.2', 'v0.5.3', -1],
    ['v0.10.0', 'v0.9.99', 1], ['v1.0.0', 'v0.99.99', 1], ['v0.0.0', 'v0.0.1', -1],
    ['v1.9007199254740993.0', 'v1.9007199254740992.0', 1],
  ]) assert.equal(compare(a, b), expected, `${a} versus ${b}`);
});

test('only exact vMAJOR.MINOR.PATCH releases can participate in comparison', () => {
  for (const invalid of [null, undefined, 5, {}, '', 'dev', 'ci-123abc', '0.5.3', 'V0.5.3',
    'v0.5', 'v0.5.3.0', 'v00.5.3', 'v0.05.3', 'v0.5.03', 'v0.5.3-rc.1', 'v0.5.3-dirty',
    'v0.5.3-2-gabcdef', 'v0.5.3+build', ' v0.5.3', 'v0.5.3\n', 'v-1.5.3']) {
    assert.equal(compare(invalid, 'v0.5.3'), null, String(invalid));
    assert.equal(compare('v0.5.3', invalid), null, String(invalid));
  }
});
