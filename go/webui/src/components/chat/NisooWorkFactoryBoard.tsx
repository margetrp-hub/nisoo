import { UiTabs, useToast } from '@ai-design-system/react';
import {
  AlertTriangle,
  ArrowUpRight,
  Check,
  CheckCheck,
  Clock,
  Cpu,
  FolderKanban,
  GitBranch,
  Plus,
  ShieldCheck,
  Sparkles,
  UserCheck,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useState } from 'react';
import { apiRequest, type Persona } from '../../lib/api';
import type { WorkspaceProject } from '../MaterialsHubView';
import type { ExecutionReceiptItem } from './ExecutionReceiptCards';

export type BoardWorkItemRecord = {
  id: string;
  kind: string;
  target: string;
  goal: string;
  state: string;
  stage?: 'planned' | 'building' | 'proving' | 'needs_you' | 'merged';
  sessionId?: string;
  workSessionId?: string;
  receiptId?: string;
  summary?: string;
  worktreeBranch?: string;
  diffStat?: string;
  reviewTarget?: string;
  reviewSummary?: string;
  staleMinutes?: number;
  isQuiet?: boolean;
  errorMessage?: string;
  createdAt?: string;
  updatedAt?: string;
};

export type SubscriptionUsageAccount = {
  id: string;
  name: string;
  source: string;
  status: string;
  tokens5h: number;
  tokens7d: number;
  estimatedCost7d?: number;
  requestCount7d?: number;
  lastModel?: string;
  paceNote?: string;
};

type MemoryRuleItem = {
  id: string;
  content?: string;
  summary?: string;
  title?: string;
  updatedAt?: string;
};

type ProjectFactorySummary = {
  detected: boolean;
  passedCount: number;
  totalCount: number;
  requiresSecondReview: boolean;
  gitPushLocked: boolean;
};

export type PlannedGoalSummary = {
  key: string;
  title: string;
  subtitle?: string;
  badge?: string;
};

export type BridgeApprovalSummary = {
  jobId: string;
  runner: string;
  goal: string;
  status: string;
  branch?: string;
};

function formatCompactTokens(n: number): string {
  if (!n || n <= 0) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

function formatAgeLabel(raw?: string): string {
  if (!raw) return '刚刚';
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return '';
  const mins = Math.max(0, Math.floor((Date.now() - ts) / 60000));
  if (mins < 1) return '<1m';
  if (mins < 60) return `${mins}m`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  if (h < 24) return m > 0 ? `${h}h ${m}m` : `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

function badgeChar(name?: string, fallback = '伙'): string {
  const clean = (name || '').trim();
  if (!clean) return fallback;
  return (Array.from(clean)[0] || fallback).toUpperCase();
}

export const NisooWorkFactoryBoard = memo(function NisooWorkFactoryBoard({
  mode,
  personaId,
  personaName,
  personas = [],
  projects = [],
  activeProjectId = '',
  nativeAssistantOptions = [],
  plannedItems,
  bridgeJobs,
  workItems,
  pendingApprovals,
  refreshKey,
  onSwitchMode,
  onRefresh,
  onOpenNewGoal,
  onDiscussInChat,
  onApproveBridge,
  onOpenSession,
  onChatWithPartner,
  onStartDirectEngine,
  onSelectProject,
  onQuickCreateProject,
  onOpenMemories,
}: {
  mode: 'kanban' | 'map';
  personaId: string;
  personaName: string;
  personas?: Persona[];
  projects?: WorkspaceProject[];
  activeProjectId?: string;
  nativeAssistantOptions?: Array<{ id: string; label: string; hint?: string }>;
  plannedItems: PlannedGoalSummary[];
  bridgeJobs: BridgeApprovalSummary[];
  workItems: BoardWorkItemRecord[];
  pendingApprovals: ExecutionReceiptItem[];
  refreshKey: number;
  onSwitchMode: (next: 'kanban' | 'map' | 'list') => void;
  onRefresh: () => Promise<void> | void;
  onOpenNewGoal: () => void;
  onDiscussInChat: (promptText: string) => void;
  onApproveBridge: (jobId: string, allow: boolean) => Promise<void> | void;
  onOpenSession?: (sessionId: string) => Promise<void> | void;
  onChatWithPartner?: (personaId: string) => Promise<void> | void;
  onStartDirectEngine?: (engineId: string) => Promise<void> | void;
  onSelectProject?: (projectId: string) => void;
  onQuickCreateProject?: (name: string) => Promise<void> | void;
  onOpenMemories?: () => void;
}) {
  const toast = useToast();
  const [memories, setMemories] = useState<MemoryRuleItem[]>([]);
  const [usageAccounts, setUsageAccounts] = useState<SubscriptionUsageAccount[]>([]);
  const [totalTokens5h, setTotalTokens5h] = useState(0);
  const [totalTokens7d, setTotalTokens7d] = useState(0);
  const [factoryByProject, setFactoryByProject] = useState<Record<string, ProjectFactorySummary>>({});
  const [busyReceiptId, setBusyReceiptId] = useState('');
  const [batchApproving, setBatchApproving] = useState(false);
  const [creatingProjOpen, setCreatingProjOpen] = useState(false);
  const [newProjName, setNewProjName] = useState('');
  const [creatingProj, setCreatingProj] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    const pid = encodeURIComponent(personaId || 'default');
    void Promise.allSettled([
      apiRequest<{ items?: MemoryRuleItem[] }>(`/api/v1/memories?personaId=${pid}&limit=6`, {
        signal: controller.signal,
      }),
      apiRequest<{
        accounts?: SubscriptionUsageAccount[];
        totalTokens5h?: number;
        totalTokens7d?: number;
      }>('/api/v1/subscriptions/usage', { signal: controller.signal }),
    ]).then(([memRes, usageRes]) => {
      if (controller.signal.aborted) return;
      if (memRes.status === 'fulfilled' && Array.isArray(memRes.value?.items)) {
        setMemories(memRes.value.items.slice(0, 6));
      } else {
        setMemories([]);
      }
      if (usageRes.status === 'fulfilled') {
        setUsageAccounts(Array.isArray(usageRes.value?.accounts) ? usageRes.value.accounts : []);
        setTotalTokens5h(Number(usageRes.value?.totalTokens5h || 0));
        setTotalTokens7d(Number(usageRes.value?.totalTokens7d || 0));
      }
    });
    return () => controller.abort();
  }, [personaId, refreshKey]);

  // Fetch OpenFactory 9-row audit badge lazily in Map view for projects with rootPath.
  useEffect(() => {
    if (mode !== 'map' || projects.length === 0) return;
    const targets = projects.filter((p) => p.rootPath && !factoryByProject[p.id]).slice(0, 6);
    if (targets.length === 0) return;
    const controller = new AbortController();
    void Promise.allSettled(
      targets.map((proj) =>
        apiRequest<ProjectFactorySummary>(`/api/v1/projects/${encodeURIComponent(proj.id)}/factory`, {
          signal: controller.signal,
        }).then((rep) => ({ id: proj.id, rep })),
      ),
    ).then((results) => {
      if (controller.signal.aborted) return;
      const patch: Record<string, ProjectFactorySummary> = {};
      for (const r of results) {
        if (r.status === 'fulfilled' && r.value?.rep) {
          patch[r.value.id] = r.value.rep;
        }
      }
      if (Object.keys(patch).length > 0) {
        setFactoryByProject((prev) => ({ ...prev, ...patch }));
      }
    });
    return () => controller.abort();
  }, [factoryByProject, mode, projects]);

  const buildingItems = useMemo(
    () =>
      workItems.filter(
        (w) => w.stage === 'building' || (!w.stage && (w.state === 'running' || w.state === 'queued')),
      ),
    [workItems],
  );

  const provingItems = useMemo(
    () => workItems.filter((w) => w.stage === 'proving' || w.state === 'proving'),
    [workItems],
  );

  const mergedItems = useMemo(
    () =>
      workItems
        .filter((w) => w.stage === 'merged' || w.state === 'completed')
        .slice(0, 12),
    [workItems],
  );

  const quietItems = useMemo(
    () => workItems.filter((w) => w.isQuiet),
    [workItems],
  );

  const awaitingBridgeJobs = useMemo(
    () => bridgeJobs.filter((j) => j.status === 'awaiting_approval'),
    [bridgeJobs],
  );

  const runningBridgeJobs = useMemo(
    () => bridgeJobs.filter((j) => j.status === 'running' || j.status === 'queued'),
    [bridgeJobs],
  );

  const totalWorking = buildingItems.length + provingItems.length + runningBridgeJobs.length;
  const totalNeedsYou = pendingApprovals.length + awaitingBridgeJobs.length;

  const activeProject = useMemo(
    () => projects.find((p) => p.id === activeProjectId) || projects[0] || null,
    [activeProjectId, projects],
  );

  const rosterCards = useMemo(() => {
    const out: Array<{
      key: string;
      id: string;
      kind: 'persona' | 'engine';
      name: string;
      subtitle: string;
      avatarUrl?: string;
      working: number;
      waiting: number;
      quiet: boolean;
      statusLine: string;
    }> = [];

    for (const p of personas) {
      const pid = p.id.toLowerCase();
      const pname = (p.name || p.id).trim();
      const matched = workItems.filter(
        (w) => w.target.toLowerCase() === pid || w.target.toLowerCase() === pname.toLowerCase(),
      );
      const active = matched.filter((w) => w.state === 'running' || w.state === 'proving');
      const waiting = pendingApprovals.filter(
        (a) => (a.source || '').toLowerCase() === pid || (a.source || '').toLowerCase() === pname.toLowerCase(),
      );
      const quietOne = active.find((w) => w.isQuiet);
      out.push({
        key: `p:${p.id}`,
        id: p.id,
        kind: 'persona',
        name: pname,
        subtitle: p.preferredEngine && p.preferredEngine !== 'default' ? `引擎 · ${p.preferredEngine}` : '主控伙伴',
        avatarUrl: p.avatarDataUri || undefined,
        working: active.length,
        waiting: waiting.length,
        quiet: Boolean(quietOne),
        statusLine: quietOne
          ? `静默 ${quietOne.staleMinutes || 6}m · ${quietOne.goal}`
          : waiting.length > 0
            ? `${waiting.length} 项等你拍板`
            : active.length > 0
              ? active[0].goal
              : '待命中',
      });
    }

    const seen = new Set(out.map((o) => o.id.toLowerCase()));
    for (const eng of nativeAssistantOptions) {
      if (!eng.id || eng.id === 'default' || seen.has(eng.id.toLowerCase())) continue;
      seen.add(eng.id.toLowerCase());
      const eid = eng.id.toLowerCase();
      const matched = workItems.filter((w) => w.target.toLowerCase() === eid);
      const active = matched.filter((w) => w.state === 'running' || w.state === 'proving');
      const waiting = pendingApprovals.filter((a) => (a.source || '').toLowerCase() === eid);
      const quietOne = active.find((w) => w.isQuiet);
      out.push({
        key: `e:${eng.id}`,
        id: eng.id,
        kind: 'engine',
        name: eng.label || eng.id,
        subtitle: eng.hint || '本机订阅引擎',
        working: active.length,
        waiting: waiting.length,
        quiet: Boolean(quietOne),
        statusLine: quietOne
          ? `静默 ${quietOne.staleMinutes || 6}m · ${quietOne.goal}`
          : waiting.length > 0
            ? `${waiting.length} 项等你拍板`
            : active.length > 0
              ? active[0].goal
              : '就绪',
      });
    }
    return out;
  }, [nativeAssistantOptions, pendingApprovals, personas, workItems]);

  const decideReceipt = useCallback(
    async (item: ExecutionReceiptItem, decision: 'approve' | 'reject') => {
      if (busyReceiptId) return;
      setBusyReceiptId(item.id);
      try {
        if (item.kind === 'decision_card') {
          await apiRequest('/api/v1/decisions/answer', {
            method: 'POST',
            body: JSON.stringify({
              id: item.id,
              actionVersion: item.actionVersion,
              selectedOptions: [],
              customText: decision === 'approve' ? '同意执行' : '暂不执行',
              actorDevice: 'webui-factory-board',
            }),
          });
        } else {
          await apiRequest('/api/v1/approvals/decide', {
            method: 'POST',
            body: JSON.stringify({
              id: item.id,
              actionVersion: item.actionVersion,
              decision,
              actorDevice: 'webui-factory-board',
            }),
          });
        }
        toast.notify({
          tone: decision === 'approve' ? 'success' : 'info',
          title: decision === 'approve' ? '已批准推进' : '已退回待调整',
          duration: 2400,
        });
        await onRefresh();
      } catch (err) {
        toast.notify({
          tone: 'danger',
          title: '处理拍板失败',
          description: err instanceof Error ? err.message : '请稍后重试',
        });
      } finally {
        setBusyReceiptId('');
      }
    },
    [busyReceiptId, onRefresh, toast],
  );

  const handleApproveAll = useCallback(async () => {
    if (batchApproving || totalNeedsYou === 0) return;
    setBatchApproving(true);
    let okCount = 0;
    try {
      for (const item of pendingApprovals) {
        try {
          if (item.kind === 'decision_card') {
            await apiRequest('/api/v1/decisions/answer', {
              method: 'POST',
              body: JSON.stringify({
                id: item.id,
                actionVersion: item.actionVersion,
                selectedOptions: [],
                customText: '同意执行',
                actorDevice: 'webui-factory-batch',
              }),
            });
          } else {
            await apiRequest('/api/v1/approvals/decide', {
              method: 'POST',
              body: JSON.stringify({
                id: item.id,
                actionVersion: item.actionVersion,
                decision: 'approve',
                actorDevice: 'webui-factory-batch',
              }),
            });
          }
          okCount++;
        } catch {
          // continue remaining items
        }
      }
      for (const job of awaitingBridgeJobs) {
        try {
          await onApproveBridge(job.jobId, true);
          okCount++;
        } catch {
          // continue remaining items
        }
      }
      toast.notify({
        tone: okCount > 0 ? 'success' : 'warning',
        title: okCount > 0 ? `已全部批准 ${okCount} 项` : '暂无可批准项',
        duration: 2600,
      });
      await onRefresh();
    } finally {
      setBatchApproving(false);
    }
  }, [awaitingBridgeJobs, batchApproving, onApproveBridge, onRefresh, pendingApprovals, toast, totalNeedsYou]);

  const submitQuickProject = async (ev: React.FormEvent) => {
    ev.preventDefault();
    const clean = newProjName.trim();
    if (!clean || !onQuickCreateProject || creatingProj) return;
    setCreatingProj(true);
    try {
      await onQuickCreateProject(clean);
      setNewProjName('');
      setCreatingProjOpen(false);
    } finally {
      setCreatingProj(false);
    }
  };

  if (mode === 'map') {
    return (
      <div className="nisoo-wf-map">
        {/* Top metrics strip */}
        <div className="nisoo-wf-map-top">
          <div className="nisoo-wf-map-stats">
            <div className="nisoo-wf-stat-cell">
              <strong className="tabular-nums">{mergedItems.length}</strong>
              <span>已完成工作</span>
            </div>
            <div className="nisoo-wf-stat-cell">
              <strong className="tabular-nums">{totalWorking}</strong>
              <span>正在干活</span>
            </div>
            <div className="nisoo-wf-stat-cell">
              <strong className="tabular-nums">{rosterCards.length}</strong>
              <span>在线伙伴与引擎</span>
            </div>
            <div className="nisoo-wf-stat-cell">
              <strong className="tabular-nums">{formatCompactTokens(totalTokens7d)}</strong>
              <span>近 7 天用量</span>
            </div>
          </div>

          <button
            type="button"
            className={`nisoo-wf-needs-pill${totalNeedsYou > 0 ? ' is-warn' : ''}`}
            onClick={() => onSwitchMode('kanban')}
          >
            <span className={`nisoo-wf-dot${totalNeedsYou > 0 ? ' is-amber' : ' is-idle'}`} aria-hidden="true" />
            <span className="tabular-nums">{totalNeedsYou} 项等你拍板</span>
          </button>
        </div>

        {/* Human root decision node */}
        <div className="nisoo-wf-human-stage">
          <div className="nisoo-wf-human-card">
            <div className="nisoo-wf-human-avatar" aria-hidden="true">
              <UserCheck size={20} strokeWidth={1.85} />
            </div>
            <div className="nisoo-wf-human-copy">
              <strong>你 · 设定目标与最终拍板</strong>
              <span>高危操作与代码合入停在这里确认</span>
              {totalNeedsYou > 0 ? (
                <button
                  type="button"
                  className="nisoo-wf-human-link"
                  onClick={() => onSwitchMode('kanban')}
                >
                  处理 {totalNeedsYou} 项待确认
                  <ArrowUpRight size={13} />
                </button>
              ) : null}
            </div>
          </div>
        </div>

        {/* Partner / Lead row */}
        <section className="nisoo-wf-map-section" aria-label="伙伴与引擎">
          <div className="nisoo-wf-section-head">
            <h2>伙伴</h2>
            <span className="tabular-nums">{rosterCards.length}</span>
          </div>
          <div className="nisoo-wf-card-grid">
            {rosterCards.map((card) => (
              <button
                key={card.key}
                type="button"
                className={`nisoo-wf-partner-card${card.waiting > 0 ? ' is-waiting' : ''}`}
                onClick={() => {
                  if (card.kind === 'persona' && onChatWithPartner) {
                    void onChatWithPartner(card.id);
                  } else if (card.kind === 'engine' && onStartDirectEngine) {
                    void onStartDirectEngine(card.id);
                  }
                }}
              >
                <div className="nisoo-wf-partner-head">
                  {card.avatarUrl ? (
                    <img src={card.avatarUrl} alt="" className="nisoo-wf-mini-avatar" />
                  ) : (
                    <span className="nisoo-wf-mini-avatar is-glyph">{badgeChar(card.name)}</span>
                  )}
                  <div className="nisoo-wf-partner-meta">
                    <strong>{card.name}</strong>
                    <small>{card.subtitle}</small>
                  </div>
                  <div className="nisoo-wf-partner-counts tabular-nums">
                    {card.working > 0 ? <span className="is-green">● {card.working}</span> : null}
                    {card.waiting > 0 ? <span className="is-amber">● {card.waiting}</span> : null}
                  </div>
                </div>
                <div className={`nisoo-wf-partner-line${card.quiet ? ' is-quiet' : ''}`}>
                  <span
                    className={`nisoo-wf-dot ${card.waiting > 0 || card.quiet ? 'is-amber' : card.working > 0 ? 'is-green' : 'is-muted'}`}
                    aria-hidden="true"
                  />
                  <span>{card.statusLine}</span>
                </div>
              </button>
            ))}
          </div>
        </section>

        {/* Project / Workspace row */}
        <section className="nisoo-wf-map-section" aria-label="项目工厂">
          <div className="nisoo-wf-section-head">
            <h2>项目</h2>
            <span className="tabular-nums">{projects.length}</span>
          </div>
          <div className="nisoo-wf-card-grid">
            {projects.map((proj) => {
              const fac = factoryByProject[proj.id];
              return (
                <button
                  key={proj.id}
                  type="button"
                  className={`nisoo-wf-project-card${proj.id === activeProjectId ? ' is-active' : ''}`}
                  onClick={() => onSelectProject?.(proj.id)}
                >
                  <div className="nisoo-wf-project-head">
                    <FolderKanban size={15} strokeWidth={1.85} aria-hidden="true" />
                    <strong>{proj.name}</strong>
                    <ArrowUpRight size={14} className="nisoo-wf-project-arrow" aria-hidden="true" />
                  </div>
                  <div className="nisoo-wf-project-avatars">
                    {rosterCards.slice(0, 5).map((r) => (
                      <span key={r.key} className="nisoo-wf-chip-dot" title={r.name}>
                        {r.avatarUrl ? <img src={r.avatarUrl} alt="" /> : badgeChar(r.name)}
                      </span>
                    ))}
                  </div>
                  <div className="nisoo-wf-project-foot">
                    {fac ? (
                      <span className="nisoo-wf-factory-badge tabular-nums">
                        <ShieldCheck size={12} />
                        工厂巡检 {fac.passedCount}/{fac.totalCount}
                      </span>
                    ) : (
                      <span className="nisoo-wf-project-path">
                        {proj.rootPath ? '已挂本地仓库' : '轻量工作空间'}
                      </span>
                    )}
                    {fac?.requiresSecondReview ? (
                      <span className="nisoo-wf-review-badge">一写一审</span>
                    ) : null}
                  </div>
                </button>
              );
            })}

            {onQuickCreateProject ? (
              creatingProjOpen ? (
                <form className="nisoo-wf-project-new-form" onSubmit={(e) => void submitQuickProject(e)}>
                  <input
                    type="text"
                    className="nisoo-goal-input"
                    value={newProjName}
                    onChange={(e) => setNewProjName(e.target.value)}
                    placeholder="输入新项目名称…"
                    autoFocus
                    required
                  />
                  <div className="nisoo-wf-project-new-ops">
                    <button
                      type="button"
                      className="nisoo-goal-btn-ghost"
                      onClick={() => {
                        setCreatingProjOpen(false);
                        setNewProjName('');
                      }}
                    >
                      取消
                    </button>
                    <button
                      type="submit"
                      className="nisoo-goal-btn-primary"
                      disabled={creatingProj || !newProjName.trim()}
                    >
                      创建
                    </button>
                  </div>
                </form>
              ) : (
                <button
                  type="button"
                  className="nisoo-wf-project-add"
                  onClick={() => setCreatingProjOpen(true)}
                >
                  <Plus size={18} strokeWidth={1.8} />
                  <strong>新建项目</strong>
                  <span>独立规则与工作空间</span>
                </button>
              )
            ) : null}
          </div>
        </section>
      </div>
    );
  }

  // Default: Kanban Build Loop (Ref #2)
  return (
    <div className="nisoo-wf-kanban-shell">
      {/* Top loop status strip */}
      <div className="nisoo-wf-loop-bar">
        <div className="nisoo-wf-loop-left">
          <span className="nisoo-wf-coord-pill">
            <Sparkles size={13} strokeWidth={1.9} />
            <strong>{personaName || '伙伴'} 统筹</strong>
          </span>
          <span className="nisoo-wf-loop-metric tabular-nums">
            <i className="nisoo-wf-dot is-green" aria-hidden="true" />
            {totalWorking} 干活中
          </span>
          <span className="nisoo-wf-loop-metric tabular-nums">
            <i className="nisoo-wf-dot is-amber" aria-hidden="true" />
            {totalNeedsYou} 等你拍板
          </span>
          {quietItems.length > 0 ? (
            <span className="nisoo-wf-quiet-pill tabular-nums" title="超过 6 分钟无进展，可点开换人接力">
              <AlertTriangle size={12} />
              {quietItems.length} 项静默
            </span>
          ) : null}
        </div>

        <div className="nisoo-wf-loop-right">
          {totalNeedsYou > 0 ? (
            <button
              type="button"
              className="nisoo-wf-approve-all-btn"
              disabled={batchApproving}
              onClick={() => void handleApproveAll()}
            >
              <CheckCheck size={14} />
              <span>{batchApproving ? '处理中…' : '全部批准'}</span>
            </button>
          ) : null}
        </div>
      </div>

      <div className="nisoo-wf-main-grid">
        {/* Left rail: Goal + Memory + Online Partners */}
        <aside className="nisoo-wf-left-rail" aria-label="目标、记忆与在线伙伴">
          <section className="nisoo-wf-rail-block">
            <div className="nisoo-wf-rail-head">
              <h3>目标</h3>
              <button
                type="button"
                className="nisoo-wf-rail-icon-btn"
                onClick={onOpenNewGoal}
                title="新建目标"
                aria-label="新建目标"
              >
                <Plus size={13} />
              </button>
            </div>
            <p className="nisoo-wf-rail-goal">
              {plannedItems[0]?.title || activeProject?.name || '把明确工作交给并行线程，关键拍板留在你手里'}
            </p>
          </section>

          <section className="nisoo-wf-rail-block">
            <div className="nisoo-wf-rail-head">
              <h3>记忆</h3>
              {onOpenMemories ? (
                <button
                  type="button"
                  className="nisoo-wf-rail-link"
                  onClick={onOpenMemories}
                >
                  全部
                </button>
              ) : null}
            </div>
            {memories.length > 0 ? (
              <ul className="nisoo-wf-memory-list">
                {memories.map((m) => {
                  const text = (m.summary || m.title || m.content || '').trim();
                  if (!text) return null;
                  return (
                    <li key={m.id}>
                      <Check size={12} className="nisoo-wf-mem-check" aria-hidden="true" />
                      <span>{text}</span>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <p className="nisoo-wf-rail-empty">沉淀的规则与偏好会显示在这里</p>
            )}
          </section>

          <section className="nisoo-wf-rail-block">
            <div className="nisoo-wf-rail-head">
              <h3>在线伙伴</h3>
              <span className="tabular-nums">{rosterCards.length}</span>
            </div>
            <div className="nisoo-wf-roster-list">
              {rosterCards.map((item) => (
                <button
                  key={item.key}
                  type="button"
                  className="nisoo-wf-roster-row"
                  onClick={() => {
                    if (item.kind === 'persona' && onChatWithPartner) {
                      void onChatWithPartner(item.id);
                    } else if (item.kind === 'engine' && onStartDirectEngine) {
                      void onStartDirectEngine(item.id);
                    }
                  }}
                >
                  {item.avatarUrl ? (
                    <img src={item.avatarUrl} alt="" className="nisoo-wf-roster-avatar" />
                  ) : (
                    <span className="nisoo-wf-roster-avatar is-glyph">{badgeChar(item.name)}</span>
                  )}
                  <span className="nisoo-wf-roster-copy">
                    <strong>{item.name}</strong>
                    <small className={item.quiet ? 'is-quiet' : undefined}>{item.statusLine}</small>
                  </span>
                </button>
              ))}
            </div>
          </section>
        </aside>

        {/* Right 5-column Kanban */}
        <div className="nisoo-wf-columns" role="region" aria-label="工作闭环看板">
          {/* Col 1: 待排 */}
          <section className="nisoo-wf-col">
            <header className="nisoo-wf-col-head">
              <span>待排</span>
              <em className="tabular-nums">{plannedItems.length}</em>
            </header>
            <div className="nisoo-wf-col-cards">
              {plannedItems.slice(0, 8).map((item) => (
                <article key={item.key} className="nisoo-wf-card">
                  <strong className="nisoo-wf-card-title">{item.title}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span>{item.badge || '待排'}</span>
                    <button
                      type="button"
                      className="nisoo-wf-card-inline-act"
                      onClick={() => onDiscussInChat(`请帮我推进并拆解这项工作：「${item.title}」`)}
                    >
                      去派活
                    </button>
                  </div>
                </article>
              ))}
              {plannedItems.length === 0 ? (
                <div className="nisoo-wf-col-empty">暂无待排事项</div>
              ) : null}
            </div>
          </section>

          {/* Col 2: 进行中 */}
          <section className="nisoo-wf-col">
            <header className="nisoo-wf-col-head">
              <span>进行中</span>
              <em className="tabular-nums">{buildingItems.length + runningBridgeJobs.length}</em>
            </header>
            <div className="nisoo-wf-col-cards">
              {buildingItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className={`nisoo-wf-card is-interactive${item.isQuiet ? ' is-quiet' : ''}`}
                  onClick={() => {
                    if (item.workSessionId && onOpenSession) void onOpenSession(item.workSessionId);
                  }}
                >
                  <strong className="nisoo-wf-card-title">{item.goal}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span className="nisoo-wf-engine-tag">{item.target}</span>
                    <span className="tabular-nums">
                      <Clock size={11} /> {formatAgeLabel(item.updatedAt || item.createdAt)}
                    </span>
                  </div>
                  {item.worktreeBranch ? (
                    <div className="nisoo-wf-branch-line">
                      <GitBranch size={11} />
                      <span>{item.worktreeBranch}</span>
                    </div>
                  ) : null}
                  {item.isQuiet ? (
                    <div className="nisoo-wf-quiet-banner">
                      <AlertTriangle size={11} />
                      <span>静默 {item.staleMinutes}m · 点击接管或换人</span>
                    </div>
                  ) : (
                    <div className="nisoo-wf-progress-track" aria-hidden="true">
                      <span className="nisoo-wf-progress-bar is-running" />
                    </div>
                  )}
                </button>
              ))}

              {runningBridgeJobs.map((job) => (
                <article key={job.jobId} className="nisoo-wf-card">
                  <strong className="nisoo-wf-card-title">{job.goal}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span className="nisoo-wf-engine-tag">{job.runner}</span>
                    {job.branch ? <span>{job.branch}</span> : null}
                  </div>
                  <div className="nisoo-wf-progress-track" aria-hidden="true">
                    <span className="nisoo-wf-progress-bar is-running" />
                  </div>
                </article>
              ))}

              {buildingItems.length === 0 && runningBridgeJobs.length === 0 ? (
                <div className="nisoo-wf-col-empty">空闲 · 对话里交代任务即并行派发</div>
              ) : null}
            </div>
          </section>

          {/* Col 3: 验收中 (One-write-one-review) */}
          <section className="nisoo-wf-col">
            <header className="nisoo-wf-col-head">
              <span>验收中</span>
              <em className="tabular-nums">{provingItems.length}</em>
            </header>
            <div className="nisoo-wf-col-cards">
              {provingItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="nisoo-wf-card is-interactive"
                  onClick={() => {
                    if (item.workSessionId && onOpenSession) void onOpenSession(item.workSessionId);
                  }}
                >
                  <strong className="nisoo-wf-card-title">{item.goal}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span className="nisoo-wf-engine-tag">
                      {item.reviewTarget ? `复核 · ${item.reviewTarget}` : item.target}
                    </span>
                    <span className="tabular-nums">{formatAgeLabel(item.updatedAt)}</span>
                  </div>
                  {item.diffStat ? <p className="nisoo-wf-card-sub">{item.diffStat}</p> : null}
                  <div className="nisoo-wf-progress-track" aria-hidden="true">
                    <span className="nisoo-wf-progress-bar is-proving" />
                  </div>
                </button>
              ))}
              {provingItems.length === 0 ? (
                <div className="nisoo-wf-col-empty">二号模型复核项会停在这里</div>
              ) : null}
            </div>
          </section>

          {/* Col 4: 等你拍板 (Amber highlight) */}
          <section className="nisoo-wf-col is-needs-you">
            <header className="nisoo-wf-col-head is-amber">
              <span>等你拍板</span>
              <em className="tabular-nums">{totalNeedsYou}</em>
            </header>
            <div className="nisoo-wf-col-cards">
              {pendingApprovals.map((item) => {
                const title = String(item.payload?.target || item.payload?.question || '受控动作待确认');
                const desc = String(item.payload?.summary || item.payload?.scope || '');
                return (
                  <article key={item.id} className="nisoo-wf-card is-approval">
                    <strong className="nisoo-wf-card-title">{title}</strong>
                    {desc ? <p className="nisoo-wf-card-sub">{desc}</p> : null}
                    <div className="nisoo-wf-card-meta">
                      <span className="nisoo-wf-engine-tag">{item.source || 'agent'}</span>
                      <span className="tabular-nums">{formatAgeLabel(item.createdAt)}</span>
                    </div>
                    <div className="nisoo-wf-approval-ops">
                      <button
                        type="button"
                        className="nisoo-wf-btn-approve"
                        disabled={busyReceiptId === item.id}
                        onClick={() => void decideReceipt(item, 'approve')}
                      >
                        <Check size={12} /> 批准
                      </button>
                      <button
                        type="button"
                        className="nisoo-wf-btn-reject"
                        disabled={busyReceiptId === item.id}
                        onClick={() => void decideReceipt(item, 'reject')}
                      >
                        <X size={12} /> 退回
                      </button>
                    </div>
                  </article>
                );
              })}

              {awaitingBridgeJobs.map((job) => (
                <article key={job.jobId} className="nisoo-wf-card is-approval">
                  <strong className="nisoo-wf-card-title">{job.goal}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span className="nisoo-wf-engine-tag">{job.runner}</span>
                    {job.branch ? <span>{job.branch}</span> : null}
                  </div>
                  <div className="nisoo-wf-approval-ops">
                    <button
                      type="button"
                      className="nisoo-wf-btn-approve"
                      onClick={() => void onApproveBridge(job.jobId, true)}
                    >
                      <Check size={12} /> 批准
                    </button>
                    <button
                      type="button"
                      className="nisoo-wf-btn-reject"
                      onClick={() => void onApproveBridge(job.jobId, false)}
                    >
                      <X size={12} /> 退回
                    </button>
                  </div>
                </article>
              ))}

              {totalNeedsYou === 0 ? (
                <div className="nisoo-wf-col-empty is-amber">当前无需拍板</div>
              ) : null}
            </div>
          </section>

          {/* Col 5: 已完成 */}
          <section className="nisoo-wf-col">
            <header className="nisoo-wf-col-head">
              <span>已完成</span>
              <em className="tabular-nums">{mergedItems.length}</em>
            </header>
            <div className="nisoo-wf-col-cards">
              {mergedItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="nisoo-wf-card is-interactive"
                  onClick={() => {
                    if (item.workSessionId && onOpenSession) void onOpenSession(item.workSessionId);
                  }}
                >
                  <strong className="nisoo-wf-card-title">{item.goal}</strong>
                  <div className="nisoo-wf-card-meta">
                    <span className="nisoo-wf-engine-tag">{item.target}</span>
                    <span className="nisoo-wf-done-stamp">
                      <Check size={11} /> 已验收
                    </span>
                  </div>
                </button>
              ))}
              {mergedItems.length === 0 ? (
                <div className="nisoo-wf-col-empty">完成的工作会沉淀在这里</div>
              ) : null}
            </div>
          </section>
        </div>
      </div>

      {/* Bottom compact multi-account subscription usage bar (OpenFactory-inspired) */}
      {usageAccounts.length > 0 ? (
        <section className="nisoo-wf-usage-strip" aria-label="订阅账号与用量">
          <div className="nisoo-wf-usage-head">
            <span className="nisoo-wf-usage-title">
              <Cpu size={13} strokeWidth={1.85} />
              <strong>订阅与渠道用量</strong>
            </span>
            <span className="nisoo-wf-usage-totals tabular-nums">
              近 5 小时 {formatCompactTokens(totalTokens5h)} · 近 7 天 {formatCompactTokens(totalTokens7d)}
            </span>
          </div>
          <div className="nisoo-wf-usage-cards">
            {usageAccounts.slice(0, 6).map((acc) => (
              <div key={acc.id} className="nisoo-wf-usage-card">
                <div className="nisoo-wf-usage-card-top">
                  <span
                    className={`nisoo-wf-dot ${acc.status === 'active' ? 'is-green' : acc.status === 'detected' ? 'is-amber' : 'is-muted'}`}
                    aria-hidden="true"
                  />
                  <strong>{acc.name}</strong>
                  <small className="tabular-nums">
                    {acc.tokens7d > 0 ? `${formatCompactTokens(acc.tokens7d)} / 7d` : '就绪'}
                  </small>
                </div>
                <div className="nisoo-wf-usage-card-sub">
                  <span>{acc.lastModel || acc.paceNote || '本机统计'}</span>
                  {acc.tokens5h > 0 ? (
                    <em className="tabular-nums">5h: {formatCompactTokens(acc.tokens5h)}</em>
                  ) : null}
                </div>
              </div>
            ))}
          </div>
        </section>
      ) : null}
    </div>
  );
});

export function WorkFactoryViewSwitch({
  value,
  onChange,
}: {
  value: 'kanban' | 'map' | 'list';
  onChange: (next: 'kanban' | 'map' | 'list') => void;
}) {
  return (
    <UiTabs
      className="nisoo-wf-view-tabs"
      variant="segment"
      size="sm"
      hidePanels
      label="切换工作视图"
      value={value}
      onValueChange={(next) => onChange(next as 'kanban' | 'map' | 'list')}
      items={[
        { value: 'kanban', label: '看板' },
        { value: 'map', label: '总览' },
        { value: 'list', label: '列表' },
      ]}
    />
  );
}
