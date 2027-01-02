import type { AppearanceBundleOption } from '@ai-design-system/react';
import {
  BarChart3,
  Bell,
  Blocks,
  Bot,
  Brain,
  Check,
  Cloud,
  GitBranch,
  HardDrive,
  Keyboard,
  Lock,
  Palette,
  Server,
  Settings,
  Shield,
  Terminal,
  UserRound,
  Volume2,
} from 'lucide-react';

export type SettingsSectionId =
  | 'general'
  | 'appearance'
  | 'avatar'
  | 'voice'
  | 'shortcuts'
  | 'models'
  | 'pools'
  | 'providers'
  | 'accounts'
  | 'bots'
  | 'usage'
  | 'memory'
  | 'toolbox'
  | 'channels'
  | 'connectors'
  | 'vault'
  | 'device'
  | 'storage';

export type CanonicalSectionId = Exclude<SettingsSectionId, 'models'>;

export type SettingsNavItem = {
  id: CanonicalSectionId;
  label: string;
  subtitle: string;
  keywords: string;
  icon: typeof Settings;
};

export type SettingsNavGroup = {
  group: string;
  items: SettingsNavItem[];
};

export const SETTINGS_NAV_GROUPS: SettingsNavGroup[] = [
  {
    group: '应用',
    items: [
      {
        id: 'general',
        label: '常规',
        subtitle: '对话表现、桌面行为与应用版本。',
        keywords: '常规 general 对话 气泡 分段 桌面 关闭 托盘 置顶 桌宠 版本',
        icon: Settings,
      },
      {
        id: 'appearance',
        label: '外观',
        subtitle: '主题明暗、视觉风格、排版密度与工作台布局。',
        keywords: '外观 appearance 主题 浅色 深色 暗色 字体 字号 密度 布局 岛屿 经典 反衬 动效 气泡颜色',
        icon: Palette,
      },
      {
        id: 'avatar',
        label: '形象',
        subtitle: '2.5D 形象、静态封面与对话口吻。',
        keywords: '形象 伙伴 2.5D 封面 口吻 说话风格 哈吉米',
        icon: UserRound,
      },
      {
        id: 'voice',
        label: '语音',
        subtitle: '伴侣音色、自动朗读与语音引擎路由。',
        keywords: '语音 音色 朗读 TTS STT 声音 通话',
        icon: Volume2,
      },
      {
        id: 'shortcuts',
        label: '快捷键',
        subtitle: '工作台导航、对话输入与桌面全局热键。',
        keywords: '快捷键 keyboard shortcuts ctrl alt 热键 命令面板',
        icon: Keyboard,
      },
    ],
  },
  {
    group: '模型',
    items: [
      {
        id: 'pools',
        label: '路由池',
        subtitle: '主力、重活、轻量三组自动容灾策略，配置一次即可忘掉。',
        keywords: '路由池 routing pool magpie 主力 重活 轻量 策略 轮询 兜底 省钱 智能',
        icon: GitBranch,
      },
      {
        id: 'providers',
        label: '供应商',
        subtitle: '登记模型接口地址、多模型挂载、测通与历史清理。',
        keywords: '供应商 模型 model provider token api key 中转 claude openai gemini grok deepseek ollama 清理',
        icon: Server,
      },
      {
        id: 'accounts',
        label: '官方账号',
        subtitle: '复用本机 Codex、Claude Code、Gemini CLI 与 Magpie 订阅代理。',
        keywords: '官方账号 订阅 cli codex claude gemini antigravity agy workbuddy dsh magpie acp 登录',
        icon: Terminal,
      },
      {
        id: 'bots',
        label: '原生 Bot',
        subtitle: '接入 Meta Muse 原生连接与兼容协议外部智能体。',
        keywords: '原生 bot muse meta webhook responses agent 智能体',
        icon: Bot,
      },
      {
        id: 'usage',
        label: '用量',
        subtitle: '本机观测到的最近 24 小时调用次数与 Token 消耗。',
        keywords: '用量 usage token 统计 消耗 费用',
        icon: BarChart3,
      },
      {
        id: 'memory',
        label: '记忆',
        subtitle: '记忆提取模型与上下文预算控制。',
        keywords: '记忆 memory 预算 上下文 槽位 提取',
        icon: Brain,
      },
      {
        id: 'toolbox',
        label: '护栏',
        subtitle: '文件大脑、独立复核挑错、无收益止损与快捷流程。',
        keywords: '护栏 大脑 文件大脑 guardrails 复核 挑错 止损 历史 体检 规则 快捷流程 沉淀 反刍',
        icon: Shield,
      },
    ],
  },
  {
    group: '集成',
    items: [
      {
        id: 'channels',
        label: '通知渠道',
        subtitle: '任务推送、审批提醒与私信触达；按需开启群聊机器人模式。',
        keywords: '通知 渠道 推送 提醒 审批 群聊 机器人 聊天 bot qq 飞书 feishu lark telegram tg discord',
        icon: Bell,
      },
      {
        id: 'connectors',
        label: '插件',
        subtitle: '接入外部 MCP 工具服务或导入自定义 SKILL 技能。',
        keywords: '插件 工具 扩展 连接器 mcp skill 技能',
        icon: Blocks,
      },
      {
        id: 'vault',
        label: '密钥',
        subtitle: '本机托管的 API 密钥、平台令牌与隐私凭据。',
        keywords: '密钥 保险箱 凭据 vault secret 隐私 环境变量',
        icon: Lock,
      },
    ],
  },
  {
    group: '数据',
    items: [
      {
        id: 'device',
        label: '跨端',
        subtitle: '云端、电脑、手机无感共享同一大脑与本机接入。',
        keywords: '跨端 设备 同步 大脑 手机 扫码 二维码 中继 relay 云端 cloud 远程',
        icon: Cloud,
      },
      {
        id: 'storage',
        label: '存储',
        subtitle: '本地数据目录、脱敏配置迁移与对话导出。',
        keywords: '存储 备份 数据 目录 导出 导入 迁移 markdown 同步包',
        icon: HardDrive,
      },
    ],
  },
];

export const ALL_NAV_ITEMS: SettingsNavItem[] = SETTINGS_NAV_GROUPS.flatMap((g) => g.items);

export const FONT_SIZE_OPTIONS = [
  { value: 13, label: '小' },
  { value: 14, label: '标准' },
  { value: 15, label: '大' },
  { value: 16, label: '特大' },
] as const;

export function normalizeSectionId(tab: SettingsSectionId): CanonicalSectionId {
  if (tab === 'models') return 'providers';
  return tab;
}

export type ProSyncStatusInfo = {
  contractVersion?: string;
  edition?: string;
  deploymentMode?: string;
  runtimeVersion?: string;
  schemaVersion?: number;
};

export type ProSyncValidationPreview = {
  valid: boolean;
  contractVersion?: string;
  secretFindings?: string[];
  readyCredentialRefs?: string[];
  missingCredentialRefs?: string[];
  warnings?: string[];
  summary?: Record<string, number>;
};

export function formatDeploymentModeLabel(mode?: string): string {
  switch (mode) {
    case 'desktop_standalone':
      return '本机独立运行';
    case 'server_desktop_pro':
    case 'server_standalone':
      return '云端托管运行';
    default:
      return '标准运行';
  }
}

export function renderBundleCard(
  bundle: AppearanceBundleOption,
  isSelected: boolean,
  onSelect: () => void,
) {
  const [swBg = '#f8fafc', swAccent = '#111827', swDark = '#0f172a', swSoft = '#e2e8f0'] = bundle.swatches || [];
  const isDarkPreview = Boolean(bundle.previewDarkLock || bundle.mode === 'dark');
  const winBg = isDarkPreview ? swDark : swBg;
  const sideBg = isDarkPreview ? 'rgba(255,255,255,0.07)' : swSoft;
  const lineBg = isDarkPreview ? 'rgba(255,255,255,0.18)' : 'rgba(15,23,42,0.14)';

  return (
    <button
      key={bundle.id}
      type="button"
      className={`nisoo-theme-card${isSelected ? ' is-selected' : ''}`}
      aria-pressed={isSelected}
      onClick={onSelect}
      title={bundle.description || bundle.label}
    >
      <div className="nisoo-theme-thumb" style={{ background: winBg }}>
        <span className="nisoo-theme-thumb-side" style={{ background: sideBg }} />
        <span className="nisoo-theme-thumb-body">
          <i className="nisoo-theme-thumb-bar" style={{ background: swAccent }} />
          <i className="nisoo-theme-thumb-line" style={{ background: lineBg }} />
          <i className="nisoo-theme-thumb-line is-short" style={{ background: lineBg }} />
        </span>
        {isSelected ? (
          <span className="nisoo-theme-check" aria-hidden="true">
            <Check size={10} strokeWidth={2.8} />
          </span>
        ) : null}
      </div>
      <span className="nisoo-theme-name">{bundle.badge || bundle.label}</span>
    </button>
  );
}
