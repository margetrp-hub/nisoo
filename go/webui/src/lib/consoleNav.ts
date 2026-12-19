export type ViewId =
  | 'overview'
  | 'roles'
  | 'memories'
  | 'assets'
  | 'runtime'
  | 'models'
  | 'tools'
  | 'security'
  | 'operations'
  | 'system';

export type ConsoleTier = 'core' | 'pro';

export type ConsoleTabSpec = {
  id: string;
  label: string;
  keywords?: string;
};

export type ConsoleNavItemSpec = {
  id: ViewId;
  section?: string;
  label: string;
  tier: ConsoleTier;
  keywords: string;
  tabs: readonly ConsoleTabSpec[];
};

export type ConsoleNavGroupSpec = {
  id: string;
  label: string;
  accent: 'cyan' | 'rose' | 'amber' | 'violet' | 'green';
  items: readonly ConsoleNavItemSpec[];
};

/**
 * Single source of truth for the Nisoo Console IA:
 * 5 groups, 10 pages (6 core simple-tier + 4 pro-tier), 36 tabs total (<= 4 per page).
 * Verified by Go architecture guard tests.
 */
export const CONSOLE_NAV_GROUPS: readonly ConsoleNavGroupSpec[] = [
  {
    id: 'overview-group',
    label: '总览',
    accent: 'cyan',
    items: [
      {
        id: 'overview',
        label: '总览',
        tier: 'core',
        keywords: '首页 总览 状态 健康 遥测 趋势 待处理 最近运行',
        tabs: [
          { id: 'signal', label: '运行状态', keywords: '健康 指标 趋势 通道' },
          { id: 'action', label: '待处理', keywords: '配置 清单 异常 引导' },
          { id: 'activity', label: '最近运行', keywords: '执行 日志 状态' },
        ],
      },
    ],
  },
  {
    id: 'companion',
    label: '陪伴',
    accent: 'rose',
    items: [
      {
        id: 'roles',
        section: 'cards',
        label: '角色',
        tier: 'core',
        keywords: '角色卡 人设 外观 声音 音色 性格 对话样本 世界书 6维工坊 CCv3 Nisoo Pack 绑定 运行档案',
        tabs: [
          { id: 'cards', label: '角色卡', keywords: '角色 人设 性格 样本 世界书 绑定 工坊 Nisoo Pack' },
          { id: 'appearance', label: '外观', keywords: '外观库 参考图 写实主图 二次元 风格锚图 独立场景' },
          { id: 'voice', label: '声音', keywords: 'TTS Fish Gemini Edge 音色 试听 语音策略' },
        ],
      },
      {
        id: 'memories',
        section: 'relationships',
        label: '记忆',
        tier: 'core',
        keywords: '亲密度 关系 事实记忆 自动整理 工作区 策略 SOUL MEMORY',
        tabs: [
          { id: 'relationships', label: '关系', keywords: '亲密度 好感 关系档案' },
          { id: 'facts', label: '事实', keywords: '长期事实 记忆检索 忘记' },
          { id: 'workspace', label: '工作区', keywords: 'SOUL MEMORY SKILLS 自动整理' },
          { id: 'policy', label: '策略', keywords: '记忆开关 提炼 向量' },
        ],
      },
      {
        id: 'assets',
        section: 'stickers',
        label: '素材与生成',
        tier: 'pro',
        keywords: '表情包 梗图 预置艺术照 写真 预置视频 歌单 真唱 生图 视频 每日额度 视觉历史',
        tabs: [
          { id: 'stickers', label: '表情', keywords: '表情包 梗图 贴纸' },
          { id: 'presets', label: '预置素材', keywords: '预置艺术照 预置视频 角色真唱歌单' },
          { id: 'generation', label: '生成与额度', keywords: '生图 视频 每日额度 媒体策略' },
          { id: 'history', label: '视觉历史', keywords: '生图记录 视觉留痕 外观版本' },
        ],
      },
    ],
  },
  {
    id: 'connections',
    label: '连接',
    accent: 'cyan',
    items: [
      {
        id: 'runtime',
        section: 'instances',
        label: '渠道',
        tier: 'core',
        keywords: '机器人 实例 QQ OneBot 飞书 Telegram Discord 渠道连接 群聊策略 群梗黑话 小剧场 雷达 通知',
        tabs: [
          { id: 'instances', label: '机器人', keywords: '机器人 实例 策略模板 路由绑定' },
          { id: 'channels', label: '渠道连接', keywords: 'QQ 飞书 Telegram Discord OneBot 连接器' },
          { id: 'chat', label: '群聊策略', keywords: '群聊 拟人节奏 群梗黑话 小剧场 雷达命令' },
          { id: 'notify', label: '通知', keywords: '多渠道告警 通知推送 管理员提醒' },
        ],
      },
      {
        id: 'models',
        section: 'connections',
        label: '模型',
        tier: 'core',
        keywords: '供应商 API 端点 模型 自动调度 路由 模拟 本地自研引擎 sidecar 联网搜索 驱动',
        tabs: [
          { id: 'connections', label: '供应商', keywords: 'API Base 供应商 连接 凭据' },
          { id: 'endpoints', label: '端点', keywords: '模型端点 价格 质量 健康' },
          { id: 'routing', label: '自动调度', keywords: '分工 路由模拟 锁定 本地自研引擎 sidecar' },
          { id: 'search', label: '搜索', keywords: '联网搜索 协议驱动 网页正文' },
        ],
      },
      {
        id: 'tools',
        section: 'skills',
        label: '工具与知识',
        tier: 'pro',
        keywords: '技能 SKILL 工具 MCP 预设 Registry 知识库 文档 检索 候选审核',
        tabs: [
          { id: 'skills', label: '技能', keywords: 'SKILL.md 导入 触发词' },
          { id: 'tools', label: '工具', keywords: '内置工具 审批 风险' },
          { id: 'mcp', label: 'MCP', keywords: 'MCP 服务 预设 Registry' },
          { id: 'knowledge', label: '知识', keywords: '知识文档 RAG 候选审核' },
        ],
      },
    ],
  },
  {
    id: 'governance',
    label: '治理',
    accent: 'green',
    items: [
      {
        id: 'security',
        section: 'boundary',
        label: '安全',
        tier: 'pro',
        keywords: '内容边界 NSFW 分级 QQ安全锁 规则 管理员指令 系统红线',
        tabs: [
          { id: 'boundary', label: '内容边界', keywords: 'NSFW 尺度分级 安全锁' },
          { id: 'rules', label: '规则', keywords: '管理员长期指令 受保护规则' },
        ],
      },
      {
        id: 'operations',
        section: 'tasks',
        label: '运营',
        tier: 'pro',
        keywords: '长期任务 派活 运行记录 质量 审计 日志',
        tabs: [
          { id: 'tasks', label: '任务', keywords: '长期任务 收件箱' },
          { id: 'runs', label: '运行', keywords: '运行记录 时间线 质量遥测' },
          { id: 'audit', label: '审计', keywords: '操作审计 轨迹' },
        ],
      },
    ],
  },
  {
    id: 'system-group',
    label: '系统',
    accent: 'amber',
    items: [
      {
        id: 'system',
        section: 'credentials',
        label: '系统',
        tier: 'core',
        keywords: '凭据 API Key 服务令牌 运行配置 环境热更新 配置分层 同步 Nisoo Pack 更新 维护 清理 飞轮',
        tabs: [
          { id: 'credentials', label: '凭据', keywords: 'API Key 服务令牌 密钥' },
          { id: 'config', label: '运行配置', keywords: '环境变量 热更新 默认开关 配置分层' },
          { id: 'sync', label: '同步', keywords: 'Pro-Sync Nisoo Pack 导出 导入 搬迁' },
          { id: 'maintenance', label: '更新与维护', keywords: '版本升级 媒体清理 存储维护 飞轮导出' },
        ],
      },
    ],
  },
] as const;

export const ALL_CONSOLE_ITEMS: readonly ConsoleNavItemSpec[] = CONSOLE_NAV_GROUPS.flatMap((g) => g.items);

export const VALID_VIEWS = new Set<ViewId>(ALL_CONSOLE_ITEMS.map((item) => item.id));

export const VIEW_TITLES: Record<ViewId, string> = Object.fromEntries(
  ALL_CONSOLE_ITEMS.map((item) => [item.id, item.label]),
) as Record<ViewId, string>;

export const VIEW_TIERS: Record<ViewId, ConsoleTier> = Object.fromEntries(
  ALL_CONSOLE_ITEMS.map((item) => [item.id, item.tier]),
) as Record<ViewId, ConsoleTier>;

export const PRO_MODE_STORAGE_KEY = 'nisoo.console.proMode';

export function readConsoleProMode(): boolean {
  if (typeof window === 'undefined') return false;
  try {
    return window.localStorage.getItem(PRO_MODE_STORAGE_KEY) === '1';
  } catch {
    return false;
  }
}

export function saveConsoleProMode(enabled: boolean): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(PRO_MODE_STORAGE_KEY, enabled ? '1' : '0');
  } catch {
    // ignore storage errors
  }
}

export type ResolvedConsoleLocation = {
  view: ViewId;
  section?: string;
  migratedFrom?: string;
};

export function resolveViewAndSection(rawView?: string | null, rawSection?: string | null): ResolvedConsoleLocation {
  const viewKey = (rawView || '').trim().toLowerCase();
  const secKey = (rawSection || '').trim().toLowerCase() || undefined;

  // Legacy top-level views merged into the 10-page Nisoo Console
  if (viewKey === 'appearance') {
    return {
      view: 'roles',
      section: 'appearance',
      migratedFrom: '「外观与场景」已归入「角色 → 外观」',
    };
  }
  if (viewKey === 'media') {
    if (secKey === 'voice') {
      return {
        view: 'roles',
        section: 'voice',
        migratedFrom: '「语音与音色」已归入「角色 → 声音」',
      };
    }
    return {
      view: 'assets',
      section: secKey === 'history' ? 'history' : 'generation',
      migratedFrom: '「生图与额度」已归入「素材与生成 → 生成与额度」',
    };
  }
  if (viewKey === 'points') {
    return {
      view: 'operations',
      section: 'points',
      migratedFrom: '「积分与活动」已停用，仅保留历史说明',
    };
  }

  // Legacy section migrations within kept pages
  if (viewKey === 'security' && secKey === 'notify') {
    return {
      view: 'runtime',
      section: 'notify',
      migratedFrom: '「多渠道通知」已归入「渠道 → 通知」',
    };
  }
  if (viewKey === 'models' && secKey === 'engines') {
    return {
      view: 'models',
      section: 'routing',
      migratedFrom: '「本地自研引擎」已归入「模型 → 自动调度」',
    };
  }
  if (viewKey === 'runtime' && (secKey === 'community' || secKey === 'commands')) {
    return {
      view: 'runtime',
      section: 'chat',
      migratedFrom: '群梗、小剧场与命令策略已归入「渠道 → 群聊策略」',
    };
  }
  if (viewKey === 'system' && (secKey === 'env' || secKey === 'defaults' || secKey === 'layers')) {
    return {
      view: 'system',
      section: 'config',
      migratedFrom: '环境策略与默认开关已归入「系统 → 运行配置」',
    };
  }
  if (viewKey === 'assets' && (secKey === 'photos' || secKey === 'videos' || secKey === 'songs')) {
    return {
      view: 'assets',
      section: 'presets',
      migratedFrom: '预置图、视频与真唱歌单已归入「素材与生成 → 预置素材」',
    };
  }
  if (viewKey === 'roles' && (secKey === 'visual' || secKey === 'scenes' || secKey === 'library')) {
    return { view: 'roles', section: 'appearance' };
  }
  if (viewKey === 'roles' && secKey === 'stickers') {
    return { view: 'assets', section: 'stickers' };
  }
  if (viewKey === 'roles' && (secKey === 'personality' || secKey === 'worldbook' || secKey === 'profiles' || secKey === 'bindings' || secKey === 'styles')) {
    return {
      view: 'roles',
      section: 'cards',
      migratedFrom: '性格样本、世界书与运行档案已收纳至「角色 → 角色卡」进阶区',
    };
  }

  // Legacy v0.x flat view aliases
  const legacyV0Map: Record<string, ResolvedConsoleLocation> = {
    worldbook: { view: 'roles', section: 'cards', migratedFrom: '世界书已归入「角色 → 角色卡」进阶区' },
    samples: { view: 'roles', section: 'cards', migratedFrom: '对话样本已归入「角色 → 角色卡」进阶区' },
    visual: { view: 'roles', section: 'appearance', migratedFrom: '外观参考已归入「角色 → 外观」' },
    scenes: { view: 'roles', section: 'appearance', migratedFrom: '场景库已归入「角色 → 外观」' },
    stickers: { view: 'assets', section: 'stickers' },
    knowledge: { view: 'tools', section: 'knowledge' },
    skills: { view: 'tools', section: 'skills' },
    routing: { view: 'models', section: 'routing' },
    integrations: { view: 'runtime', section: 'channels' },
  };
  if (legacyV0Map[viewKey]) {
    return legacyV0Map[viewKey];
  }

  if (VALID_VIEWS.has(viewKey as ViewId)) {
    return { view: viewKey as ViewId, section: secKey };
  }
  return { view: 'overview', section: undefined };
}

export function extractControlPathView(pathname: string): string | null {
  const match = /^\/control(?:\/([^/?#]+))?\/?$/i.exec(pathname || '');
  if (!match) return null;
  return (match[1] || 'overview').trim();
}
