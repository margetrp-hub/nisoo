import test from 'node:test';
import assert from 'node:assert/strict';
import { buildChatTurns, turnDotsWindow, TURN_DOTS_MAX_VISIBLE } from '../src/components/chat/turnDots.ts';

const msg = (id, role, text) => ({ id, role, text, createdAt: 0 });

test('turns start at user messages, summaries are single-line truncated', () => {
  const turns = buildChatTurns([
    msg('a0', 'assistant', '开场白'),
    msg('u1', 'user', '帮我看看 **这份报告**\n第二行'),
    msg('a1', 'assistant', '好的'),
    msg('u2', 'user', ''),
    msg('u3', 'user', 'x'.repeat(60)),
  ]);
  assert.equal(turns.length, 3);
  assert.deepEqual(turns.map((t) => t.messageId), ['u1', 'u2', 'u3']);
  assert.equal(turns[0].summary, '帮我看看 这份报告 第二行');
  assert.equal(turns[1].summary, '（图片 / 附件）');
  assert.equal(turns[2].summary.length, 37);
  assert.ok(turns[2].summary.endsWith('…'));
});

test('window caps visible dots and follows the active turn', () => {
  assert.deepEqual(turnDotsWindow(5, 2), { start: 0, end: 5 });
  assert.deepEqual(turnDotsWindow(TURN_DOTS_MAX_VISIBLE, 0), { start: 0, end: TURN_DOTS_MAX_VISIBLE });
  const total = 200;
  for (const active of [0, 1, 50, 100, 199]) {
    const { start, end } = turnDotsWindow(total, active);
    assert.equal(end - start, TURN_DOTS_MAX_VISIBLE);
    assert.ok(start <= active && active < end, `active ${active} inside [${start}, ${end})`);
  }
  assert.deepEqual(turnDotsWindow(total, 0), { start: 0, end: TURN_DOTS_MAX_VISIBLE });
  assert.deepEqual(turnDotsWindow(total, 199), { start: total - TURN_DOTS_MAX_VISIBLE, end: total });
});
