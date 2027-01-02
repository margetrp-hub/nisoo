export type PartnerWorkItem = {
  id: string;
  title: string;
  state: string;
  updatedAt: string;
};

export type PartnerSessionThread = {
  sessionId: string;
  title: string;
  projectId?: string;
  projectName?: string;
  personaId: string;
  engineId?: string;
  nativeThreadId?: string;
  isEphemeral?: boolean;
  messageCount: number;
  lastMessagePreview?: string;
  updatedAt: string;
};

export type PartnerEngineOption = {
  value: string;
  label: string;
  group: 'auto' | 'pool' | 'harness' | 'model' | string;
  ready: boolean;
};

export type PartnerBringInCandidate = {
  key: string;
  name: string;
  detail?: string;
  sourceKind: 'local' | 'subscription' | 'native_bot' | string;
  preferredEngine: string;
  memoryScope: 'all' | 'project' | 'isolated' | string;
  permissionLevel: 'readonly' | 'approve' | 'project_write' | string;
  ready: boolean;
  alreadyAdded: boolean;
};

export type MuseBotFormState = {
  enabled: boolean;
  mode: 'responses_api' | 'space_webhook';
  apiBase: string;
  model: string;
  credentialRef: string;
  spaceWebhookUrl: string;
  revision: number;
  credentialReady: boolean;
};

export type Bot2ApiPlatformItem = {
  platform: string;
  name: string;
  model: string;
  summary: string;
  capabilities: string[];
  alreadyAdded: boolean;
  partnerId?: string;
};

export type Bot2ApiGatewayState = {
  enabled: boolean;
  baseUrl: string;
  credentialRef: string;
  credentialReady: boolean;
  syncMuseNativeBot: boolean;
  platforms: Bot2ApiPlatformItem[];
};

export type Bot2ApiProbeResult = {
  ok: boolean;
  reachable: boolean;
  status: string;
  version?: string;
  keyScope?: string;
  totalAccounts?: number;
  models?: string[];
  platformCounts?: Record<string, number>;
  latencyMs?: number;
  reason?: string;
};

export type NativeCliItem = {
  id: string;
  protocol: string;
  status: string;
  version?: string;
};

export const CLI_AGENT_META: Record<string, { label: string; shortName: string; loginCmd?: string }> = {
  codex: { label: 'Codex CLI（OpenAI 订阅）', shortName: 'Codex', loginCmd: 'codex login' },
  claude: { label: 'Claude Code（Anthropic 订阅）', shortName: 'Claude Code', loginCmd: 'claude login' },
  gemini: { label: 'Gemini CLI（Google 账号）', shortName: 'Gemini CLI', loginCmd: 'gemini' },
  antigravity: { label: 'Antigravity（agy）', shortName: 'Antigravity', loginCmd: 'agy login' },
};

export type PartnerCardView = {
  id: string;
  name: string;
  description: string;
  personality: string;
  firstMessage: string;
  avatarDataUri: string;
  tags: string[];
  sourceFormat: string;
  lifecycleTier: 'primary' | 'promoted' | 'session' | 'archived' | string;
  invitedBy: string;
  invitedSessionId: string;
  preferredEngine?: string;
  preferredEngineLabel?: string;
  sourceKind?: 'local' | 'subscription' | 'native_bot' | string;
  entityKind?: 'role' | 'agent' | 'bot' | string;
  memoryScope?: 'all' | 'project' | 'isolated' | string;
  permissionLevel?: 'readonly' | 'approve' | 'project_write' | string;
  homesteadResident: boolean;
  isPrimary: boolean;
  status: 'working' | 'resident' | 'visiting' | 'archived' | string;
  activeTaskCount: number;
  completedTaskCount: number;
  sessionCount: number;
  recentWork: PartnerWorkItem[];
  threads?: PartnerSessionThread[];
  updatedAt: string;
};

export type PartnersInventory = {
  primary: PartnerCardView | null;
  promoted: PartnerCardView[];
  sessionPartners: PartnerCardView[];
  archived: PartnerCardView[];
  homesteadResidents: PartnerCardView[];
  autoInviteEnabled: boolean;
  availableEngines?: PartnerEngineOption[];
  bringInCandidates?: PartnerBringInCandidate[];
  bestWorkerHarness?: string;
};

export type DetailTab = 'work' | 'governance' | 'profile' | 'actions';

export type PartnersHubViewProps = {
  viewMode?: 'roles' | 'agents';
  initialSelectedPartnerId?: string;
  onConsumeSelectedPartner?: () => void;
  activeSessionId?: string;
  activePersonaId?: string;
  openInviteInitially?: boolean;
  onConsumeInitialInvite?: () => void;
  onChatWithPartner: (personaId: string) => void;
  onOpenPartnerSession?: (sessionId: string) => void;
  onStartParallelSession?: (partner: PartnerCardView) => void;
  onOpenAppearance: (personaId: string) => void;
  onOpenHomestead: (personaId: string) => void;
  onOpenGoals?: () => void;
  onOpenSettingsSection?: (section: 'accounts' | 'bots' | 'providers') => void;
  onPartnersMutated?: () => void;
};

export const SOURCE_LABELS: Record<string, string> = {
  local: '本地',
  subscription: '订阅',
  native_bot: '原生',
};

export const MEMORY_OPTIONS = [
  { id: 'all', label: '全记忆' },
  { id: 'project', label: '仅项目' },
  { id: 'isolated', label: '隔离' },
] as const;

export const PERM_OPTIONS = [
  { id: 'readonly', label: '只读' },
  { id: 'approve', label: '危险先批' },
  { id: 'project_write', label: '项目可写' },
] as const;

export function memoryLabel(scope?: string): string {
  return MEMORY_OPTIONS.find((x) => x.id === scope)?.label || '全记忆';
}

export function permLabel(level?: string): string {
  return PERM_OPTIONS.find((x) => x.id === level)?.label || '危险先批';
}

export function sourceLabel(kind?: string): string {
  return SOURCE_LABELS[kind || 'local'] || '本地';
}

export function resolveEntityKind(p: PartnerCardView): 'role' | 'agent' | 'bot' {
  if (p.entityKind === 'agent' || p.entityKind === 'bot' || p.entityKind === 'role') {
    return p.entityKind;
  }
  if (p.isPrimary) return 'role';
  if (p.sourceKind === 'subscription') return 'agent';
  if (p.sourceKind === 'native_bot' || p.sourceFormat === 'partner_bring_in') return 'bot';
  return 'role';
}

export function toolShortLabel(p: PartnerCardView): string {
  const hay = `${p.name} ${p.preferredEngine || ''}`.toLowerCase();
  if (hay.includes('codex')) return 'Cx';
  if (hay.includes('claude')) return 'Cl';
  if (hay.includes('muse')) return 'Ms';
  if (hay.includes('grok')) return 'Gk';
  if (hay.includes('hark')) return 'Hk';
  if (hay.includes('cue')) return 'Cu';
  if (hay.includes('dot')) return 'Dt';
  if (hay.includes('xiaodou') || hay.includes('豆')) return 'Xd';
  if (hay.includes('hermes')) return 'Hm';
  if (hay.includes('gemini')) return 'Gm';
  return Array.from((p.name || 'B').trim()).slice(0, 2).join('').toUpperCase();
}

export function statusCopy(p: PartnerCardView): { label: string; ok: boolean } {
  const kind = resolveEntityKind(p);
  if (p.status === 'working' || p.activeTaskCount > 0) {
    return { label: `执行中 · ${p.activeTaskCount}`, ok: true };
  }
  if (kind === 'agent') {
    return p.lifecycleTier === 'archived'
      ? { label: '已停用', ok: false }
      : { label: '执行 Agent · 支持并行线程', ok: true };
  }
  if (kind === 'bot') {
    return p.lifecycleTier === 'archived'
      ? { label: '已停用', ok: false }
      : { label: '外部 BOT · 本地治理中', ok: true };
  }
  if (p.isPrimary) return { label: '主控 · 已入住家园', ok: true };
  if (p.homesteadResident) return { label: '常驻 · 已入住家园', ok: true };
  if (p.lifecycleTier === 'session') return { label: '串门中', ok: false };
  return { label: '已送走', ok: false };
}
