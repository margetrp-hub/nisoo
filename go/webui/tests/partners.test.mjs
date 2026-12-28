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

import {
  chatPreview, chatTitle, directChatFor, formatChatTime, mergeChatMessages,
  normalizeChatDetail, normalizeChats, toggleSelectedMember, upsertChat,
} from '../src/lib/partners-core.ts';

test('chat list normalization tolerates missing fields', () => {
  const chats = normalizeChats({ chats: [
    { id: 'g1', kind: 'group', title: '  周末局 ', memberIds: ['a', 'b'], updatedAt: '2026-12-28T10:00:00' },
    { id: 'd1', kind: 'direct', partnerId: 'a', updatedAt: '2026-12-28T11:00:00' },
    { kind: 'direct', partnerId: 'x' },
    null,
  ] });
  assert.deepEqual(chats.map(c => c.id), ['d1', 'g1']); // 按 updatedAt 倒序，无 id 的丢弃
  assert.equal(chats[1].title, '周末局');
  assert.deepEqual(chats[0].memberIds, ['a']); // memberIds 缺失时由 partnerId 补
  assert.equal(chats[0].lastMessage, undefined); // lastMessage 可缺
  assert.deepEqual(normalizeChats(null), []);
  assert.deepEqual(normalizeChats([{ id: 'x', memberIds: ['a', 'b'] }])[0].kind, 'group'); // kind 缺失按成员数推断
});

test('chat detail normalization tolerates empty messages', () => {
  assert.deepEqual(normalizeChatDetail({ chat: { id: 'd1', kind: 'direct', partnerId: 'a' } }).messages, []);
  assert.deepEqual(normalizeChatDetail(null), { chat: null, messages: [] });
  const d = normalizeChatDetail({ chat: { id: 'g1', kind: 'group', memberIds: ['a'] }, messages: [
    { id: 'm2', role: 'persona', authorName: '小满', content: '我觉得行', createdAt: '2026-12-28T10:01:00' },
    { id: 'm1', role: 'user', content: '在吗', createdAt: '2026-12-28T10:00:00' },
    { id: 'm3', role: 'weird', content: '嗯', createdAt: '2026-12-28T10:02:00' },
    { id: 'm4', role: 'partner', content: '' },
  ] });
  assert.deepEqual(d.messages.map(m => m.id), ['m1', 'm2', 'm3']); // 按时间排，空内容丢弃
  assert.equal(d.messages[2].role, 'partner'); // 未知 role 归伙伴
});

test('merge messages dedupes by id, upsert chats re-sorts', () => {
  const a = [{ id: 'm1', role: 'user', authorId: '', authorName: '', content: 'hi', createdAt: '2026-12-28T10:00:00' }];
  const merged = mergeChatMessages(a, [...a, { ...a[0], id: 'm2', content: 'yo', createdAt: '2026-12-28T10:01:00' }]);
  assert.deepEqual(merged.map(m => m.id), ['m1', 'm2']);
  const chats = upsertChat(
    [{ id: 'd1', kind: 'direct', title: '', memberIds: ['a'], createdAt: '', updatedAt: '2026-12-28T09:00:00' }],
    { id: 'd1', kind: 'direct', title: '', memberIds: ['a'], createdAt: '', updatedAt: '2026-12-28T12:00:00' });
  assert.equal(chats.length, 1);
  assert.equal(directChatFor(chats, 'a')?.id, 'd1');
  assert.equal(directChatFor(chats, 'zzz'), undefined);
});

test('chat title, preview, member toggle, time', () => {
  const names = [{ id: 'a', name: '阿甲' }, { id: 'b', name: '阿乙' }];
  assert.equal(chatTitle({ id: 'd', kind: 'direct', title: '', partnerId: 'a', memberIds: ['a'] }, names), '阿甲');
  assert.equal(chatTitle({ id: 'g', kind: 'group', title: '', memberIds: ['a', 'b'] }, names), '阿甲、阿乙');
  assert.equal(chatTitle({ id: 'g', kind: 'group', title: '周末局', memberIds: ['a'] }, names), '周末局');
  assert.equal(chatPreview({ kind: 'group', memberIds: [] }), '房间开好了，还没开聊');
  assert.equal(chatPreview({ kind: 'direct', memberIds: [], lastMessage: '  在的  ' }), '在的');
  assert.equal(chatPreview({ kind: 'group', memberIds: [], lastMessage: { authorName: '小满', content: '我插一句' } }), '小满：我插一句');
  assert.deepEqual(toggleSelectedMember(['a'], 'b'), ['a', 'b']);
  assert.deepEqual(toggleSelectedMember(['a', 'b'], 'a'), ['b']);
  const now = new Date('2026-12-28T12:00:00');
  assert.equal(formatChatTime('2026-12-28T09:05:00', now), '09:05');
  assert.equal(formatChatTime('2026-12-27T09:05:00', now), '昨天 09:05');
  assert.equal(formatChatTime('', now), '');
  assert.equal(formatChatTime('broken', now), '');
});

import {
  PERSONA_LEAD_ID, applyMention, calledOutNote, filterMentionCandidates, formatFileSize,
  groupRoomTasks, isRoomLead, mentionQueryAt, normalizeRoomFileContent,
  normalizeRoomFiles, normalizeRoomTasks, parseMentions, roomLeadId, roomMessageTag,
  roomMessageDisplay, roomTaskStatusLabel, roomTaskTransitions, upsertRoomTask,
} from '../src/lib/partners-core.ts';

test('room chat normalization keeps room workspace and lead, tolerates absence', () => {
  const [room] = normalizeChats({ chats: [
    { id: 'r1', kind: 'group', title: '官网改版', memberIds: ['a', 'b'], leadId: 'b',
      room: { workspacePath: '/tmp/rooms/r1' }, updatedAt: '2026-12-28T10:00:00' },
  ] });
  assert.equal(room.leadId, 'b');
  assert.deepEqual(room.room, { workspacePath: '/tmp/rooms/r1' });
  const [bare] = normalizeChats([{ id: 'r2', kind: 'group', memberIds: ['a'] }]);
  assert.deepEqual(bare.room, {});
  assert.equal(bare.leadId, undefined);
  const [direct] = normalizeChats([{ id: 'd1', kind: 'direct', partnerId: 'a', room: { workspacePath: '/x' } }]);
  assert.equal(direct.room, undefined); // 直达没有房间工作区
});

test('room lead defaults to persona and falls back when lead left the room', () => {
  assert.equal(roomLeadId({ memberIds: ['a'] }), PERSONA_LEAD_ID);
  assert.equal(roomLeadId({ leadId: 'persona', memberIds: ['a'] }), 'persona');
  assert.equal(roomLeadId({ leadId: 'a', memberIds: ['a', 'b'] }), 'a');
  assert.equal(roomLeadId({ leadId: 'gone', memberIds: ['a'] }), PERSONA_LEAD_ID);
  assert.equal(isRoomLead({ leadId: 'a', memberIds: ['a'] }, 'a'), true);
  assert.equal(isRoomLead({ memberIds: ['a'] }, 'a'), false);
});

const mentionCandidates = [
  { id: 'persona', name: '小满', isPersona: true },
  { id: 'a', name: '阿甲' },
  { id: 'b', name: '阿甲乙' },
];
test('parseMentions matches name and id, longest first, dedupes in order', () => {
  assert.deepEqual(parseMentions('@阿甲乙 你来改，@阿甲 先别动', mentionCandidates).map(c => c.id), ['b', 'a']);
  assert.deepEqual(parseMentions('@a 和 @阿甲 是同一位', mentionCandidates).map(c => c.id), ['a']);
  assert.deepEqual(parseMentions('邮箱 a@b.com 不是点名，@小满 你看呢', mentionCandidates).map(c => c.id), ['persona']);
  assert.deepEqual(parseMentions('没点名', mentionCandidates), []);
  assert.deepEqual(parseMentions('@不存在的人', mentionCandidates), []);
});

test('mention query, filter and apply for composer completion', () => {
  assert.deepEqual(mentionQueryAt('你好 @阿', 5), { start: 3, query: '阿' });
  assert.deepEqual(mentionQueryAt('@', 1), { start: 0, query: '' });
  assert.equal(mentionQueryAt('@阿甲 你好', 6), null); // @ 后已有空格，不再补全
  assert.equal(mentionQueryAt('a@b', 3), null); // 邮箱式不触发
  assert.deepEqual(filterMentionCandidates(mentionCandidates, '阿甲').map(c => c.id), ['a', 'b']);
  assert.deepEqual(filterMentionCandidates(mentionCandidates, '').map(c => c.id), ['persona', 'a', 'b']);
  const applied = applyMention('你好 @阿 后面', 3, 5, '阿甲');
  assert.equal(applied.text, '你好 @阿甲  后面');
  assert.equal(applied.caret, 7);
});

test('calledOutNote only claims when replies stay inside the mentioned set', () => {
  assert.equal(calledOutNote(['阿甲'], ['阿甲']), '这句只叫了 阿甲，其他人没被打扰');
  assert.equal(calledOutNote(['阿甲'], []), ''); // 没回复不编造
  assert.equal(calledOutNote(['阿甲'], ['阿甲', '小满']), ''); // 名单外有人回了
  assert.equal(calledOutNote([], ['阿甲']), '');
});

test('room message tags recognize lead plan/summary and reports only from markers', () => {
  const chat = { leadId: 'a', memberIds: ['a', 'b'] };
  const base = { id: 'm', role: 'partner', authorId: 'a', authorName: '阿甲', content: 'x', createdAt: '' };
  assert.deepEqual(roomMessageTag({ ...base, kind: 'plan' }, chat), { label: '主 · 拆分', tone: 'lead-plan' });
  assert.deepEqual(roomMessageTag({ ...base, kind: 'lead_summary' }, chat), { label: '主 · 汇总', tone: 'lead-summary' });
  assert.equal(roomMessageTag({ ...base, authorId: 'b', kind: 'plan' }, chat), null); // 不是主的计划不冒充
  assert.deepEqual(roomMessageTag({ ...base, authorId: 'b', taskTitle: '改首页' }, chat),
    { label: '汇报 · 改首页', tone: 'report' });
  assert.deepEqual(roomMessageTag({ ...base, authorId: 'b', kind: 'task_report' }, chat),
    { label: '汇报', tone: 'report' });
  assert.equal(roomMessageTag(base, chat), null); // 无标记普通显示
  const personaLead = { memberIds: ['a'] };
  assert.deepEqual(
    roomMessageTag({ ...base, role: 'persona', authorId: '', kind: 'split' }, personaLead),
    { label: '主 · 拆分', tone: 'lead-plan' }); // 她是主时 role=persona 也认
});

test('room tasks normalize, group into four columns, transitions', () => {
  const tasks = normalizeRoomTasks({ tasks: [
    { id: 't1', roomId: 'r1', title: '改首页', assigneeId: 'a', status: 'doing', updatedAt: '2026-12-28T10:00:00' },
    { id: 't2', roomId: 'r1', title: '写文案', status: 'weird', updatedAt: '2026-12-28T11:00:00' },
    { id: 't3', roomId: 'r1', title: '上线', status: 'done', updatedAt: '2026-12-28T09:00:00' },
    { id: 't4', roomId: 'r1', title: '等素材', status: 'blocked' },
    { title: '没 id 的丢弃' },
    null,
  ] });
  assert.equal(tasks.length, 4);
  assert.equal(tasks[1].status, 'todo'); // 未知状态归待做
  const cols = groupRoomTasks(tasks);
  assert.deepEqual(cols.map(c => [c.status, c.tasks.map(t => t.id)]), [
    ['todo', ['t2']], ['doing', ['t1']], ['blocked', ['t4']], ['done', ['t3']],
  ]);
  assert.equal(roomTaskStatusLabel('blocked'), '卡住了');
  assert.deepEqual(roomTaskTransitions('doing').map(t => t.status), ['done', 'blocked']);
  assert.deepEqual(roomTaskTransitions('done').map(t => t.label), ['重开']);
  const upserted = upsertRoomTask(tasks, { ...tasks[0], status: 'done' });
  assert.equal(upserted.filter(t => t.id === 't1').length, 1);
  assert.deepEqual(normalizeRoomTasks({ task: { id: 'x', title: '单卡' } }).map(t => t.id), ['x']);
  assert.deepEqual(normalizeRoomTasks(null), []);
});

test('workspace files sort newest first, content and size formatting', () => {
  const files = normalizeRoomFiles({ files: [
    { name: '旧.md', size: 10, updatedAt: '2026-12-27T10:00:00' },
    { name: '新.md', size: 2048, updatedAt: '2026-12-28T10:00:00' },
    { name: '没时间.txt' },
    { size: 1 },
  ] });
  assert.deepEqual(files.map(f => f.name), ['新.md', '旧.md', '没时间.txt']);
  assert.equal(files[2].size, 0);
  assert.deepEqual(normalizeRoomFiles(null), []);
  assert.deepEqual(normalizeRoomFileContent({ name: 'a.md', content: 'hi' }), { name: 'a.md', content: 'hi' });
  assert.deepEqual(normalizeRoomFileContent(null, 'a.md'), { name: 'a.md', content: '' });
  assert.equal(formatFileSize(0), '0 B');
  assert.equal(formatFileSize(512), '512 B');
  assert.equal(formatFileSize(2048), '2.0 KB');
  assert.equal(formatFileSize(3 * 1024 * 1024), '3.0 MB');
});

test('content-prefix markers: task report and lead plan/summary', () => {
  const chat = { leadId: 'a', memberIds: ['a', 'b'] };
  const report = { id: 'm', role: 'partner', authorId: 'b', authorName: '阿甲乙',
    content: '【任务汇报】改首页\n做完了，产物在工作区。', createdAt: '' };
  assert.deepEqual(roomMessageTag(report, chat), { label: '汇报 · 改首页', tone: 'report' });
  assert.equal(roomMessageDisplay(report, roomMessageTag(report, chat)), '做完了，产物在工作区。');
  const blocked = { ...report, role: 'system', content: '【任务汇报】改首页：暂时联系不上，已标记 blocked，稍后再试。' };
  assert.deepEqual(roomMessageTag(blocked, chat), { label: '汇报 · 改首页', tone: 'report' });
  assert.equal(roomMessageDisplay(blocked, roomMessageTag(blocked, chat)), '暂时联系不上，已标记 blocked，稍后再试。');
  const plan = { ...report, authorId: 'a', content: '【拆分】阿甲乙改首页，我来验收。' };
  assert.deepEqual(roomMessageTag(plan, chat), { label: '主 · 拆分', tone: 'lead-plan' });
  assert.equal(roomMessageDisplay(plan, roomMessageTag(plan, chat)), '阿甲乙改首页，我来验收。');
  const summary = { ...report, authorId: 'a', content: '【主·汇总】都做完了。' };
  assert.deepEqual(roomMessageTag(summary, chat), { label: '主 · 汇总', tone: 'lead-summary' });
  const notLead = { ...report, authorId: 'b', content: '【汇总】我自己总结一下' };
  assert.equal(roomMessageTag(notLead, chat), null);
});
