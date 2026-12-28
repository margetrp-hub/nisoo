import assert from 'node:assert/strict';
import test from 'node:test';
import {
  detectMemoryImportFormat, folderUploadLabel, normalizeMemoryImportResult,
  normalizeOnboardingStatus, normalizePrivacyStatus, onboardingModeCards,
  onboardingReady, privacyRuleText,
} from '../src/lib/onboarding-core.ts';
import {
  formatCostEstimate, formatUsageTokens, ledgerBillingLine, ledgerItemBillingLine,
} from '../src/lib/partners-core.ts';

test('memory import format detection by content features', () => {
  const chatgpt = JSON.stringify([{
    title: 'hi', create_time: 1, conversation_id: 'x',
    mapping: { a: { message: { author: { role: 'user' }, content: { content_type: 'text', parts: ['你好'] } } } },
  }]);
  assert.equal(detectMemoryImportFormat(chatgpt, 'conversations.json').format, 'chatgpt');

  const claude = JSON.stringify([{
    uuid: 'u', name: 'chat',
    chat_messages: [{ sender: 'human', text: '你好' }, { sender: 'assistant', text: '你好呀' }],
  }]);
  assert.equal(detectMemoryImportFormat(claude).format, 'claude');

  const gemini = JSON.stringify([{
    header: 'Gemini Apps', title: 'Prompted 你好', products: ['Gemini Apps'], time: '2026-01-01',
  }]);
  assert.equal(detectMemoryImportFormat(gemini).format, 'gemini');

  const geminiParts = JSON.stringify({ contents: [{ role: 'user', parts: [{ text: 'hi' }] }, { role: 'model', parts: [{ text: 'yo' }] }] });
  assert.equal(detectMemoryImportFormat(geminiParts).format, 'gemini');

  assert.equal(detectMemoryImportFormat('Claude: 你好\n我：你好呀').format, 'claude');
  assert.equal(detectMemoryImportFormat('ChatGPT：你好').format, 'chatgpt');

  const plain = detectMemoryImportFormat('我喜欢喝手冲咖啡，住在杭州。');
  assert.equal(plain.format, 'text');
  assert.equal(plain.confident, false);
  // 文件名单独不算数：内容没特征就不硬猜
  assert.equal(detectMemoryImportFormat('随便一段话', 'claude-export.json').format, 'text');
});

test('memory import result normalization tolerates missing fields', () => {
  const r = normalizeMemoryImportResult({
    imported: 2, skipped: 1, method: 'local_parse', greeting: ' 好久不见 ',
    memories: [{ title: '喜好', content: '手冲咖啡' }, '住在杭州', { title: '', content: '' }, null],
  });
  assert.equal(r.imported, 2);
  assert.equal(r.skipped, 1);
  assert.equal(r.greeting, '好久不见');
  assert.deepEqual(r.memories, [
    { title: '喜好', content: '手冲咖啡' },
    { title: '', content: '住在杭州' },
  ]);
  assert.deepEqual(normalizeMemoryImportResult(null), {
    imported: 0, skipped: 0, method: '', memories: [], greeting: '',
  });
});

test('onboarding status normalization and ready gate', () => {
  const ready = normalizeOnboardingStatus({
    hasLocalBrain: true, readyToChat: true,
    steps: [{ id: 'brain', label: '本地脑子', done: true }, '导入记忆'],
  });
  assert.equal(onboardingReady(ready), true);
  assert.deepEqual(ready.steps, [
    { id: 'brain', label: '本地脑子', done: true },
    { id: '导入记忆', label: '导入记忆', done: false },
  ]);
  // readyToChat 缺失时按已有配置推导；什么都没有就是没就绪
  assert.equal(normalizeOnboardingStatus({ hasKey: true }).readyToChat, true);
  assert.equal(onboardingReady(normalizeOnboardingStatus({})), false);
  assert.equal(onboardingReady(null), false);
});

test('onboarding mode cards: local brain default, honest when unavailable', () => {
  const unknown = onboardingModeCards(null);
  assert.deepEqual(unknown.map((c) => c.mode), ['local', 'key', 'partner']);
  assert.equal(unknown[0].available, true);
  assert.equal(unknown[0].recommended, true);

  // hasLocalBrain=false 是还没安顿好，不是不可用：本地仍是默认推荐
  const fresh = onboardingModeCards(normalizeOnboardingStatus({ hasLocalBrain: false, hasPartners: true }));
  assert.equal(fresh[0].available, true);
  assert.equal(fresh[0].recommended, true);
  assert.match(fresh[2].badge, /已接好/);
  const settled = onboardingModeCards(normalizeOnboardingStatus({ hasLocalBrain: true }));
  assert.match(settled[0].badge, /已住在本地/);
});

test('privacy status normalization and upload labels never fabricate zero-upload', () => {
  const s = normalizePrivacyStatus({
    localFolders: [
      { path: 'data/memory', purpose: '她的记忆', upload: false },
      { path: 'data/rooms', purpose: '房间工作区', upload: 'never' },
      { path: 'data/backup', upload: true },
      { path: 'data/misc' },
    ],
    rules: ['local_only', { label: '随时可以导出带走' }],
    memoryLocal: true,
  });
  assert.equal(s.memoryLocal, true);
  assert.deepEqual(s.localFolders.map((f) => folderUploadLabel(f.upload)),
    ['零上传', '零上传', '会上传', '上传状态未声明']);
  assert.equal(privacyRuleText('local_only'), '只留在本地，不发给云端模型');
  assert.equal(privacyRuleText('随时可以导出带走'), '随时可以导出带走');
  assert.equal(normalizePrivacyStatus(null).memoryLocal, null);
});

test('usage tokens formatting across shapes', () => {
  assert.equal(
    formatUsageTokens({ promptTokens: 1000, completionTokens: 234, totalTokens: 1234 }),
    '1,234 tokens（输入 1,000 · 输出 234）',
  );
  assert.equal(formatUsageTokens({ input_tokens: 10, output_tokens: 5 }), '15 tokens（输入 10 · 输出 5）');
  assert.equal(formatUsageTokens({ total_tokens: 42 }), '42 tokens');
  assert.equal(formatUsageTokens(7), '7 tokens');
  assert.equal(formatUsageTokens(null), '');
  assert.equal(formatUsageTokens({}), '');
});

test('cost estimate text: value shown, null is honestly unknown', () => {
  assert.equal(formatCostEstimate(null), '费用未知（估算）');
  assert.equal(formatCostEstimate(undefined), '费用未知（估算）');
  assert.equal(formatCostEstimate(null, '伙伴未返回价格'), '费用未知（估算）· 伙伴未返回价格');
  assert.equal(formatCostEstimate(-1), '费用未知（估算）');
  assert.equal(formatCostEstimate('abc'), '费用未知（估算）');
  assert.equal(formatCostEstimate(1.23), '费用约 1.23（估算）');
  assert.equal(formatCostEstimate(0), '费用约 0（估算）');
  assert.equal(formatCostEstimate({ amount: 0.0032, currency: 'CNY' }), '费用约 ¥0.0032（估算）');
  assert.equal(formatCostEstimate({ amount: 2, currency: 'USD' }, '按官方价估算'),
    '费用约 $2（估算） · 按官方价估算');
  assert.equal(formatCostEstimate({ amount: 2, currency: 'XYZ' }), '费用约 2 XYZ（估算）');
});

test('ledger billing line merges item fields and detail, no fabricated numbers', () => {
  assert.equal(
    ledgerBillingLine({ usage: { totalTokens: 100 }, costEstimate: null }),
    '用量 100 tokens · 费用未知（估算）',
  );
  assert.equal(ledgerBillingLine({}), '用量未返回 · 费用未知（估算）');
  assert.equal(
    ledgerBillingLine({ usage: { totalTokens: 10 }, costEstimate: 0.5, costCurrency: 'CNY' }),
    '用量 10 tokens · 费用约 ¥0.5（估算）',
  );

  const item = {
    delegationId: 'd1', fromAgent: 'persona', toAgent: 'p1', goal: 'g', state: 'completed',
    createdAt: '', updatedAt: '',
    resultSummary: JSON.stringify({ usage: { totalTokens: 50 }, costEstimate: null, costNote: '订阅额度' }),
  };
  assert.equal(ledgerItemBillingLine(item), '用量 50 tokens · 费用未知（估算）· 订阅额度');
  // 顶层字段优先于明细
  assert.equal(
    ledgerItemBillingLine({ ...item, usage: { totalTokens: 60 }, costEstimate: { amount: 1, currency: 'CNY' } }),
    '用量 60 tokens · 费用约 ¥1（估算） · 订阅额度',
  );
});
