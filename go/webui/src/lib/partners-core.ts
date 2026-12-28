/* 成长账本账单文案（用量/费用）在本文件下方 ledgerBillingLine 一节，
   与入住层共用同一套诚实口径：没有的数据不编造。 */

export type Partner = {
  id: string; name: string; baseUrl?: string; model?: string;
  capabilities?: string[]; simulated?: boolean;
  available: boolean; detail?: string; inFlight: number;
};
export type PartnerAttempt = { partnerId: string; ok: boolean; durationMs: number; error?: string };
export type DispatchResult = {
  delegationId: string; partnerId?: string; partnerName?: string; simulated?: boolean;
  selectionWhy: string; state: string; result?: string; summary?: string;
  usage?: Record<string, unknown> | null; durationMs: number; streamChunks?: number;
  resultHash?: string; costEstimate?: CostEstimate; costCurrency?: string; costNote?: string;
  attempts: PartnerAttempt[]; error?: string;
};
export type LedgerItem = {
  delegationId: string; fromAgent: string; toAgent: string; goal: string; state: string;
  resultSummary?: string; errorMessage?: string; createdAt: string; updatedAt: string;
  /* 账单字段可能直接挂在 item 上，也可能只在 resultSummary 明细里 */
  usage?: Record<string, unknown> | number | null;
  costEstimate?: CostEstimate; costCurrency?: string; costNote?: string;
};
export type LedgerDetail = {
  result?: string; summary?: string; selectionWhy?: string; durationMs?: number;
  usage?: Record<string, unknown> | number | null; attempts?: PartnerAttempt[]; simulated?: boolean;
  costEstimate?: CostEstimate; costCurrency?: string; costNote?: string;
};

/* ---- 成长账本：用量与费用（不编造数字）---- */

export type UsageTokens = { input: number | null; output: number | null; total: number | null };
export type CostEstimate =
  | number
  | string
  | { amount?: unknown; value?: unknown; currency?: unknown }
  | null
  | undefined;

const asBillingNum = (v: unknown): number | null => {
  const n = typeof v === 'number' ? v : typeof v === 'string' && v.trim() ? Number(v) : NaN;
  return Number.isFinite(n) ? n : null;
};

export function extractUsageTokens(usage: unknown): UsageTokens | null {
  const direct = asBillingNum(usage);
  if (direct !== null) return { input: null, output: null, total: Math.max(0, Math.round(direct)) };
  if (typeof usage !== 'object' || usage === null || Array.isArray(usage)) return null;
  const rec = usage as Record<string, unknown>;
  const pick = (...keys: string[]): number | null => {
    for (const k of keys) {
      const n = asBillingNum(rec[k]);
      if (n !== null) return Math.max(0, Math.round(n));
    }
    return null;
  };
  const input = pick('promptTokens', 'inputTokens', 'prompt_tokens', 'input_tokens');
  const output = pick('completionTokens', 'outputTokens', 'completion_tokens', 'output_tokens');
  const total = pick('totalTokens', 'total_tokens', 'tokens', 'total')
    ?? (input !== null || output !== null ? (input ?? 0) + (output ?? 0) : null);
  return input === null && output === null && total === null ? null : { input, output, total };
}

/* 有用量才返回文案；伙伴没返回就返回空串，由调用方明说未返回。 */
export function formatUsageTokens(usage: unknown): string {
  const t = extractUsageTokens(usage);
  if (!t || t.total === null) return '';
  const base = `${t.total.toLocaleString('zh-CN')} tokens`;
  return t.input !== null && t.output !== null
    ? `${base}（输入 ${t.input.toLocaleString('zh-CN')} · 输出 ${t.output.toLocaleString('zh-CN')}）`
    : base;
}

const CURRENCY_SYMBOLS: Record<string, string> = {
  CNY: '¥', RMB: '¥', USD: '$', EUR: '€', JPY: '¥', GBP: '£',
};

/* costEstimate 有值才显示数字；null/缺失/非法一律「费用未知（估算）」，
   绝不编造。没标币种就不替它安一个币种符号。 */
export function formatCostEstimate(costEstimate: CostEstimate, costNote?: string): string {
  const note = (costNote || '').trim();
  let amount: number | null = null;
  let currency = '';
  if (typeof costEstimate === 'object' && costEstimate !== null) {
    amount = asBillingNum(costEstimate.amount ?? costEstimate.value);
    currency = typeof costEstimate.currency === 'string'
      ? costEstimate.currency.trim().toUpperCase() : '';
  } else {
    amount = asBillingNum(costEstimate);
  }
  if (amount === null || amount < 0) {
    return note ? `费用未知（估算）· ${note}` : '费用未知（估算）';
  }
  const symbol = CURRENCY_SYMBOLS[currency] || '';
  const suffix = currency && !symbol ? ` ${currency}` : '';
  const shown = amount.toLocaleString('zh-CN', { minimumFractionDigits: 0, maximumFractionDigits: 4 });
  const base = `费用约 ${symbol}${shown}${suffix}（估算）`;
  return note ? `${base} · ${note}` : base;
}

/* 账本每笔一行：用量 + 费用。两边都没有也明说，不留空白让人猜。 */
export function ledgerBillingLine(billing: {
  usage?: unknown;
  costEstimate?: CostEstimate;
  costCurrency?: string;
  costNote?: string;
}): string {
  const usage = formatUsageTokens(billing.usage);
  const estimate = typeof billing.costEstimate === 'number' && billing.costCurrency
    ? { amount: billing.costEstimate, currency: billing.costCurrency }
    : billing.costEstimate;
  return `${usage ? `用量 ${usage}` : '用量未返回'} · ${formatCostEstimate(estimate, billing.costNote)}`;
}

export function ledgerStateLabel(state: string): string {
  return ({ waiting_human: '等你拍板', completed: '已记账', cancelled: '已打回' } as Record<string, string>)[state] || state;
}
export function parseLedgerDetail(item: LedgerItem): LedgerDetail {
  try { return JSON.parse(item.resultSummary || '{}') as LedgerDetail; } catch { return {}; }
}
/* 每笔账的用量+费用一行：item 顶层字段优先，缺了再看明细；
   费用为 null 显示「费用未知（估算）」，不编造数字。 */
export function ledgerItemBillingLine(item: LedgerItem): string {
  const d = parseLedgerDetail(item);
  return ledgerBillingLine({
    usage: item.usage ?? d.usage,
    costEstimate: item.costEstimate ?? d.costEstimate,
    costCurrency: item.costCurrency || d.costCurrency,
    costNote: item.costNote || d.costNote,
  });
}
export function filterPartners(partners: Partner[], query: string, capability: string): Partner[] {
  const q = query.trim().toLowerCase();
  return partners.filter((p) =>
    (!capability || (p.capabilities || []).includes(capability)) &&
    (!q || p.name.toLowerCase().includes(q) || p.id.toLowerCase().includes(q) ||
      (p.capabilities || []).some((c) => c.toLowerCase().includes(q))));
}
export function sortPartners(partners: Partner[], pinned: string[], recent: string[]): Partner[] {
  const rank = (p: Partner) => {
    const pi = pinned.indexOf(p.id); if (pi >= 0) return pi;
    const ri = recent.indexOf(p.id); if (ri >= 0) return 1000 + ri;
    return 2000;
  };
  return [...partners].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}
export function formatDuration(ms?: number): string {
  if (!ms && ms !== 0) return '—';
  return ms < 1000 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
}

/* ---- 聊天（单个直达 / 房间）----
   房间 = kind:"group"（兼容旧契约），一个房间专做一个项目，
   有自己的工作区和任务看板；房间有个「主」（leadId，伙伴 id 或
   "persona"=她），消息默认给主、@ 某位绕过主直达。
   后端契约并行落地中，这里对字段做容错归一：messages 可为空、
   lastMessage 可缺（字符串或消息对象都收）、memberIds/room/leadId 可缺。 */
export type PartnerChatKind = 'direct' | 'group';
export type PartnerChatMessageRole = 'user' | 'partner' | 'persona' | 'system';
export type PartnerChatMessage = {
  id: string; role: PartnerChatMessageRole; authorId: string; authorName: string;
  content: string; createdAt: string;
  /* 汇报/拆分等结构化标记，后端给了才有；没有就不编造标签 */
  taskId?: string; taskTitle?: string; kind?: string;
};
export type PartnerChat = {
  id: string; kind: PartnerChatKind; title: string; partnerId?: string;
  memberIds: string[]; createdAt: string; updatedAt: string;
  lastMessage?: PartnerChatMessage | string;
  room?: { workspacePath?: string };
  leadId?: string;
};
export type PartnerChatDetail = { chat: PartnerChat | null; messages: PartnerChatMessage[] };
export type CreatePartnerChatBody = {
  kind: PartnerChatKind; partnerId?: string; memberIds?: string[]; title?: string; personaId?: string;
  leadId?: string;
};
export const PERSONA_LEAD_ID = 'persona';

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);
const asStr = (v: unknown): string => (typeof v === 'string' ? v : v == null ? '' : String(v));
const asStrList = (v: unknown): string[] =>
  Array.isArray(v) ? v.map(asStr).filter(Boolean) : [];

export function normalizePartnerChatMessage(raw: unknown): PartnerChatMessage | null {
  if (!isRecord(raw)) return null;
  const content = asStr(raw.content);
  const role = asStr(raw.role);
  if (!content && role !== 'system') return null;
  const taskId = asStr(raw.taskId) || undefined;
  const taskTitle = asStr(raw.taskTitle).trim() || undefined;
  const kind = asStr(raw.kind) || undefined;
  return {
    id: asStr(raw.id) || `${asStr(raw.authorId)}:${asStr(raw.createdAt)}:${content.slice(0, 24)}`,
    role: (['user', 'partner', 'persona', 'system'].includes(role) ? role : 'partner') as PartnerChatMessageRole,
    authorId: asStr(raw.authorId),
    authorName: asStr(raw.authorName),
    content,
    createdAt: asStr(raw.createdAt),
    ...(taskId ? { taskId } : {}),
    ...(taskTitle ? { taskTitle } : {}),
    ...(kind ? { kind } : {}),
  };
}

export function normalizePartnerChat(raw: unknown): PartnerChat | null {
  if (!isRecord(raw) || !asStr(raw.id)) return null;
  const partnerId = asStr(raw.partnerId) || undefined;
  const memberIds = asStrList(raw.memberIds);
  const kind: PartnerChatKind = raw.kind === 'group' || raw.kind === 'direct'
    ? raw.kind
    : (partnerId || memberIds.length <= 1 ? 'direct' : 'group');
  const last = typeof raw.lastMessage === 'string'
    ? raw.lastMessage
    : normalizePartnerChatMessage(raw.lastMessage) || undefined;
  const roomRaw = isRecord(raw.room) ? raw.room : null;
  const workspacePath = roomRaw ? asStr(roomRaw.workspacePath).trim() : '';
  const leadId = asStr(raw.leadId).trim() || undefined;
  return {
    id: asStr(raw.id), kind,
    title: asStr(raw.title).trim(),
    partnerId: partnerId || (kind === 'direct' ? memberIds[0] : undefined),
    memberIds: memberIds.length ? memberIds : (partnerId ? [partnerId] : []),
    createdAt: asStr(raw.createdAt),
    updatedAt: asStr(raw.updatedAt) || asStr(raw.createdAt),
    ...(last ? { lastMessage: last } : {}),
    ...(kind === 'group' ? { room: workspacePath ? { workspacePath } : {} } : {}),
    ...(leadId ? { leadId } : {}),
  };
}

export function sortChats(chats: PartnerChat[]): PartnerChat[] {
  return [...chats].sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
}
export function normalizeChats(raw: unknown): PartnerChat[] {
  const list = Array.isArray(raw) ? raw : isRecord(raw) && Array.isArray(raw.chats) ? raw.chats : [];
  return sortChats(list.map(normalizePartnerChat).filter((c): c is PartnerChat => c !== null));
}
export function normalizeChatDetail(raw: unknown): PartnerChatDetail {
  if (!isRecord(raw)) return { chat: null, messages: [] };
  const chat = normalizePartnerChat(raw.chat) || normalizePartnerChat(raw);
  const messages = (Array.isArray(raw.messages) ? raw.messages : [])
    .map(normalizePartnerChatMessage)
    .filter((m): m is PartnerChatMessage => m !== null);
  return { chat, messages: mergeChatMessages([], messages) };
}
export function mergeChatMessages(existing: PartnerChatMessage[], incoming: PartnerChatMessage[]): PartnerChatMessage[] {
  const byId = new Map<string, PartnerChatMessage>();
  for (const m of [...existing, ...incoming]) byId.set(m.id, m);
  return [...byId.values()].sort((a, b) => (a.createdAt || '').localeCompare(b.createdAt || ''));
}
export function upsertChat(chats: PartnerChat[], chat: PartnerChat): PartnerChat[] {
  return sortChats([chat, ...chats.filter((c) => c.id !== chat.id)]);
}
export function directChatFor(chats: PartnerChat[], partnerId: string): PartnerChat | undefined {
  return chats.find((c) => c.kind === 'direct' && (c.partnerId === partnerId || c.memberIds.includes(partnerId)));
}
export function toggleSelectedMember(selected: string[], id: string): string[] {
  return selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id];
}

export function chatTitle(chat: PartnerChat, partners: Pick<Partner, 'id' | 'name'>[]): string {
  if (chat.title) return chat.title;
  const nameOf = (id?: string) => partners.find((p) => p.id === id)?.name || '';
  if (chat.kind === 'direct') return nameOf(chat.partnerId || chat.memberIds[0]) || '直接聊';
  const names = chat.memberIds.map(nameOf).filter(Boolean);
  if (!names.length) return '房间';
  return names.length > 3 ? `${names.slice(0, 3).join('、')}等 ${names.length} 位伙伴` : names.join('、');
}
export function chatPreview(chat: PartnerChat): string {
  const raw = typeof chat.lastMessage === 'string' ? chat.lastMessage : chat.lastMessage?.content || '';
  const text = raw.replace(/\s+/g, ' ').trim();
  if (!text) return chat.kind === 'group' ? '房间开好了，还没开聊' : '还没开聊，打个招呼吧';
  const who = typeof chat.lastMessage === 'object' && chat.lastMessage?.authorName
    ? `${chat.lastMessage.authorName}：` : '';
  const full = who + text;
  return full.length > 64 ? `${full.slice(0, 64)}…` : full;
}
export function formatChatTime(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (!iso || Number.isNaN(d.getTime())) return '';
  const hhmm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((day(now) - day(d)) / 86400000);
  if (diff === 0) return hhmm;
  if (diff === 1) return `昨天 ${hhmm}`;
  return d.getFullYear() === now.getFullYear()
    ? `${d.getMonth() + 1}月${d.getDate()}日`
    : `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`;
}

/* ---- 房间：主 / @ 点名 / 看板 / 工作区（纯函数，容错归一）---- */

/* 房间的「主」：leadId 缺失时默认是她（persona）；leadId 指向已不在
   房间里的伙伴时也回落到她，不让房间没主。 */
export function roomLeadId(chat: Pick<PartnerChat, 'leadId' | 'memberIds'>): string {
  const lead = (chat.leadId || '').trim();
  if (lead && (lead === PERSONA_LEAD_ID || chat.memberIds.includes(lead))) return lead;
  return PERSONA_LEAD_ID;
}
export function isRoomLead(chat: Pick<PartnerChat, 'leadId' | 'memberIds'>, id: string): boolean {
  return roomLeadId(chat) === id;
}

export type MentionCandidate = { id: string; name: string; isPersona?: boolean };
/* 解析正文里 @ 到的人（@名字 或 @id），按出现顺序去重。
   长名字优先匹配，避免「阿甲」误吃「阿甲乙」；@ 后紧跟名字且
   名字后不能是字母/数字（中文名后接汉字视为正文的一部分时靠
   插入时带的空格区分，这里只认完整名字串）。 */
export function parseMentions(content: string, candidates: MentionCandidate[]): MentionCandidate[] {
  if (!content || !candidates.length) return [];
  const tokens = candidates
    .flatMap((c) => [c.name, c.id].filter(Boolean).map((t) => ({ token: t, candidate: c })))
    .sort((a, b) => b.token.length - a.token.length);
  const found: { at: number; candidate: MentionCandidate }[] = [];
  const seen = new Set<string>();
  let i = 0;
  while (i < content.length) {
    if (content[i] !== '@') { i += 1; continue; }
    const before = i > 0 ? content[i - 1] : '';
    if (before && !/[\s，。！？、；：,.!?;:(（【「]/.test(before)) { i += 1; continue; }
    const rest = content.slice(i + 1);
    const hit = tokens.find(({ token }) => {
      if (!rest.startsWith(token)) return false;
      const after = rest[token.length] || '';
      return !/[A-Za-z0-9_-]/.test(after);
    });
    if (hit) {
      if (!seen.has(hit.candidate.id)) { seen.add(hit.candidate.id); found.push({ at: i, candidate: hit.candidate }); }
      i += 1 + hit.token.length;
    } else i += 1;
  }
  return found.sort((a, b) => a.at - b.at).map((f) => f.candidate);
}
/* 输入框里光标前正在打的 @ 查询：最后一个 @ 之后没有空白才算。 */
export function mentionQueryAt(text: string, caret: number): { start: number; query: string } | null {
  const upto = text.slice(0, Math.max(0, Math.min(caret, text.length)));
  const at = upto.lastIndexOf('@');
  if (at < 0) return null;
  const query = upto.slice(at + 1);
  if (/[\s@]/.test(query) || query.length > 24) return null;
  const before = at > 0 ? upto[at - 1] : '';
  if (before && !/[\s，。！？、；：,.!?;:(（【「]/.test(before)) return null;
  return { start: at, query };
}
export function filterMentionCandidates(candidates: MentionCandidate[], query: string): MentionCandidate[] {
  const q = query.trim().toLowerCase();
  if (!q) return candidates;
  return candidates.filter((c) => c.name.toLowerCase().includes(q) || c.id.toLowerCase().includes(q));
}
/* 点选补全：把 @查询 换成 @名字 + 空格，返回新文本与新光标位。 */
export function applyMention(text: string, start: number, caret: number, name: string): { text: string; caret: number } {
  const inserted = `@${name} `;
  return { text: text.slice(0, start) + inserted + text.slice(caret), caret: start + inserted.length };
}
/* 发送后从本轮回复推断「只叫了谁」：点名了、且回复的人都在点名
   名单里才敢这么说；没回复或有名单外的人回复就不编造。 */
export function calledOutNote(mentionedNames: string[], replyAuthorNames: string[]): string {
  const mentioned = [...new Set(mentionedNames.filter(Boolean))];
  const replies = [...new Set(replyAuthorNames.filter(Boolean))];
  if (!mentioned.length || !replies.length) return '';
  if (!replies.every((n) => mentioned.includes(n))) return '';
  return `这句只叫了 ${mentioned.join('、')}，其他人没被打扰`;
}

/* 消息标签：只认后端给的结构化标记或明确的 kind，识别不到不编造。
   主的拆分/汇总：kind 含 plan/split → 拆分，summary/aggregate → 汇总，
   且作者得是主（authorId=leadId 或 role=persona 且她是主）。
   任务汇报：kind 含 report 或带 taskId/taskTitle。 */
export type RoomMessageTag = { label: string; tone: 'lead-plan' | 'lead-summary' | 'report' };
export function roomMessageTag(
  m: PartnerChatMessage, chat: Pick<PartnerChat, 'leadId' | 'memberIds'>,
): RoomMessageTag | null {
  const kind = (m.kind || '').toLowerCase();
  const lead = roomLeadId(chat);
  const fromLead = m.authorId === lead || m.authorId === 'lead'
    || (lead === PERSONA_LEAD_ID && m.role === 'persona');
  if (fromLead && /(plan|split|assign|breakdown)/.test(kind)) return { label: '主 · 拆分', tone: 'lead-plan' };
  if (fromLead && /(summary|aggregate|wrap|digest)/.test(kind)) return { label: '主 · 汇总', tone: 'lead-summary' };
  if (/report/.test(kind) || m.taskId || m.taskTitle) {
    return { label: m.taskTitle ? `汇报 · ${m.taskTitle}` : '汇报', tone: 'report' };
  }
  /* 后端也可能用正文前缀标记（现行汇报就是【任务汇报】标题…） */
  const content = m.content.trimStart();
  const report = content.match(/^【任务汇报】\s*([^\n：:]{1,60})/);
  if (report) return { label: `汇报 · ${report[1].trim()}`, tone: 'report' };
  if (fromLead && /^【(主\s*[·・]?\s*)?(拆分|安排|计划)】/.test(content)) return { label: '主 · 拆分', tone: 'lead-plan' };
  if (fromLead && /^【(主\s*[·・]?\s*)?(汇总|总结|验收)】/.test(content)) return { label: '主 · 汇总', tone: 'lead-summary' };
  return null;
}
/* 有标签时去掉正文里重复的前缀标记，标签已经说明了它是什么。 */
export function roomMessageDisplay(m: PartnerChatMessage, tag: RoomMessageTag | null): string {
  if (!tag) return m.content;
  const stripped = m.content.trimStart()
    .replace(/^【任务汇报】\s*[^\n：:]{1,60}(?:[：:]|\n)?/, '')
    .replace(/^【(主\s*[·・]?\s*)?(拆分|安排|计划|汇总|总结|验收)】\s*/, '')
    .trim();
  return stripped || m.content;
}

/* 看板 */
export type RoomTaskStatus = 'todo' | 'doing' | 'blocked' | 'done';
export type RoomTask = {
  id: string; roomId: string; title: string; assigneeId: string;
  status: RoomTaskStatus; detail: string; createdAt: string; updatedAt: string;
};
export const ROOM_TASK_COLUMNS: { status: RoomTaskStatus; label: string }[] = [
  { status: 'todo', label: '待做' },
  { status: 'doing', label: '在做' },
  { status: 'blocked', label: '卡住了' },
  { status: 'done', label: '做完了' },
];
export function roomTaskStatusLabel(status: string): string {
  return ROOM_TASK_COLUMNS.find((c) => c.status === status)?.label || status;
}
const asTaskStatus = (v: unknown): RoomTaskStatus =>
  (['todo', 'doing', 'blocked', 'done'].includes(asStr(v)) ? asStr(v) : 'todo') as RoomTaskStatus;
export function normalizeRoomTask(raw: unknown): RoomTask | null {
  if (!isRecord(raw) || !asStr(raw.id) || !asStr(raw.title).trim()) return null;
  return {
    id: asStr(raw.id),
    roomId: asStr(raw.roomId),
    title: asStr(raw.title).trim(),
    assigneeId: asStr(raw.assigneeId),
    status: asTaskStatus(raw.status),
    detail: asStr(raw.detail).trim(),
    createdAt: asStr(raw.createdAt),
    updatedAt: asStr(raw.updatedAt) || asStr(raw.createdAt),
  };
}
export function normalizeRoomTasks(raw: unknown): RoomTask[] {
  const list = Array.isArray(raw) ? raw
    : isRecord(raw) && Array.isArray(raw.tasks) ? raw.tasks
    : isRecord(raw) && isRecord(raw.task) ? [raw.task] : [];
  return list.map(normalizeRoomTask).filter((t): t is RoomTask => t !== null);
}
/* 四列分组：列内最近更新的在前（做完的列也一样，看最新成果）。 */
export function groupRoomTasks(tasks: RoomTask[]): { status: RoomTaskStatus; label: string; tasks: RoomTask[] }[] {
  return ROOM_TASK_COLUMNS.map((col) => ({
    ...col,
    tasks: tasks.filter((t) => t.status === col.status)
      .sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || '')
        || (a.createdAt || '').localeCompare(b.createdAt || '')),
  }));
}
/* 手动流转：每列能去哪，文案说人话。 */
export function roomTaskTransitions(status: RoomTaskStatus): { status: RoomTaskStatus; label: string }[] {
  switch (status) {
    case 'todo': return [{ status: 'doing', label: '开始做' }, { status: 'blocked', label: '卡住了' }];
    case 'doing': return [{ status: 'done', label: '做完了' }, { status: 'blocked', label: '卡住了' }];
    case 'blocked': return [{ status: 'doing', label: '继续做' }, { status: 'todo', label: '先放着' }];
    case 'done': return [{ status: 'todo', label: '重开' }];
  }
}
export function upsertRoomTask(tasks: RoomTask[], task: RoomTask): RoomTask[] {
  return [task, ...tasks.filter((t) => t.id !== task.id)];
}

/* 工作区文件 */
export type RoomFile = { name: string; size: number; updatedAt: string };
export function normalizeRoomFiles(raw: unknown): RoomFile[] {
  const list = Array.isArray(raw) ? raw : isRecord(raw) && Array.isArray(raw.files) ? raw.files : [];
  const files = list.flatMap((f): RoomFile[] => {
    if (!isRecord(f) || !asStr(f.name)) return [];
    const size = typeof f.size === 'number' && Number.isFinite(f.size) ? Math.max(0, f.size) : 0;
    return [{ name: asStr(f.name), size, updatedAt: asStr(f.updatedAt) }];
  });
  /* 最近改过的在前；没时间的排后面，同时间按名字。 */
  return files.sort((a, b) => {
    if (a.updatedAt && b.updatedAt && a.updatedAt !== b.updatedAt) return b.updatedAt.localeCompare(a.updatedAt);
    if (Boolean(a.updatedAt) !== Boolean(b.updatedAt)) return a.updatedAt ? -1 : 1;
    return a.name.localeCompare(b.name);
  });
}
export function normalizeRoomFileContent(raw: unknown, fallbackName = ''): { name: string; content: string } {
  if (typeof raw === 'string') return { name: fallbackName, content: raw };
  if (!isRecord(raw)) return { name: fallbackName, content: '' };
  return { name: asStr(raw.name) || fallbackName, content: asStr(raw.content) };
}
export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
