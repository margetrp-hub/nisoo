import test from 'node:test';
import assert from 'node:assert/strict';
import { partnerAvatarSeed, partnerPresenceState } from '../src/components/partnerAvatarModel.ts';

test('same platform different accounts get different avatars', () => {
  const a = partnerAvatarSeed({ id: 'claude-a', name: 'Claude A', platform: 'claude', account: 'acct-a' });
  const b = partnerAvatarSeed({ id: 'claude-b', name: 'Claude B', platform: 'claude', account: 'acct-b' });
  assert.notDeepEqual([a.hueA, a.hueB, a.angle], [b.hueA, b.hueB, b.angle]);
});

test('seed is deterministic across calls', () => {
  const a = partnerAvatarSeed({ id: 'hajimi', name: '哈吉米', platform: 'gemini' });
  const b = partnerAvatarSeed({ id: 'hajimi', name: '哈吉米', platform: 'gemini' });
  assert.deepEqual(a, b);
});

test('presence four states', () => {
  assert.equal(partnerPresenceState({ status: 'resident' }), 'online');
  assert.equal(partnerPresenceState({ status: 'working' }), 'working');
  assert.equal(partnerPresenceState({ activeTaskCount: 2 }), 'working');
  assert.equal(partnerPresenceState({ status: 'rate_limited' }), 'cooldown');
  assert.equal(partnerPresenceState({ lifecycleTier: 'archived' }), 'invalid');
  assert.equal(partnerPresenceState({ status: 'expired' }), 'invalid');
});
