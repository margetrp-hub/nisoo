/* 入住层纯函数：记忆导入格式识别 / 入住状态 / 本地私密 / 账单文案。
   后端契约并行落地，这里只做容错归一与诚实文案：没有的数据不编造，
   费用估算为 null 就明说未知，上传状态没声明就不假装零上传。 */

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);
const asStr = (v: unknown): string => (typeof v === 'string' ? v : v == null ? '' : String(v));
const asNum = (v: unknown): number | null => {
  const n = typeof v === 'number' ? v : typeof v === 'string' && v.trim() ? Number(v) : NaN;
  return Number.isFinite(n) ? n : null;
};

/* ---- 记忆导入：格式识别（只看内容特征，文件在本机读、只发本地 core）---- */

export type MemoryImportFormat = 'chatgpt' | 'claude' | 'gemini' | 'text';
export const MEMORY_IMPORT_FORMAT_LABELS: Record<MemoryImportFormat, string> = {
  chatgpt: 'ChatGPT 导出',
  claude: 'Claude 导出',
  gemini: 'Gemini 导出',
  text: '纯文本',
};

export type DetectedImportFormat = {
  format: MemoryImportFormat;
  label: string;
  reason: string;
  confident: boolean;
};

/* 按导出文件的结构特征打分：ChatGPT 是 mapping/create_time 的对话树，
   Claude 是 chat_messages + sender human/assistant，Gemini（Takeout）
   带 Gemini Apps / Prompted 标题或 role:model + parts。认不出就按纯文本，
   不硬猜——用户也能在界面上手选覆盖。 */
export function detectMemoryImportFormat(content: string, fileName = ''): DetectedImportFormat {
  const sample = content.slice(0, 262144);
  const name = fileName.toLowerCase();
  const scores: Record<Exclude<MemoryImportFormat, 'text'>, number> = { chatgpt: 0, claude: 0, gemini: 0 };
  const hits: Record<Exclude<MemoryImportFormat, 'text'>, string[]> = { chatgpt: [], claude: [], gemini: [] };
  const add = (f: keyof typeof scores, points: number, why: string, matched: boolean) => {
    if (matched) { scores[f] += points; hits[f].push(why); }
  };

  add('chatgpt', 3, '对话树 mapping', /"mapping"\s*:/.test(sample));
  add('chatgpt', 2, 'create_time 时间戳', /"create_time"\s*:/.test(sample));
  add('chatgpt', 2, 'conversation_id', /"conversation_id"\s*:/.test(sample));
  add('chatgpt', 2, 'content_type 文本节点', /"content_type"\s*:\s*"text"/.test(sample));
  add('chatgpt', 2, 'author.role 作者标记', /"author"\s*:\s*\{[^}]*"role"\s*:/.test(sample));
  add('chatgpt', 3, 'ChatGPT 说话人标记', /^\s*ChatGPT\s*[:：]/m.test(sample));
  add('chatgpt', 2, '文件名像 ChatGPT 导出', /chatgpt|openai/.test(name));

  add('claude', 4, 'chat_messages 消息列表', /"chat_messages"\s*:/.test(sample));
  add('claude', 3, 'sender human/assistant', /"sender"\s*:\s*"(human|assistant)"/.test(sample));
  add('claude', 3, 'Claude 说话人标记', /^\s*Claude\s*[:：]/m.test(sample));
  add('claude', 2, '文件名像 Claude 导出', /claude|anthropic/.test(name));

  add('gemini', 4, 'Gemini Apps 记录', /Gemini Apps/.test(sample));
  add('gemini', 3, 'Prompted 提问标题', /"title"\s*:\s*"Prompted[\s"]/.test(sample));
  add('gemini', 2, 'role: model 回复标记', /"role"\s*:\s*"model"/.test(sample));
  add('gemini', 1, 'parts 内容片段', /"parts"\s*:/.test(sample));
  add('gemini', 3, 'Gemini 说话人标记', /^\s*Gemini\s*[:：]/m.test(sample));
  add('gemini', 2, '文件名像 Gemini 导出', /gemini|bard|takeout/.test(name));

  const ranked = (Object.keys(scores) as (keyof typeof scores)[])
    .sort((a, b) => scores[b] - scores[a]);
  const best = ranked[0];
  if (scores[best] >= 3) {
    return {
      format: best,
      label: MEMORY_IMPORT_FORMAT_LABELS[best],
      reason: `认出了${hits[best].slice(0, 2).join('、')}`,
      confident: scores[best] >= 4 && scores[best] > scores[ranked[1]],
    };
  }
  return {
    format: 'text',
    label: MEMORY_IMPORT_FORMAT_LABELS.text,
    reason: '没认出导出文件的结构特征，按纯文本带进来',
    confident: false,
  };
}

export type ImportedMemory = { title: string; content: string };
export type MemoryImportResult = {
  imported: number;
  skipped: number;
  method: string;
  memories: ImportedMemory[];
  greeting: string;
};

export function normalizeMemoryImportResult(raw: unknown): MemoryImportResult {
  const r = isRecord(raw) ? raw : {};
  const memories = (Array.isArray(r.memories) ? r.memories : []).flatMap((m): ImportedMemory[] => {
    if (typeof m === 'string' && m.trim()) return [{ title: '', content: m.trim() }];
    if (!isRecord(m)) return [];
    const title = asStr(m.title).trim();
    const content = asStr(m.content).trim();
    return title || content ? [{ title, content }] : [];
  });
  return {
    imported: Math.max(0, Math.round(asNum(r.imported) ?? memories.length)),
    skipped: Math.max(0, Math.round(asNum(r.skipped) ?? 0)),
    method: asStr(r.method).trim(),
    memories,
    greeting: asStr(r.greeting).trim(),
  };
}

/* 解析方式说人话；不认识的原样显示，不替后端编。 */
export function importMethodLabel(method: string): string {
  const known: Record<string, string> = {
    local: '本地解析',
    local_parse: '本地解析',
    parse: '本地解析',
    rule: '本地规则提炼',
    rules: '本地规则提炼',
    llm: '模型提炼',
    model: '模型提炼',
    local_model: '本地模型提炼',
  };
  return known[method.toLowerCase()] || method;
}

/* ---- 入住状态与三选一 ---- */

export type OnboardingMode = 'local' | 'key' | 'partner';
export type OnboardingStep = { id: string; label: string; done: boolean };
export type OnboardingStatus = {
  hasLocalBrain: boolean;
  hasKey: boolean;
  hasPartners: boolean;
  readyToChat: boolean;
  readyForRoom: boolean;
  steps: OnboardingStep[];
};

export function normalizeOnboardingStatus(raw: unknown): OnboardingStatus {
  const r = isRecord(raw) ? raw : {};
  const hasLocalBrain = r.hasLocalBrain === true;
  const hasKey = r.hasKey === true;
  const hasPartners = r.hasPartners === true;
  const steps = (Array.isArray(r.steps) ? r.steps : []).flatMap((s): OnboardingStep[] => {
    if (typeof s === 'string' && s.trim()) return [{ id: s.trim(), label: s.trim(), done: false }];
    if (!isRecord(s)) return [];
    const label = asStr(s.label || s.title || s.name).trim();
    const id = asStr(s.id || s.key).trim() || label;
    if (!label && !id) return [];
    const done = s.done === true || s.completed === true
      || ['done', 'completed', 'ok'].includes(asStr(s.status).toLowerCase());
    return [{ id, label: label || id, done }];
  });
  return {
    hasLocalBrain,
    hasKey,
    hasPartners,
    readyToChat: typeof r.readyToChat === 'boolean'
      ? r.readyToChat
      : hasLocalBrain || hasKey || hasPartners,
    readyForRoom: typeof r.readyForRoom === 'boolean' ? r.readyForRoom : hasPartners,
    steps,
  };
}

/* 已有配置的用户不打扰：能聊了就不再弹入住引导。 */
export function onboardingReady(status: OnboardingStatus | null): boolean {
  return status?.readyToChat === true;
}

export type OnboardingModeCard = {
  mode: OnboardingMode;
  title: string;
  badge: string;
  description: string;
  cta: string;
  available: boolean;
  recommended: boolean;
};

/* 三选一最简卡。本地脑子永远是默认推荐入口：hasLocalBrain 表示已经
   配置好本机端点，没配置时点下去由本地 core 把她安顿到本机（Ollama），
   不是不可用。status 为 null = 状态接口还没就绪，照样展示三选一，
   点下去失败会诚实报错，不假装成功。 */
export function onboardingModeCards(status: OnboardingStatus | null): OnboardingModeCard[] {
  return [
    {
      mode: 'local',
      title: '本地脑子',
      badge: status?.hasLocalBrain ? '已住在本地' : '推荐 · 默认可用',
      description: status?.hasLocalBrain
        ? '她的脑子已经在这台设备上，记忆和成长都留在本地。点一下就能开始聊。'
        : '她直接住在这台设备上（本机模型），记忆和成长都留在本地。点一下就住进来，什么都不用填；本机还没装模型的话，装好即通。',
      cta: '就这样住进来',
      available: true,
      recommended: true,
    },
    {
      mode: 'key',
      title: '填一个 Key',
      badge: status?.hasKey ? '已填好' : '有现成的最快',
      description: '粘贴你已有的大模型 Key，只保存在本机。填完马上能聊，来源和模型名在 Pro 里再调。',
      cta: '填 Key 住进来',
      available: true,
      recommended: false,
    },
    {
      mode: 'partner',
      title: '复用已有伙伴',
      badge: status?.hasPartners ? '伙伴已接好' : '已有 Bot 端点',
      description: '把你已经付费的 Bot 接进来：她在本地当主、记得你们的事，伙伴是可替换的手脚。',
      cta: status?.hasPartners ? '选一位伙伴住进来' : '看看怎么接伙伴',
      available: true,
      recommended: false,
    },
  ];
}

/* ---- 本地私密 ---- */

export type PrivacyFolder = { path: string; purpose: string; upload: unknown };
export type PrivacyStatus = {
  localFolders: PrivacyFolder[];
  rules: string[];
  memoryLocal: boolean | null;
};

export function normalizePrivacyStatus(raw: unknown): PrivacyStatus {
  const r = isRecord(raw) ? raw : {};
  const localFolders = (Array.isArray(r.localFolders) ? r.localFolders : []).flatMap((f): PrivacyFolder[] => {
    if (typeof f === 'string' && f.trim()) return [{ path: f.trim(), purpose: '', upload: undefined }];
    if (!isRecord(f) || !asStr(f.path).trim()) return [];
    return [{
      path: asStr(f.path).trim(),
      purpose: asStr(f.purpose || f.description || f.label).trim(),
      upload: f.upload,
    }];
  });
  const rules = (Array.isArray(r.rules) ? r.rules : []).flatMap((rule): string[] => {
    if (typeof rule === 'string' && rule.trim()) return [rule.trim()];
    if (isRecord(rule)) {
      const text = asStr(rule.label || rule.text || rule.description || rule.id || rule.key).trim();
      return text ? [text] : [];
    }
    return [];
  });
  return {
    localFolders,
    rules,
    memoryLocal: typeof r.memoryLocal === 'boolean' ? r.memoryLocal : null,
  };
}

export type UploadState = 'never' | 'uploads' | 'unknown';
export function folderUploadState(upload: unknown): UploadState {
  if (upload === false) return 'never';
  if (upload === true) return 'uploads';
  const v = asStr(upload).trim().toLowerCase();
  if (['never', 'none', 'no', 'false', 'local', 'local_only', 'zero', 'disabled'].includes(v)) return 'never';
  if (['always', 'yes', 'true', 'cloud', 'sync', 'enabled'].includes(v)) return 'uploads';
  return 'unknown';
}
export function folderUploadLabel(upload: unknown): string {
  const state = folderUploadState(upload);
  return state === 'never' ? '零上传' : state === 'uploads' ? '会上传' : '上传状态未声明';
}

/* 规则说人话；已经是人话的原样保留，不认识的代号也原样显示。 */
export function privacyRuleText(rule: string): string {
  const known: Record<string, string> = {
    local_only: '只留在本地，不发给云端模型',
    memory_local: '记忆只存在这台设备上',
    no_upload: '本地文件夹零上传',
    zero_upload: '本地文件夹零上传',
    exportable: '随时可以导出带走',
    clearable: '随时可以一键清空',
    deletable: '随时可以删除',
    partner_minimal_context: '派活给伙伴时只给这一单需要的背景',
    minimal_context: '给伙伴的背景只限这一单需要',
  };
  return known[rule.trim().toLowerCase()] || rule;
}
