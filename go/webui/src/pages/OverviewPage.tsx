import { UiBadge, UiButton, UiEmptyState, UiHeartbeatDot, UiMetadataList, UiPopconfirm, UiProgress, UiSkeleton, UiStatCard, UiTabs } from '@ai-design-system/react';
import {
  AlertTriangle,
  ArrowUpCircle,
  ArrowUpRight,
  Bot,
  Cable,
  Check,
  ChevronDown,
  ChevronUp,
  Coins,
  Cpu,
  Database,
  Film,
  GitBranch,
  HeartPulse,
  HelpCircle,
  Image,
  MessageCircle,
  Palette,
  RefreshCw,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  Smile,
  Wrench,
} from 'lucide-react';
import { Suspense, lazy, useEffect, useState } from 'react';
import type { Navigate, ViewId } from '../components/AppShell';
import { fetchAvatarPack, type AvatarPackInfo } from '../components/stage/avatarPackApi';
import { TaskDetailDialog } from '../components/TaskDetailDialog';
import { Button, InfoDialog, StatusDot } from '../components/ui';
import {
  apiRequest,
  collectionItems,
  type AppearanceLibrary,
  type DashboardData,
  type InstallationCheck,
  type JsonMap,
  type MediaCapabilityStatus,
  type ObservabilityTrends,
  type StableUpdate,
  type UpdateStatus,
} from '../lib/api';
import { useVisibleInterval } from '../lib/useVisibleInterval';

const FirstLaunchSetupPage = lazy(() =>
  import('../components/FirstLaunchSetupPage').then((m) => ({ default: m.FirstLaunchSetupPage })),
);

type OverviewTab = 'signal' | 'governance';

const readinessViews: Partial<Record<string, { view: ViewId; section?: string }>> = {
  runtime_token: { view: 'system', section: 'credentials' },
  model_provider: { view: 'models', section: 'connections' },
  semantic_provider: { view: 'system', section: 'credentials' },
  qq_official: { view: 'runtime', section: 'channels' },
  grok: { view: 'models', section: 'search' },
  image: { view: 'assets', section: 'generation' },
  ops: { view: 'runtime', section: 'notify' },
};

const checkCopy: Record<string, { label: string; detail: string }> = {
  admin_token: { label: '后台登录保护', detail: '引导阶段用于管理员登录鉴权的根令牌。' },
  runtime_token: { label: '服务之间的连接密钥', detail: '可在「系统 -> 凭据」保存。' },
  encryption_key: { label: '运行数据加密', detail: '引导期磁盘加解密根密钥，由启动环境托管。' },
  model_provider: { label: '聊天模型凭据', detail: '可在「模型 -> 供应商」及「系统 -> 凭据」完成配置。' },
  semantic_provider: { label: '语义搜索服务', detail: '可在「系统 -> 凭据」配置 Embedding 服务密钥与检索策略。' },
  qq_official: { label: 'QQ 平台连接', detail: '在「渠道 -> 渠道连接」管理。' },
  grok: { label: '搜索与多媒体服务', detail: '在「模型 -> 搜索」及「系统 -> 凭据」配置。' },
  image: { label: '图片生成服务', detail: '在「素材与生成 -> 生成与额度」管理生图策略与模型。' },
};

const zhOverviewNumber = new Intl.NumberFormat('zh-CN');
const zhOverviewDateTime = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  timeZone: 'Asia/Shanghai',
});

function numberValue(value: number | undefined) {
  return value === undefined ? '—' : zhOverviewNumber.format(value);
}

function updateStateLabel(state: string) {
  return (
    ({
      idle: '已就绪',
      pending: '等待执行',
      running: '升级中',
      succeeded: '升级完成',
      failed: '升级失败',
    } as Record<string, string>)[state] || state
  );
}

function capabilityStatusLabel(capability?: MediaCapabilityStatus) {
  if (!capability) return '暂无记录';
  if (capability.probeHealthy === false) return '接口连接异常';
  if (capability.status === 'degraded') return (capability.failureCount || 0) > 0 ? '近期生成异常' : '生成状态待检查';
  if (capability.status === 'available' && (capability.successCount || 0) > 0) return '已有成功记录';
  return '尚未验证生成';
}

function capabilityStatusDetail(capability?: MediaCapabilityStatus) {
  if (capability?.probeHealthy === false) return '接口检查未通过，点击排查模型连接';
  return '按实际生成记录判断';
}

function capabilityTone(capability?: MediaCapabilityStatus): 'ok' | 'warn' | 'bad' | 'idle' {
  if (!capability) return 'idle';
  if (capability.probeHealthy === false) return 'bad';
  if (capability.status === 'degraded') return 'warn';
  if (capability.status === 'available' && (capability.successCount || 0) > 0) return 'ok';
  return 'idle';
}

function runStateLabel(state: string) {
  return (
    ({
      received: '已收到',
      queued: '排队中',
      running: '执行中',
      prepared: '等待发送',
      delivered: '已发送',
      failed: '失败',
      cancelled: '已取消',
      ignored: '未回复',
      completed: '已完成',
      succeeded: '已完成',
      superseded: '已被新任务替代',
    } as Record<string, string>)[state] || '查看任务状态'
  );
}

function recentTime(value: unknown) {
  if (typeof value !== 'string' || !Number.isFinite(Date.parse(value))) return '时间未记录';
  return zhOverviewDateTime.format(new Date(value));
}

const participationFailures: Record<string, string> = {
  route: '模型配置不可用',
  connection: '服务连接异常',
  credential: '缺少连接凭据',
  timeout: '判断超时',
  cancelled: '判断被取消',
  provider_http: '上游接口报错',
  invalid_response: '回复格式不正确',
  context: '上下文准备失败',
};

function breathClassForTone(tone: 'ok' | 'warn' | 'bad' | 'idle'): string {
  switch (tone) {
    case 'ok':
      return 'erdai-card-breath is-breath-live';
    case 'warn':
      return 'erdai-card-breath is-breath-attention';
    case 'bad':
      return 'erdai-card-breath is-breath-alert';
    default:
      return 'erdai-card-breath is-breath-working';
  }
}

export function OverviewPage({
  data,
  section,
  activeInstanceId,
  onNavigate,
  onOpenChat,
  onRefresh,
}: {
  data: DashboardData;
  /** 控制台总览页签（consoleNav: signal 运行状态 / action 待处理 / activity 最近运行），一屏一焦点分开渲染。 */
  section?: string;
  activeInstanceId?: string;
  onNavigate: Navigate;
  onOpenChat?: () => void;
  onRefresh?: () => Promise<void> | void;
}) {
  const overviewSection = section === 'action' || section === 'activity' ? section : 'signal';
  const [dialogOpen, setDialogOpen] = useState(false);
  const [quickSetupOpen, setQuickSetupOpen] = useState(false);
  const [checkDialog, setCheckDialog] = useState<InstallationCheck | null>(null);
  const [activeTab, setActiveTab] = useState<OverviewTab>(() => {
    try {
      return window.sessionStorage.getItem('nisoo:overview-tab:v1') === 'governance' ? 'governance' : 'signal';
    } catch {
      return 'signal';
    }
  });
  const [sceneMode, setSceneMode] = useState<'personal' | 'community'>(() => {
    try {
      return window.sessionStorage.getItem('nisoo:overview-scene:v1') === 'community' ? 'community' : 'personal';
    } catch {
      return 'personal';
    }
  });
  const handleSceneChange = (next: 'personal' | 'community') => {
    setSceneMode(next);
    try { window.sessionStorage.setItem('nisoo:overview-scene:v1', next); } catch { /* ignore */ }
  };
  const handleTabChange = (next: OverviewTab) => {
    setActiveTab(next);
    try { window.sessionStorage.setItem('nisoo:overview-tab:v1', next); } catch { /* ignore */ }
  };
  const [avatarPack, setAvatarPack] = useState<AvatarPackInfo | null>(null);
  const [incidentsExpanded, setIncidentsExpanded] = useState(false);
  const [update, setUpdate] = useState<StableUpdate | null>(null);
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [checkingUpdate, setCheckingUpdate] = useState(false);
  const [requestingUpdate, setRequestingUpdate] = useState(false);
  const [updateError, setUpdateError] = useState('');
  const [recentRuns, setRecentRuns] = useState<JsonMap[] | null>(null);
  const [platforms, setPlatforms] = useState<JsonMap[] | null>(null);
  const [appearanceName, setAppearanceName] = useState('读取中…');
  const [runsError, setRunsError] = useState('');
  const [platformError, setPlatformError] = useState('');
  const [detailsNonce, setDetailsNonce] = useState(0);
  const [taskRunId, setTaskRunId] = useState<string | null>(null);
  const [trends, setTrends] = useState<ObservabilityTrends | null>(null);
  const [localEngines, setLocalEngines] = useState<{
    engines?: Array<{ id?: string; name?: string; configured?: boolean; healthy?: boolean; latencyMs?: number; details?: JsonMap }>;
    summary?: { configured?: number; healthy?: number; total?: number };
  } | null>(null);

  const counts = data.overview.counts || {};
  const models = data.overview.models || {};
  const observability = data.observability || {};
  const participation = observability.groupParticipation;
  const activeInstance =
    (data.agentInstances.items || []).find((instance) => instance.id === activeInstanceId) ||
    data.agentInstances.items?.[0];
  const activePersona = (data.personas.items || []).find(
    (persona) =>
      persona.id ===
      (data.config.activePersonaId || (activeInstance?.enabled === true ? activeInstance.personaId : '') || activeInstance?.personaId),
  );
  const missingChecks = data.installation.checks.filter((check) => check.required && !check.configured);
  const remainingChecks = data.installation.checks.filter((check) => !check.required || check.configured);
  const totalChecks = Math.max(1, data.installation.checks.length);
  const connectedPlatforms = platforms?.filter((platform) => platform.status === 'connected').length || 0;
  const showQuickSetupBanner = data.installation.lifecycle === 'setup_required' || !models.configured;
  const upstreamAlerts = (models.configured || 0) > 0 ? (trends?.alerts || []) : [];

  const northStar = data.overview.northStar;
  const memoryRecall24h = observability.memory?.recallCount24h || 0;
  const retrievalQuery24h = observability.retrieval?.queryCount24h || 0;
  const personalKnowledgeTotal = memoryRecall24h + retrievalQuery24h;
  const hasTelemetrySamples = Boolean(
    northStar?.samples?.latency ||
      (sceneMode === 'community' ? northStar?.samples?.group : personalKnowledgeTotal > 0) ||
      northStar?.samples?.media ||
      northStar?.samples?.model,
  );

  const facts = [
    ['数据结构版本', data.overview.schemaVersion === undefined ? '未读取' : `v${data.overview.schemaVersion}`],
    ['模型接口检查', `${numberValue(models.healthy)} 正常 / ${numberValue(models.unhealthy)} 异常`],
    [
      '模型分工方式',
      ({ auto: '自动选择', manual: '手动指定', locked: '锁定模型' } as Record<string, string>)[
        data.overview.routing?.mode || ''
      ] ||
        data.overview.routing?.mode ||
        '未读取',
    ],
    ['自动学习', data.config.learningEnabled === undefined ? '未读取' : data.config.learningEnabled ? '已启用' : '已关闭'],
    ['图片生成', capabilityStatusLabel(observability.media?.image)],
    ['视频生成', capabilityStatusLabel(observability.media?.video)],
    ['查询知识（24 小时）', `${numberValue(observability.retrieval?.queryCount24h)} 次`],
    ['查询记忆（24 小时）', `${numberValue(observability.memory?.recallCount24h)} 次`],
  ];

  useEffect(() => {
    const ctrl = new AbortController();
    const opts = { signal: ctrl.signal };
    setRecentRuns(null);
    setPlatforms(null);
    setRunsError('');
    setPlatformError('');
    void Promise.allSettled([
      apiRequest<unknown>('/api/v1/runs', opts)
        .then((value) => {
          if (!ctrl.signal.aborted) setRecentRuns(collectionItems<JsonMap>(value).slice(0, 5));
        })
        .catch((cause) => {
          if (!ctrl.signal.aborted) setRunsError(cause instanceof Error ? cause.message : '任务记录读取失败');
        }),
      apiRequest<unknown>('/api/v1/platforms/runtime-status', opts)
        .then((value) => {
          if (!ctrl.signal.aborted) setPlatforms(collectionItems<JsonMap>(value));
        })
        .catch((cause) => {
          if (!ctrl.signal.aborted) setPlatformError(cause instanceof Error ? cause.message : '平台状态读取失败');
        }),
      apiRequest<ObservabilityTrends>('/api/v1/observability/trends', opts)
        .then((value) => {
          if (!ctrl.signal.aborted) setTrends(value);
        })
        .catch(() => {}),
      apiRequest<{
        engines?: Array<{ id?: string; name?: string; configured?: boolean; healthy?: boolean; latencyMs?: number; details?: JsonMap }>;
        summary?: { configured?: number; healthy?: number; total?: number };
      }>('/api/v1/system/local-engines', opts)
        .then((value) => {
          if (!ctrl.signal.aborted) setLocalEngines(value);
        })
        .catch(() => {}),
    ]);
    return () => {
      ctrl.abort();
    };
  }, [data, detailsNonce]);

  const activePersonaId = activePersona?.id || '';

  useEffect(() => {
    if (!activePersonaId) {
      setAppearanceName('先选择角色');
      return;
    }
    const ctrl = new AbortController();
    setAppearanceName('读取中…');
    apiRequest<{ libraryId?: string; library?: AppearanceLibrary }>(
      `/api/v1/personas/${encodeURIComponent(activePersonaId)}/appearance-library?namespace=default`,
      { signal: ctrl.signal },
    )
      .then((value) => {
        if (!ctrl.signal.aborted) setAppearanceName(value.library?.name || (value.libraryId ? '已关联外观库' : '尚未选择'));
      })
      .catch(() => {
        if (!ctrl.signal.aborted) setAppearanceName('暂时无法读取');
      });
    void fetchAvatarPack(activePersonaId)
      .then((pack) => {
        if (!ctrl.signal.aborted) setAvatarPack(pack);
      })
      .catch(() => {});
    return () => {
      ctrl.abort();
    };
  }, [activePersonaId, detailsNonce]);

  const isUpdateRunning = updateStatus?.state === 'pending' || updateStatus?.state === 'running';
  useVisibleInterval(
    async (signal) => {
      try {
        const next = await apiRequest<UpdateStatus>('/api/v1/update/status', { signal });
        if (!signal.aborted) setUpdateStatus(next);
      } catch (cause) {
        if (signal.aborted || (cause instanceof Error && cause.name === 'AbortError')) return;
        setUpdateError(cause instanceof Error ? cause.message : '升级状态读取失败');
      }
    },
    3000,
    isUpdateRunning,
  );

  const handleCheckUpdate = async () => {
    setCheckingUpdate(true);
    setUpdateError('');
    try {
      const [stable, status] = await Promise.all([
        apiRequest<StableUpdate>('/api/v1/update/check'),
        apiRequest<UpdateStatus>('/api/v1/update/status'),
      ]);
      setUpdate(stable);
      setUpdateStatus(status);
    } catch (cause) {
      setUpdateError(cause instanceof Error ? cause.message : '新版本检查失败');
    } finally {
      setCheckingUpdate(false);
    }
  };

  const latencyPoints = trends?.latencySeries || [];
  const dailyBars = trends?.dailyUsage || [];
  const maxLatency = Math.max(1, ...latencyPoints.map((pt) => pt.avgLatencyMs || 0));
  const maxCalls = Math.max(1, ...dailyBars.map((d) => d.calls || 0));
  const sparkPoints =
    latencyPoints.length > 1
      ? latencyPoints
          .map((pt, idx) => {
            const x = (idx / (latencyPoints.length - 1)) * 272 + 4;
            const y = 60 - Math.min(52, Math.max(6, Math.round(((pt.avgLatencyMs || 0) / maxLatency) * 48)));
            return `${x.toFixed(1)},${y.toFixed(1)}`;
          })
          .join(' ')
      : latencyPoints.length === 1
        ? '4,34 276,34'
        : '4,48 276,48';
  const latestPt = latencyPoints[latencyPoints.length - 1];
  const totals = trends?.usageTotals;

  const platformTone: 'ok' | 'warn' | 'bad' | 'idle' = platformError
    ? 'bad'
    : connectedPlatforms > 0
      ? 'ok'
      : 'idle';
  const modelTone: 'ok' | 'warn' | 'bad' | 'idle' =
    (models.healthy || 0) > 0 ? 'ok' : (models.configured || 0) > 0 ? 'warn' : 'idle';

  return (
    <div className="bento-overview">
      {/* 1. 顶部紧凑命令头 */}
      <header className="bento-header">
        <div className="bento-header-main">
          <div className="bento-title-row">
            <h1>{activeInstance?.displayName || 'Nisoo'}</h1>
            <button
              className={`bento-instance-chip ${activeInstance?.enabled ? 'is-enabled' : 'is-disabled'}`}
              type="button"
              onClick={() => onNavigate('runtime', 'instances')}
              title="前往管理机器人实例状态"
            >
              <StatusDot tone={activeInstance?.enabled === true ? 'ok' : 'idle'} />
              <span>
                {activeInstance?.enabled === true
                  ? '机器人已启用'
                  : activeInstance?.enabled === false
                    ? '机器人已停用'
                    : '管理机器人'}
              </span>
              <ArrowUpRight size={13} />
            </button>
            {(models.configured || 0) > 0 ? (
              <UiHeartbeatDot
                label={upstreamAlerts.length > 0 ? '上游通道异常' : modelTone === 'ok' ? '引擎脉搏正常' : '模型待验证'}
                status={upstreamAlerts.length > 0 ? 'degraded' : modelTone === 'ok' ? 'alive' : 'degraded'}
              />
            ) : (
              <UiBadge tone="neutral">尚未连接模型</UiBadge>
            )}
          </div>
          <p className="bento-subtitle">
            <span>场景：{sceneMode === 'personal' ? '个人桌面智能体' : '外部社群分身'}</span>
            <span className="bento-dot" aria-hidden="true">·</span>
            <span>角色：{activePersona?.name || activePersona?.id || '尚未选择'}</span>
            <span className="bento-dot" aria-hidden="true">·</span>
            <span>外观：{appearanceName}</span>
          </p>
        </div>
        <div className="bento-header-actions">
          <UiButton size="sm" variant="ghost" onClick={() => setDialogOpen(true)}>
            <HelpCircle size={14} />
            使用说明
          </UiButton>
          <UiButton size="sm" variant="secondary" disabled={checkingUpdate} onClick={() => void handleCheckUpdate()}>
            <RefreshCw size={14} className={checkingUpdate ? 'spin' : ''} />
            {checkingUpdate ? '检查中…' : '检查新版本'}
          </UiButton>
          {!showQuickSetupBanner ? (
            <UiButton size="sm" variant="ghost" onClick={() => setQuickSetupOpen(true)}>
              <SlidersHorizontal size={14} />
              快速向导
            </UiButton>
          ) : null}
        </div>
      </header>

      {overviewSection !== 'activity' ? (<>
      {/* 场景切换分段带（去外框，直接平铺于命令头下方） */}
      <div className="bento-scene-bar">
        <UiTabs
          label="使用场景切换"
          variant="segment"
          value={sceneMode}
          onValueChange={(value) => handleSceneChange(value as 'personal' | 'community')}
          items={[
            { value: 'personal', label: '个人桌面智能体' },
            {
              value: 'community',
              label: connectedPlatforms > 0 ? `社群分身（${connectedPlatforms} 个在线）` : '社群分身（QQ · 飞书 · 群聊）',
            },
          ]}
        />
      </div>

      {/* 2. 首屏第一优先级：30 秒极简配置引导条 */}
      {showQuickSetupBanner ? (
        <section className="bento-onboarding erdai-card-breath is-breath-attention" aria-label="首次使用配置引导">
          <div className="bento-onboarding-copy">
            <span className="bento-onboarding-icon" aria-hidden="true">
              <SlidersHorizontal size={18} />
            </span>
            <div>
              <strong>尚未连接默认模型</strong>
              <p>填入 1 个 API Key 或选本机 Ollama 即可开聊。</p>
            </div>
          </div>
          <div className="bento-onboarding-actions">
            <UiButton size="sm" variant="primary" onClick={() => setQuickSetupOpen(true)}>
              <SlidersHorizontal size={14} />
              立即极简配置
            </UiButton>
          </div>
        </section>
      ) : null}

      {/* 3. 聚合折叠式上游通道异常中心（默认收起为 1 条精炼摘要） */}
      {upstreamAlerts.length > 0 ? (
        <section className="bento-incidents erdai-card-breath is-breath-alert" role="alert" aria-label="上游通道异常告警">
          <div className="bento-incidents-summary">
            <div className="bento-incidents-lead">
              <span className="bento-incident-badge">
                <AlertTriangle size={14} />
              </span>
              <div className="bento-incidents-text">
                <strong>发现 {upstreamAlerts.length} 个上游通道异常</strong>
                <span>
                  {upstreamAlerts[0].endpointId}（{upstreamAlerts[0].model || '未标注模型'}）：{upstreamAlerts[0].summary}
                  {upstreamAlerts.length > 1 ? ` 等 ${upstreamAlerts.length} 项` : ''}
                </span>
              </div>
            </div>
            <div className="bento-incidents-actions">
              {upstreamAlerts.length > 1 ? (
                <UiButton
                  size="sm"
                  variant="ghost"
                  onClick={() => setIncidentsExpanded((expanded) => !expanded)}
                >
                  {incidentsExpanded ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
                  {incidentsExpanded ? '收起明细' : `展开全部 (${upstreamAlerts.length})`}
                </UiButton>
              ) : null}
              <UiButton size="sm" variant="secondary" onClick={() => onNavigate('models', 'connections')}>
                前往排查
              </UiButton>
            </div>
          </div>

          {incidentsExpanded ? (
            <div className="bento-incidents-list">
              {upstreamAlerts.map((alert) => (
                <div className="bento-incident-row" key={`${alert.endpointId}-${alert.code}`}>
                  <div className="bento-incident-info">
                    <strong>{alert.endpointId}</strong>
                    <span className="bento-incident-model">{alert.model || '未标注模型'}</span>
                    <small>{alert.summary}</small>
                  </div>
                  <UiButton size="sm" variant="ghost" onClick={() => onNavigate('models', 'connections')}>
                    排查
                  </UiButton>
                </div>
              ))}
            </div>
          ) : null}
        </section>
      ) : null}

      </>) : null}

      {overviewSection === 'signal' ? (<>
      {/* 4. 四枚核心状态脉搏卡（接入设计库 v1.6.0 UiStatCard） */}
      {sceneMode === 'personal' ? (
        <section className="bento-pulse-grid" aria-label="个人桌面智能体核心状态">
          <button type="button" className={`bento-stat-trigger ${breathClassForTone(modelTone)}`} onClick={() => onNavigate('models', 'connections')}>
            <UiStatCard
              label="模型大脑通道"
              value={numberValue(models.healthy)}
              unit={`/ ${numberValue(models.configured)}`}
              delta={modelTone === 'ok' ? '通道健康' : modelTone === 'warn' ? '待验证' : '未配置'}
              deltaTone={modelTone === 'ok' ? 'success' : modelTone === 'warn' ? 'warning' : 'neutral'}
              hint="探针健康 / 已配置端点"
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(personalKnowledgeTotal > 0 ? 'ok' : 'idle')}`} onClick={() => onNavigate('memories', 'relationships')}>
            <UiStatCard
              label="个人记忆与知识"
              period="24h"
              value={numberValue(personalKnowledgeTotal)}
              unit="次召回"
              delta={personalKnowledgeTotal > 0 ? '已触发' : '待积累'}
              deltaTone={personalKnowledgeTotal > 0 ? 'success' : 'neutral'}
              hint={`记忆 ${numberValue(memoryRecall24h)} · 知识 ${numberValue(retrievalQuery24h)}`}
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(capabilityTone(observability.media?.image))}`} onClick={() => onNavigate('assets', 'generation')}>
            <UiStatCard
              label="图片生成"
              value={capabilityStatusLabel(observability.media?.image)}
              delta={
                capabilityTone(observability.media?.image) === 'ok'
                  ? '正常'
                  : capabilityTone(observability.media?.image) === 'bad'
                    ? '异常'
                    : capabilityTone(observability.media?.image) === 'warn'
                      ? '注意'
                      : '待检'
              }
              deltaTone={
                capabilityTone(observability.media?.image) === 'ok'
                  ? 'success'
                  : capabilityTone(observability.media?.image) === 'bad'
                    ? 'danger'
                    : capabilityTone(observability.media?.image) === 'warn'
                      ? 'warning'
                      : 'neutral'
              }
              hint={capabilityStatusDetail(observability.media?.image)}
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(capabilityTone(observability.media?.video))}`} onClick={() => onNavigate('assets', 'generation')}>
            <UiStatCard
              label="视频生成"
              value={capabilityStatusLabel(observability.media?.video)}
              delta={
                capabilityTone(observability.media?.video) === 'ok'
                  ? '正常'
                  : capabilityTone(observability.media?.video) === 'bad'
                    ? '异常'
                    : capabilityTone(observability.media?.video) === 'warn'
                      ? '注意'
                      : '待检'
              }
              deltaTone={
                capabilityTone(observability.media?.video) === 'ok'
                  ? 'success'
                  : capabilityTone(observability.media?.video) === 'bad'
                    ? 'danger'
                    : capabilityTone(observability.media?.video) === 'warn'
                      ? 'warning'
                      : 'neutral'
              }
              hint={capabilityStatusDetail(observability.media?.video)}
            />
          </button>
        </section>
      ) : (
        <section className="bento-pulse-grid" aria-label="外部社群分身核心状态">
          <button type="button" className={`bento-stat-trigger ${breathClassForTone(platformTone)}`} onClick={() => onNavigate('runtime', 'channels')}>
            <UiStatCard
              label="外部平台连接"
              value={
                platformError
                  ? '读取失败'
                  : platforms === null
                    ? '读取中…'
                    : platforms.length
                      ? `${connectedPlatforms} / ${platforms.length}`
                      : '尚无连接'
              }
              delta={platformTone === 'ok' ? '已在线' : platformTone === 'bad' ? '异常' : '未接入'}
              deltaTone={platformTone === 'ok' ? 'success' : platformTone === 'bad' ? 'danger' : 'neutral'}
              hint={platforms?.length ? '已连接 / 已登记 QQ · 飞书等渠道' : '按需接入外部群聊平台'}
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(northStar?.samples?.group ? 'ok' : 'idle')}`} onClick={() => onNavigate('runtime', 'instances')}>
            <UiStatCard
              label="群聊回复率"
              period="24h"
              value={
                northStar?.samples?.group && northStar.groupReplyRate != null
                  ? `${(northStar.groupReplyRate * 100).toFixed(1)}%`
                  : '—'
              }
              delta={northStar?.samples?.group ? '统计中' : '待接入'}
              deltaTone={northStar?.samples?.group ? 'success' : 'neutral'}
              hint={northStar?.samples?.group ? `${numberValue(northStar.samples.group)} 条群消息触发` : '待接入群聊渠道后统计'}
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(participation?.attempts ? 'ok' : 'idle')}`} onClick={() => onNavigate('runtime')}>
            <UiStatCard
              label="群内模型判断"
              period="24h"
              value={numberValue(participation?.attempts || 0)}
              unit="次"
              delta={participation?.attempts ? '运行中' : '空闲'}
              deltaTone={participation?.attempts ? 'success' : 'neutral'}
              hint={`建议接话 ${numberValue(participation?.replies || 0)} · 忽略 ${numberValue(participation?.ignored || 0)}`}
            />
          </button>

          <button type="button" className={`bento-stat-trigger ${breathClassForTone(modelTone)}`} onClick={() => onNavigate('models', 'connections')}>
            <UiStatCard
              label="模型通道健康"
              value={(models.configured || 0) > 0 ? numberValue(models.healthy) : '—'}
              unit={(models.configured || 0) > 0 ? `/ ${numberValue(models.configured)}` : ''}
              delta={modelTone === 'ok' ? '通道健康' : modelTone === 'warn' ? '待验证' : '尚未配置'}
              deltaTone={modelTone === 'ok' ? 'success' : modelTone === 'warn' ? 'warning' : 'neutral'}
              hint={(models.configured || 0) > 0 ? '探针健康 / 已配置端点' : '尚未连接模型，点击快速连接'}
            />
          </button>
        </section>
      )}

      {/* 5. 紧凑 24h 体验遥测带 + 双趋势图 */}
      <section className="bento-telemetry-section" aria-label="24 小时遥测与 7 日运行趋势">
        <div className={`bento-telemetry-strip erdai-card-breath ${hasTelemetrySamples ? 'is-breath-live' : 'is-breath-working'}`}>
          <div className="bento-telemetry-strip-head">
            <span>{sceneMode === 'personal' ? '近 24 小时个人交互遥测' : '近 24 小时社群分身遥测'}</span>
            <UiBadge tone={hasTelemetrySamples ? 'accent' : 'neutral'}>
              {hasTelemetrySamples ? '已采样统计' : '等待对话采集样本'}
            </UiBadge>
          </div>
          <div className="bento-telemetry-cells">
            <div className="bento-telemetry-cell">
              <span>响应耗时 P50 / P95</span>
              <strong className="tabular-nums">
                {northStar?.samples?.latency && northStar.latencyP50Ms != null
                  ? `${numberValue(northStar.latencyP50Ms)} / ${numberValue(northStar.latencyP95Ms ?? northStar.latencyP50Ms)} ms`
                  : '—'}
              </strong>
              <small>
                {northStar?.samples?.latency ? `${numberValue(northStar.samples.latency)} 次回复` : '待采集回复样本'}
              </small>
            </div>
            {sceneMode === 'personal' ? (
              <div className="bento-telemetry-cell">
                <span>记忆与知识检索 (24h)</span>
                <strong className="tabular-nums">{personalKnowledgeTotal > 0 ? numberValue(personalKnowledgeTotal) : '—'}</strong>
                <small>
                  记忆 {numberValue(memoryRecall24h)} 次 · 知识 {numberValue(retrievalQuery24h)} 次
                </small>
              </div>
            ) : (
              <div className="bento-telemetry-cell">
                <span>群聊回复率</span>
                <strong className="tabular-nums">
                  {northStar?.samples?.group && northStar.groupReplyRate != null
                    ? `${(northStar.groupReplyRate * 100).toFixed(1)}%`
                    : '—'}
                </strong>
                <small>
                  {northStar?.samples?.group ? `${numberValue(northStar.samples.group)} 条群触发` : '待采集群聊触发'}
                </small>
              </div>
            )}
            <div className="bento-telemetry-cell">
              <span>媒体首出合格率</span>
              <strong className="tabular-nums">
                {northStar?.samples?.media && northStar.mediaFirstPassRate != null
                  ? `${(northStar.mediaFirstPassRate * 100).toFixed(1)}%`
                  : '—'}
              </strong>
              <small>
                {northStar?.samples?.media ? `${numberValue(northStar.samples.media)} 次媒体质检` : '待采集媒体质检'}
              </small>
            </div>
            <div className="bento-telemetry-cell">
              <span>模型回退率</span>
              <strong className="tabular-nums">
                {northStar?.samples?.model && northStar.modelFallbackRate != null
                  ? `${(northStar.modelFallbackRate * 100).toFixed(1)}%`
                  : '—'}
              </strong>
              <small>
                {northStar?.samples?.model ? `${numberValue(northStar.samples.model)} 次模型调用` : '待采集模型调用'}
              </small>
            </div>
          </div>
        </div>

        <div className="bento-trends-grid">
          <article className="bento-card bento-trend-card">
            <div className="bento-card-head">
              <div>
                <h2>近 24 小时通道延迟</h2>
              </div>
              <em className="bento-metric-pill tabular-nums">
                {latestPt ? `${latestPt.avgLatencyMs} ms · 成功 ${(latestPt.successRate * 100).toFixed(0)}%` : '等待采集'}
              </em>
            </div>
            <svg viewBox="0 0 280 68" className="bento-sparkline" role="img" aria-label="24 小时通道延迟折线图">
              <defs>
                <linearGradient id="erdaiSparkGrad" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor="currentColor" stopOpacity="0.28" />
                  <stop offset="100%" stopColor="currentColor" stopOpacity="0" />
                </linearGradient>
              </defs>
              <polygon points={`4,64 ${sparkPoints} 276,64`} fill="url(#erdaiSparkGrad)" />
              <polyline
                points={sparkPoints}
                fill="none"
                stroke="currentColor"
                strokeWidth="2.2"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </svg>
            <small className="bento-card-footnote">
              {latencyPoints.length ? `已聚合 ${latencyPoints.length} 个小时采样窗口` : '开启健康探针后自动按小时累积'}
            </small>
          </article>

          <article className="bento-card bento-trend-card">
            <div className="bento-card-head">
              <div>
                <h2>近 7 日调用与用量</h2>
              </div>
              <em className="bento-metric-pill tabular-nums">
                {totals ? `${numberValue(totals.calls)} 次 · ${numberValue(totals.totalTokens)} 词元` : '等待采集'}
              </em>
            </div>
            <svg viewBox="0 0 280 68" className="bento-bars" role="img" aria-label="7 日调用量柱状图">
              {(dailyBars.length ? dailyBars : [{ date: '-', calls: 0 }]).map((item, idx, arr) => {
                const slot = 272 / Math.max(1, arr.length);
                const barW = Math.min(26, Math.max(8, slot - 8));
                const x = 4 + idx * slot + (slot - barW) / 2;
                const barH = item.calls > 0 ? Math.max(6, Math.round((item.calls / maxCalls) * 52)) : 3;
                return (
                  <rect
                    key={`${item.date}-${idx}`}
                    x={x.toFixed(1)}
                    y={(64 - barH).toFixed(1)}
                    width={barW.toFixed(1)}
                    height={barH}
                    rx="3"
                    fill={item.calls > 0 ? 'currentColor' : 'var(--nisoo-text-faint)'} fillOpacity={item.calls > 0 ? 1 : 0.32}
                  />
                );
              })}
            </svg>
            <small className="bento-card-footnote">
              {totals?.unpricedCalls
                ? `7 日费用不完整 · ${totals.unpricedCalls} 次缺用量或单价${totals.estimatedCost>0 ? `，已知部分 $${totals.estimatedCost.toFixed(4)}` : ''}`
                : totals && totals.estimatedCost > 0
                ? `7 日估算费用 $${totals.estimatedCost.toFixed(4)}`
                : '按实际模型请求自动统计输入与输出 Token'}
            </small>
          </article>
        </div>
      </section>

      </>) : null}

      {/* 6. 按页签分开：最近任务→activity，形象/群内接话→signal，就绪/语义/直达→action */}
      <section className="bento-main-split" style={{ gridTemplateColumns: 'minmax(0, 1fr)' }}>
        {overviewSection !== 'action' ? (
        <div className="bento-main-primary">
          {overviewSection === 'activity' ? (
          <article className="bento-card">
            <div className="bento-card-head">
              <div>
                <h2>最近任务</h2>
              </div>
              <UiButton size="sm" variant="ghost" onClick={() => onNavigate('operations', 'runs')}>
                查看全部
                <ArrowUpRight size={14} />
              </UiButton>
            </div>
            {runsError ? (
              <div className="bento-empty-box" role="alert">
                <p>{runsError}</p>
                <UiButton size="sm" variant="secondary" onClick={() => setDetailsNonce((value) => value + 1)}>
                  重试
                </UiButton>
              </div>
            ) : recentRuns === null ? (
              <UiSkeleton lines={3} delayMs={160} minDurationMs={280} />
            ) : !recentRuns.length ? (
              <UiEmptyState
                illustration="empty"
                className="bento-empty-state"
                title="暂无任务记录"
                description="发起对话或接入渠道后自动显示"
              />
            ) : (
              <div className="bento-task-list">
                {recentRuns.map((run) => (
                  <button
                    className="bento-task-row"
                    type="button"
                    key={String(run.id)}
                    onClick={() => setTaskRunId(String(run.id))}
                  >
                    <span className="bento-task-state" data-state={String(run.state)}>
                      {runStateLabel(String(run.state))}
                    </span>
                    <span className="bento-task-copy">
                      <strong>{String(run.selectedModel || '对话任务')}</strong>
                      <small>
                        {String(run.transport || '平台未记录')}
                        {run.errorCode ? ' · 存在异常，点击排查详情' : ' · 点击查看执行日志'}
                      </small>
                    </span>
                    <time className="tabular-nums">{recentTime(run.createdAt)}</time>
                    <ArrowUpRight size={15} className="bento-task-arrow" />
                  </button>
                ))}
              </div>
            )}
          </article>
          ) : null}

          {overviewSection === 'signal' ? (sceneMode === 'personal' ? (
            <article className="bento-card bento-persona-showcase">
              <div className="bento-card-head">
                <div>
                  <h2>形象与开场动画</h2>
                </div>
                {onOpenChat ? (
                  <UiButton size="sm" variant="primary" onClick={onOpenChat}>
                    <Palette size={14} />
                    打开伴侣主舱换肤
                  </UiButton>
                ) : (
                  <UiButton size="sm" variant="ghost" onClick={() => onNavigate('roles', 'cards')}>
                    角色与外观
                  </UiButton>
                )}
              </div>
              <div className="bento-stat-strip bento-showcase-strip">
                <div>
                  <span>当前形象引擎</span>
                  <strong>
                    {avatarPack?.mode === 'live2d'
                      ? 'Web Live2D'
                      : avatarPack?.mode === 'states'
                        ? '8 态动态视频'
                        : '星枢灵偶'}
                  </strong>
                </div>
                <div>
                  <span>已传状态动画</span>
                  <strong className="tabular-nums">
                    {Object.keys(avatarPack?.states || {}).filter((k) => k !== 'wallpaper' && k !== 'startup').length} / 8 态
                  </strong>
                </div>
                <div>
                  <span>动态视频壁纸</span>
                  <strong>{avatarPack?.states?.wallpaper ? '已启用' : '跟随主题'}</strong>
                </div>
                <div>
                  <span>启动开场动画</span>
                  <strong>
                    {avatarPack?.states?.startup
                      ? '自定义视频'
                      : avatarPack?.skin?.startupEnabled === false
                        ? '已关闭'
                        : '内置星枢唤醒'}
                  </strong>
                </div>
              </div>
              <div className="bento-kv-list">
                <div className="bento-kv-row">
                  <span>支持导入 .erdai-skin.json 或拖入 8 态视频</span>
                  <UiButton size="sm" variant="ghost" onClick={() => onNavigate('roles', 'cards')}>
                    <Film size={13} /> 管理角色
                  </UiButton>
                </div>
              </div>
            </article>
          ) : (
            <article className="bento-card">
              <div className="bento-card-head">
                <div>
                  <h2>群内接话判断</h2>
                </div>
                <UiButton size="sm" variant="ghost" onClick={() => onNavigate('runtime')}>
                  模型来源
                </UiButton>
              </div>
              {!participation || !participation.attempts ? (
                <UiEmptyState
                  illustration="empty"
                  className="bento-empty-state"
                  title="暂无群聊接话判断"
                  description="接入群聊渠道后自动统计"
                />
              ) : (
                <div className="bento-participation-body">
                  <div className="bento-stat-strip">
                    <div>
                      <span>模型判断</span>
                      <strong className="tabular-nums">{numberValue(participation.attempts)}</strong>
                    </div>
                    <div>
                      <span>建议接话</span>
                      <strong className="tabular-nums">{numberValue(participation.replies)}</strong>
                    </div>
                    <div>
                      <span>选择不回复</span>
                      <strong className="tabular-nums">{numberValue(participation.ignored)}</strong>
                    </div>
                    <div>
                      <span>判断失败</span>
                      <strong className="tabular-nums">{numberValue(participation.errors)}</strong>
                    </div>
                  </div>
                  <div className="bento-kv-list">
                    <div className="bento-kv-row">
                      <span>平均判断耗时（含失败）</span>
                      <strong className="tabular-nums">{(participation.avgDurationMs / 1000).toFixed(1)} 秒</strong>
                    </div>
                    {Object.entries(participation.failuresByCode || {})
                      .filter(([, count]) => count > 0)
                      .map(([code, count]) => (
                        <div className="bento-kv-row" key={code}>
                          <span>{participationFailures[code] || '其他判断失败'}</span>
                          <strong className="tabular-nums">{numberValue(count)} 次</strong>
                        </div>
                      ))}
                    <div className="bento-kv-row">
                      <span>最近一次判断</span>
                      <strong className="tabular-nums">{recentTime(participation.lastAttemptAt)}</strong>
                    </div>
                  </div>
                </div>
              )}
            </article>
          )) : null}
        </div>
        ) : null}

        {overviewSection === 'action' ? (
        <div className="bento-main-secondary">
          <article className="bento-card">
            <div className="bento-card-head">
              <div>
                <h2>系统就绪检查</h2>
                {!data.installation.ready ? <p>还有 {missingChecks.length} 项待补全</p> : null}
              </div>
              <UiBadge tone={data.installation.ready ? 'success' : 'warning'} className="tabular-nums">
                {data.installation.configuredCount} / {totalChecks}
              </UiBadge>
            </div>

            <UiProgress
              label="系统就绪进度"
              value={data.installation.configuredCount}
              max={totalChecks}
              className="bento-progress"
            />

            {missingChecks.length ? (
              <div className="bento-check-list">
                {missingChecks.map((check) => (
                  <button
                    className={`bento-check-row ${check.required ? 'is-required' : 'is-optional'}`}
                    type="button"
                    key={check.id}
                    onClick={() => setCheckDialog(check)}
                  >
                    <span className="bento-check-dot" aria-hidden="true">!</span>
                    <span className="bento-check-copy">
                      <strong>{checkCopy[check.id]?.label || check.label}</strong>
                      <small>{checkCopy[check.id]?.detail || '点击查看配置要求'}</small>
                    </span>
                    <ArrowUpRight size={14} className="bento-check-arrow" />
                  </button>
                ))}
              </div>
            ) : null}

            <details className="bento-check-details">
              <summary>查看全部检查项（已就绪 {data.installation.configuredCount} 项）</summary>
              <div className="bento-check-list">
                {remainingChecks.map((check) => (
                  <button
                    type="button"
                    onClick={() => setCheckDialog(check)}
                    className={`bento-check-row ${check.configured ? 'is-ready' : 'is-optional'}`}
                    key={check.id}
                  >
                    <span className="bento-check-dot" aria-hidden="true">
                      {check.configured ? <Check size={12} strokeWidth={2.4} /> : '·'}
                    </span>
                    <span className="bento-check-copy">
                      <strong>{checkCopy[check.id]?.label || check.label}</strong>
                      <small>{check.configured ? '已配置' : '可选，尚未启用'}</small>
                    </span>
                  </button>
                ))}
              </div>
            </details>

            {platformError ? (
              <div className="bento-inline-error" role="alert">
                <span>平台连接状态暂时无法读取</span>
                <UiButton size="sm" variant="secondary" onClick={() => setDetailsNonce((value) => value + 1)}>
                  重试读取
                </UiButton>
              </div>
            ) : null}

            {updateError ? <p className="form-error">{updateError}</p> : null}

            {update ? (
              <div className={`bento-update-box ${update.updateAvailable ? 'is-available' : ''}`}>
                <div className="bento-update-meta">
                  <span>当前 v{update.currentVersion}</span>
                  <strong>{update.latestVersion ? `稳定版 v${update.latestVersion}` : '已是最新版本'}</strong>
                </div>
                <div className="bento-update-actions">
                  {update.updateAvailable && update.releaseUrl ? (
                    <a
                      className="bento-update-link"
                      href={update.releaseUrl}
                      target="_blank"
                      rel="noreferrer"
                    >
                      查看发行版
                    </a>
                  ) : null}
                  {update.updateAvailable && update.upgradeReady ? (
                    <UiPopconfirm
                      tone="warning"
                      title={`确认升级到 v${update.latestVersion}？`}
                      description="升级期间服务会短暂重启并自动恢复。"
                      confirmLabel="立即升级"
                      cancelLabel="暂不升级"
                      loading={requestingUpdate}
                      disabled={
                        !updateStatus?.agentReady ||
                        requestingUpdate ||
                        updateStatus?.state === 'pending' ||
                        updateStatus?.state === 'running'
                      }
                      onConfirm={async () => {
                        setRequestingUpdate(true);
                        setUpdateError('');
                        try {
                          const status = await apiRequest<UpdateStatus>('/api/v1/update/request', {
                            method: 'POST',
                            body: JSON.stringify({ version: update.latestVersion }),
                          });
                          setUpdateStatus(status);
                        } catch (cause) {
                          setUpdateError(cause instanceof Error ? cause.message : '升级请求失败');
                        } finally {
                          setRequestingUpdate(false);
                        }
                      }}
                      trigger={
                        <UiButton
                          size="sm"
                          variant="primary"
                          disabled={
                            !updateStatus?.agentReady ||
                            requestingUpdate ||
                            updateStatus?.state === 'pending' ||
                            updateStatus?.state === 'running'
                          }
                        >
                          <ArrowUpCircle size={14} />
                          {requestingUpdate ? '提交中' : '升级到新版本'}
                        </UiButton>
                      }
                    />
                  ) : null}
                </div>
              </div>
            ) : null}

            {updateStatus ? (
              <div className="bento-update-status">
                <span>服务器升级状态</span>
                <strong>{updateStatus.agentReady ? updateStateLabel(updateStatus.state) : '未就绪'}</strong>
                <small>{updateStatus.message || '升级任务由引擎托管，进度将实时更新'}</small>
              </div>
            ) : null}
          </article>

          <article className="bento-card">
            <div className="bento-card-head">
              <div>
                <h2>本地语义引擎</h2>
              </div>
              <UiButton size="sm" variant="ghost" onClick={() => onNavigate('models', 'routing')}>
                查看详情
                <ArrowUpRight size={14} />
              </UiButton>
            </div>
            {localEngines?.engines?.length ? (
              <div className="bento-kv-list">
                {localEngines.engines.map((eng) => {
                  const details = eng.details || {};
                  const modelTag =
                    eng.id === 'patch-sidecar'
                      ? [details.router_model, details.guard_model, details.reranker_model].filter(Boolean).join(' · ')
                      : String(details.model || '');
                  return (
                    <div className="bento-kv-row" key={eng.id || eng.name}>
                      <span className="ws-overview-eng-name">
                        <StatusDot tone={eng.healthy ? 'ok' : eng.configured ? 'bad' : 'idle'} />
                        <span>{eng.name}</span>
                      </span>
                      <strong className="tabular-nums">
                        {eng.healthy ? (modelTag || `在线 ${eng.latencyMs ?? 0}ms`) : eng.configured ? '离线待排查' : '未启用'}
                      </strong>
                    </div>
                  );
                })}
              </div>
            ) : (
              <UiSkeleton lines={3} delayMs={160} minDurationMs={280} />
            )}
          </article>

          <article className="bento-card">
            <div className="bento-card-head">
              <div>
                <h2>{sceneMode === 'personal' ? '高频功能直达' : '社群分身直达'}</h2>
              </div>
            </div>
            {sceneMode === 'personal' ? (
              <div className="bento-shortcuts-grid">
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('roles', 'cards')}>
                  <span className="bento-icon-box"><Bot size={16} /></span>
                  <div>
                    <strong>角色工坊</strong>
                    <small>人设卡、性格样本与世界书</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('roles', 'appearance')}>
                  <span className="bento-icon-box"><Palette size={16} /></span>
                  <div>
                    <strong>角色外观与场景</strong>
                    <small>写实主图、二次元锚图与场景</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('assets', 'stickers')}>
                  <span className="bento-icon-box"><Smile size={16} /></span>
                  <div>
                    <strong>素材与生成</strong>
                    <small>表情包、预置图视频、额度与历史</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('models', 'routing')}>
                  <span className="bento-icon-box"><Cpu size={16} /></span>
                  <div>
                    <strong>模型与自动调度</strong>
                    <small>端点、路由模拟与本地引擎</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('tools', 'skills')}>
                  <span className="bento-icon-box"><Wrench size={16} /></span>
                  <div>
                    <strong>工具与知识</strong>
                    <small>SKILL、MCP 与候选审核</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('roles', 'voice')}>
                  <span className="bento-icon-box"><Image size={16} /></span>
                  <div>
                    <strong>角色声音与试听</strong>
                    <small>TTS 引擎与专属声线配置</small>
                  </div>
                </button>
              </div>
            ) : (
              <div className="bento-shortcuts-grid">
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('runtime', 'instances')}>
                  <span className="bento-icon-box"><Cable size={16} /></span>
                  <div>
                    <strong>渠道与机器人</strong>
                    <small>多实例接线与平台连接器</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('runtime', 'chat')}>
                  <span className="bento-icon-box"><MessageCircle size={16} /></span>
                  <div>
                    <strong>群聊策略与小剧场</strong>
                    <small>群黑话词库、节奏与小剧场</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('models', 'routing')}>
                  <span className="bento-icon-box"><Cpu size={16} /></span>
                  <div>
                    <strong>模型与自动调度</strong>
                    <small>群判断模型与通道模拟验证</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('operations', 'points')}>
                  <span className="bento-icon-box"><Coins size={16} /></span>
                  <div>
                    <strong>运营与积分</strong>
                    <small>统一积分账本与订单核销</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('security', 'boundary')}>
                  <span className="bento-icon-box"><ShieldCheck size={16} /></span>
                  <div>
                    <strong>内容安全</strong>
                    <small>NSFW 分级锁与管理员指令</small>
                  </div>
                </button>
                <button type="button" className="bento-shortcut-tile" onClick={() => onNavigate('system', 'sync')}>
                  <span className="bento-icon-box"><Settings size={16} /></span>
                  <div>
                    <strong>同步与 Nisoo Pack</strong>
                    <small>角色包导出导入与跨端搬迁</small>
                  </div>
                </button>
              </div>
            )}
          </article>
        </div>
        ) : null}
      </section>

      {overviewSection === 'signal' ? (
      <>
      {/* 7. 底部详情与治理双标签页 */}
      <section className="bento-tabs-section" aria-label="系统运行详情与管理记录">
        <div className="bento-tabs-bar">
          <UiTabs
            label="总览面板"
            variant="segment"
            value={activeTab}
            onValueChange={(value) => handleTabChange(value as OverviewTab)}
            items={[
              { value: 'signal', label: '运行详情' },
              { value: 'governance', label: '管理记录' },
            ]}
          />
        </div>

        {activeTab === 'signal' ? (
          <div className="bento-tabs-grid">
            <article className="bento-card">
              <div className="bento-card-head">
                <div>
                  <h2>运行事实参数</h2>
                </div>
              </div>
              <UiMetadataList
                label="运行事实参数"
                className="bento-metadata-list"
                items={facts.map(([label, value], idx) => ({
                  id: `${idx}-${label}`,
                  label,
                  value,
                }))}
              />
            </article>

            <article className="bento-card">
              <div className="bento-card-head">
                <div>
                  <h2>消息处理流转</h2>
                </div>
              </div>
              <div className="bento-flow-track">
                <FlowNode label="收到消息" value={counts.transport_events} detail="累计接收记录" icon={Database} />
                <span className="bento-flow-arrow" aria-hidden="true">→</span>
                <FlowNode label="执行任务" value={counts.runs} detail="累计任务记录" icon={HeartPulse} />
                <span className="bento-flow-arrow" aria-hidden="true">→</span>
                <FlowNode label="发送回复" value={counts.deliveries} detail="累计发送记录" icon={GitBranch} />
              </div>
            </article>
          </div>
        ) : (
          <div className="bento-tabs-grid">
            <article className="bento-card">
              <div className="bento-card-head">
                <div>
                  <h2>治理与审计统计</h2>
                </div>
              </div>
              <div className="bento-stat-strip">
                <GovernanceStat label="管理员指令" value={counts.admin_directives} />
                <GovernanceStat
                  label="待审知识"
                  value={counts.knowledge_candidates}
                  tone={counts.knowledge_candidates > 0 ? 'warn' : undefined}
                />
                <GovernanceStat label="审计事件" value={counts.audit_events} />
                <GovernanceStat label="阶段事件" value={counts.run_stage_events} />
              </div>
            </article>

            <article className="bento-card">
              <div className="bento-card-head">
                <div>
                  <h2>设置与隐私说明</h2>
                </div>
              </div>
              <div className="bento-privacy-note">
                <ShieldCheck size={20} />
                <p>
                  打开后台仅读取配置，不会主动改动服务状态；密钥等敏感凭据默认脱敏显示，全局配置变更后请保存生效。
                </p>
              </div>
            </article>
          </div>
        )}
      </section>
      </>
      ) : null}

      <InfoDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        title="快速上手"
      >
        <div className="dialog-contract">
          <div>
            <span>定制角色、外观与素材</span>
            <strong>进入「角色」「素材」管理人设卡、外观参考与表情包</strong>
          </div>
          <div>
            <span>接入 QQ / 飞书群聊分身</span>
            <strong>进入「渠道」配置多实例、群黑话与小剧场</strong>
          </div>
          <div>
            <span>键盘直达任意模块</span>
            <strong>按 Ctrl + K 唤起命令中心，按 / 聚焦侧栏筛选，按 Ctrl + Z 撤销</strong>
          </div>
        </div>
      </InfoDialog>

      <InfoDialog
        open={checkDialog !== null}
        onOpenChange={(open) => {
          if (!open) setCheckDialog(null);
        }}
        title={checkDialog ? checkCopy[checkDialog.id]?.label || checkDialog.label : '配置要求'}
        description={checkDialog ? checkCopy[checkDialog.id]?.detail : undefined}
      >
        {checkDialog ? (
          <div className="installation-help">
            <p>
              {checkDialog.configured
                ? '这项基础配置已经就绪。功能是否正常，还需要结合实际任务记录判断。'
                : readinessViews[checkDialog.id]
                  ? '请前往对应单一配置页面补充并保存设置，保存后刷新首页即可生效。'
                  : '这项配置属于系统引导根密钥，由启动运行环境托管，不暴露于表单中。'}
            </p>
            {readinessViews[checkDialog.id] ? (
              <Button
                variant="primary"
                onClick={() => {
                  const dest = readinessViews[checkDialog.id]!;
                  onNavigate(dest.view, dest.section);
                  setCheckDialog(null);
                }}
              >
                前往设置
              </Button>
            ) : null}
            <details>
              <summary>技术信息</summary>
              <p>检查项：{checkDialog.id}</p>
              <p>配置来源：{checkDialog.source || '未记录'}</p>
              <p>服务端说明：{checkDialog.detail || '未记录'}</p>
            </details>
          </div>
        ) : null}
      </InfoDialog>

      <TaskDetailDialog
        runId={taskRunId}
        onClose={() => setTaskRunId(null)}
        onChanged={() => setDetailsNonce((value) => value + 1)}
      />

      {quickSetupOpen ? (
        <Suspense fallback={null}>
          <FirstLaunchSetupPage
            mode="dialog"
            initialView="local"
            open={quickSetupOpen}
            onOpenChange={setQuickSetupOpen}
            onCompleted={onRefresh}
            onOpenChat={onOpenChat}
          />
        </Suspense>
      ) : null}
    </div>
  );
}

function FlowNode({
  label,
  value,
  detail,
  icon: Icon,
}: {
  label: string;
  value?: number;
  detail: string;
  icon: typeof Database;
}) {
  return (
    <div className="bento-flow-node">
      <span className="bento-flow-icon">
        <Icon size={15} />
      </span>
      <span className="bento-flow-label">{label}</span>
      <strong className="tabular-nums">{numberValue(value)}</strong>
      <small>{detail}</small>
    </div>
  );
}

function GovernanceStat({
  label,
  value,
  tone = 'normal',
}: {
  label: string;
  value?: number;
  tone?: 'normal' | 'warn';
}) {
  return (
    <div className={`bento-gov-stat ${tone === 'warn' ? 'is-warn' : ''}`}>
      <span>{label}</span>
      <strong className="tabular-nums">{numberValue(value)}</strong>
    </div>
  );
}
