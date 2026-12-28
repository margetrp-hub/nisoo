import assert from 'node:assert/strict';
import test from 'node:test';
import { filterPartners, formatDuration, ledgerStateLabel, parseLedgerDetail, sortPartners } from '../src/lib/partners-core.ts';

const ps = [
  { id: 'a', name: 'Muse A', capabilities: ['code'], available: true, inFlight: 0 },
  { id: 'b', name: 'Muse B', capabilities: ['review'], available: false, inFlight: 1 },
];
test('partner filter by query and capability', () => {
  assert.deepEqual(filterPartners(ps, 'review', '').map(p => p.id), ['b']);
  assert.deepEqual(filterPartners(ps, '', 'code').map(p => p.id), ['a']);
  assert.deepEqual(filterPartners(ps, 'zzz', ''), []);
});
test('pinned then recent ordering', () => {
  assert.deepEqual(sortPartners(ps, ['b'], []).map(p => p.id), ['b', 'a']);
  assert.deepEqual(sortPartners(ps, [], ['b', 'a']).map(p => p.id), ['b', 'a']);
});
test('ledger labels and detail parsing', () => {
  assert.equal(ledgerStateLabel('waiting_human'), '等你拍板');
  assert.equal(ledgerStateLabel('completed'), '已记账');
  assert.equal(ledgerStateLabel('cancelled'), '已打回');
  assert.deepEqual(parseLedgerDetail({ resultSummary: '{"usage":null}' }), { usage: null });
  assert.deepEqual(parseLedgerDetail({ resultSummary: 'broken' }), {});
  assert.equal(formatDuration(41592), '41.6s');
});
