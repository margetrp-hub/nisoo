import { UiAlert, UiBadge, UiButton, useToast } from '@ai-design-system/react';
import { NisooSelect } from './NisooSelect';
import {
  Brain,
  CheckCircle2,
  History,
  Play,
  Plus,
  RefreshCw,
  SearchCheck,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Wrench,
} from 'lucide-react';
import { memo, useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';
import '../styles/nisoo-guardrails.css';

type GuardrailsConfig = {
  challengerReviewEnabled: boolean;
  stopLossZeroGainRounds: number;
  measureBeforePropose: boolean;
  highRiskApprovalGate: boolean;
  updatedAt?: string;
};

type HistoryAuditItem = {
  toolId: string;
  label: string;
  rootPath: string;
  exists: boolean;
  sessionCount: number;
  oldestAt?: string;
  newestAt?: string;
  retentionDays: number;
  meetsSixMonths: boolean;
  status: 'healthy' | 'short_retention' | 'missing';
  recommendation: string;
};

type HistoryAuditResponse = {
  targetDays: number;
  healthyCount: number;
  totalTools: number;
  items: HistoryAuditItem[];
  auditedAt: string;
};

type DistilledRuleCandidate = {
  id: string;
  title: string;
  occurrences: number;
  riskLevel: 'high' | 'medium' | 'low';
  impactLevel: 'high' | 'medium' | 'low';
  source: string;
  evidence: string;
  proposedRule: string;
};

type ToolboxPreset = {
  id: string;
  tag: string;
  title: string;
  summary: string;
  riskLevel: 'high' | 'medium' | 'low';
  impactLevel: 'high' | 'medium' | 'low';
  prompt: string;
};

type BrainScheduledSkillSummary = {
  id: string;
  name: string;
  schedule: string;
  enabled: boolean;
};

type BrainVaultStatus = {
  vaultRoot: string;
  indexPath: string;
  statusFilePath: string;
  noteCount: number;
  categories: Record<string, number>;
  indexMarkdown?: string;
  scheduledSkills?: BrainScheduledSkillSummary[];
  mountedWikis?: string[];
  updatedAt: string;
};

type BrainReflectResult = {
  ok: boolean;
  relPath: string;
  absPath?: string;
  wikilink: string;
  structuralCandidate?: boolean;
  structuralSuggestion?: string;
  persistedMemory?: boolean;
  noteCount: number;
  updatedAt?: string;
};

type BrainMeditateFinding = {
  kind: string;
  severity: string;
  path?: string;
  detail: string;
  autoPruned?: boolean;
};

type BrainMeditateReport = {
  dryRun: boolean;
  vaultNotes: number;
  prunedNotes: number;
  brokenLinks: number;
  oversizedNotes: number;
  skillsAudited: number;
  scheduledSkills: number;
  memoryDream?: {
    scanned: number;
    deduplicated: number;
    expiredCleaned: number;
    kept: number;
  };
  findings: BrainMeditateFinding[];
  executedAt: string;
};

type BrainRuminateCandidate = {
  id: string;
  summary: string;
  category: string;
  occurrences: number;
  sources: string[];
  sampleText: string;
  suggestedSlug: string;
};

type BrainRuminateReport = {
  daysScanned: number;
  sourcesScanned: string[];
  messagesScanned: number;
  candidates: BrainRuminateCandidate[];
  reportRelPath?: string;
  vaultNoteCount: number;
  executedAt: string;
};

function riskLabel(level: string): string {
  if (level === 'high') return '高风险';
  if (level === 'medium') return '中风险';
  return '低风险';
}

function impactLabel(level: string): string {
  if (level === 'high') return '高收益';
  if (level === 'medium') return '中收益';
  return '低收益';
}

export const NisooGuardrailsPanel = memo(function NisooGuardrailsPanel({
  activeProjectId,
  onDispatchPrompt,
  onRulesAdopted,
}: {
  activeProjectId: string;
  onDispatchPrompt: (prompt: string) => void;
  onRulesAdopted?: () => void;
}) {
  const toast = useToast();
  const [guardrails, setGuardrails] = useState<GuardrailsConfig>({
    challengerReviewEnabled: true,
    stopLossZeroGainRounds: 2,
    measureBeforePropose: true,
    highRiskApprovalGate: true,
  });
  const [presets, setPresets] = useState<ToolboxPreset[]>([]);
  const [historyAudit, setHistoryAudit] = useState<HistoryAuditResponse | null>(null);
  const [candidates, setCandidates] = useState<DistilledRuleCandidate[]>([]);
  const [adoptedIds, setAdoptedIds] = useState<ReadonlySet<string>>(() => new Set());
  const [loading, setLoading] = useState(true);
  const [savingGuard, setSavingGuard] = useState(false);
  const [auditingHistory, setAuditingHistory] = useState(false);
  const [distilling, setDistilling] = useState(false);
  const [adoptingId, setAdoptingId] = useState('');
  const [brainStatus, setBrainStatus] = useState<BrainVaultStatus | null>(null);
  const [brainBusy, setBrainBusy] = useState<'' | 'reindex' | 'reflect' | 'meditate' | 'ruminate'>('');
  const [reflectOpen, setReflectOpen] = useState(false);
  const [reflectCategory, setReflectCategory] = useState<'principles' | 'preferences' | 'codebase' | 'plans'>('principles');
  const [reflectTitle, setReflectTitle] = useState('');
  const [reflectContent, setReflectContent] = useState('');
  const [reflectResult, setReflectResult] = useState<BrainReflectResult | null>(null);
  const [meditateReport, setMeditateReport] = useState<BrainMeditateReport | null>(null);
  const [ruminateReport, setRuminateReport] = useState<BrainRuminateReport | null>(null);
  const [promotedRumIds, setPromotedRumIds] = useState<ReadonlySet<string>>(() => new Set());
  const [error, setError] = useState('');

  const loadInitial = useCallback(async (signal?: AbortSignal) => {
    try {
      const [presetRes, histRes, vaultRes] = await Promise.all([
        apiRequest<{ guardrails: GuardrailsConfig; items: ToolboxPreset[] }>('/api/v1/toolbox/presets', { signal }),
        apiRequest<HistoryAuditResponse>('/api/v1/toolbox/history-audit', { signal }),
        apiRequest<BrainVaultStatus>('/api/v1/brain-vault/status', { signal }).catch(() => null),
      ]);
      if (signal?.aborted) return;
      if (presetRes?.guardrails) setGuardrails(presetRes.guardrails);
      if (Array.isArray(presetRes?.items)) setPresets(presetRes.items);
      if (histRes) setHistoryAudit(histRes);
      if (vaultRes) setBrainStatus(vaultRes);
    } catch (err) {
      if (!signal?.aborted) setError(err instanceof Error ? err.message : '加载工具箱失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void loadInitial(controller.signal);
    return () => controller.abort();
  }, [loadInitial]);

  const updateGuardrails = async (patch: Partial<GuardrailsConfig>) => {
    if (savingGuard) return;
    const next = { ...guardrails, ...patch };
    setGuardrails(next);
    setSavingGuard(true);
    setError('');
    try {
      const saved = await apiRequest<GuardrailsConfig>('/api/v1/toolbox/guardrails', {
        method: 'PUT',
        body: JSON.stringify(next),
      });
      setGuardrails(saved);
      const refreshed = await apiRequest<{ items: ToolboxPreset[] }>('/api/v1/toolbox/presets').catch(() => null);
      if (Array.isArray(refreshed?.items)) setPresets(refreshed.items);
      toast.notify({ tone: 'success', title: '护栏配置已生效', duration: 2000 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存护栏配置失败');
    } finally {
      setSavingGuard(false);
    }
  };

  const handleRefreshHistory = async () => {
    if (auditingHistory) return;
    setAuditingHistory(true);
    setError('');
    try {
      const res = await apiRequest<HistoryAuditResponse>('/api/v1/toolbox/history-audit');
      setHistoryAudit(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '扫描本机历史失败');
    } finally {
      setAuditingHistory(false);
    }
  };

  const handleDistillRules = async () => {
    if (distilling) return;
    setDistilling(true);
    setError('');
    try {
      const res = await apiRequest<{ count: number; items: DistilledRuleCandidate[] }>('/api/v1/toolbox/distill-rules', {
        method: 'POST',
        body: JSON.stringify({}),
      });
      setCandidates(Array.isArray(res?.items) ? res.items : []);
      if (!res?.items?.length) {
        toast.notify({ tone: 'info', title: '近期运行记录干净，暂未发现重复失败项', duration: 2400 });
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '提炼防再犯规则失败');
    } finally {
      setDistilling(false);
    }
  };

  const handleAdoptRule = async (cand: DistilledRuleCandidate) => {
    if (adoptingId) return;
    setAdoptingId(cand.id);
    setError('');
    try {
      const res = await apiRequest<{ rulesRevision: number }>('/api/v1/toolbox/rules/adopt', {
        method: 'POST',
        body: JSON.stringify({
          projectId: activeProjectId || 'default',
          title: cand.title,
          proposedRule: cand.proposedRule,
        }),
      });
      setAdoptedIds((prev) => new Set(prev).add(cand.id));
      onRulesAdopted?.();
      toast.notify({
        tone: 'success',
        title: `已写入当前项目规则（v${res.rulesRevision}）`,
        duration: 2400,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '采纳规则失败');
    } finally {
      setAdoptingId('');
    }
  };

  const handleReindexBrain = async () => {
    if (brainBusy) return;
    setBrainBusy('reindex');
    setError('');
    try {
      const st = await apiRequest<BrainVaultStatus>('/api/v1/brain-vault/reindex', { method: 'POST' });
      setBrainStatus(st);
      toast.notify({ tone: 'success', title: `索引已重建（${st.noteCount} 篇笔记）`, duration: 2200 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '重建大脑索引失败');
    } finally {
      setBrainBusy('');
    }
  };

  const handleSubmitReflect = async () => {
    if (brainBusy || !reflectTitle.trim() || !reflectContent.trim()) return;
    setBrainBusy('reflect');
    setError('');
    try {
      const res = await apiRequest<BrainReflectResult>('/api/v1/brain-vault/reflect', {
        method: 'POST',
        body: JSON.stringify({
          category: reflectCategory,
          title: reflectTitle.trim(),
          content: reflectContent.trim(),
          persistMemory: true,
        }),
      });
      setReflectResult(res);
      setReflectTitle('');
      setReflectContent('');
      setReflectOpen(false);
      const st = await apiRequest<BrainVaultStatus>('/api/v1/brain-vault/status').catch(() => null);
      if (st) setBrainStatus(st);
      toast.notify({ tone: 'success', title: `已沉淀 ${res.wikilink}`, duration: 2400 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '沉淀大脑笔记失败');
    } finally {
      setBrainBusy('');
    }
  };

  const handleRunMeditate = async () => {
    if (brainBusy) return;
    setBrainBusy('meditate');
    setError('');
    try {
      const rep = await apiRequest<BrainMeditateReport>('/api/v1/brain-vault/meditate', {
        method: 'POST',
        body: JSON.stringify({ dryRun: false }),
      });
      setMeditateReport(rep);
      const st = await apiRequest<BrainVaultStatus>('/api/v1/brain-vault/status').catch(() => null);
      if (st) setBrainStatus(st);
      const mergedMem = (rep.memoryDream?.deduplicated ?? 0) + (rep.memoryDream?.expiredCleaned ?? 0);
      toast.notify({
        tone: 'success',
        title: `体检完成：裁剪 ${rep.prunedNotes} 篇 · 归并 ${mergedMem} 条记忆`,
        duration: 2600,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '运行 /meditate 体检失败');
    } finally {
      setBrainBusy('');
    }
  };

  const handleRunRuminate = async () => {
    if (brainBusy) return;
    setBrainBusy('ruminate');
    setError('');
    try {
      const rep = await apiRequest<BrainRuminateReport>('/api/v1/brain-vault/ruminate', {
        method: 'POST',
        body: JSON.stringify({ days: 30, includeLocalCLIs: true, writeReport: true }),
      });
      setRuminateReport(rep);
      const st = await apiRequest<BrainVaultStatus>('/api/v1/brain-vault/status').catch(() => null);
      if (st) setBrainStatus(st);
      toast.notify({
        tone: 'info',
        title: `反刍扫描 ${rep.messagesScanned} 条消息，提取 ${rep.candidates.length} 条候选`,
        duration: 2600,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : '运行 /ruminate 反刍失败');
    } finally {
      setBrainBusy('');
    }
  };

  const handlePromoteRuminateCandidate = async (cand: BrainRuminateCandidate) => {
    if (brainBusy || promotedRumIds.has(cand.id)) return;
    setBrainBusy('reflect');
    setError('');
    try {
      const res = await apiRequest<BrainReflectResult>('/api/v1/brain-vault/reflect', {
        method: 'POST',
        body: JSON.stringify({
          category: cand.category || 'preferences',
          title: cand.summary.slice(0, 32),
          content: cand.sampleText,
          persistMemory: true,
        }),
      });
      setReflectResult(res);
      setPromotedRumIds((prev) => new Set(prev).add(cand.id));
      const st = await apiRequest<BrainVaultStatus>('/api/v1/brain-vault/status').catch(() => null);
      if (st) setBrainStatus(st);
      toast.notify({ tone: 'success', title: `候选已沉淀为 ${res.wikilink}`, duration: 2400 });
    } catch (err) {
      setError(err instanceof Error ? err.message : '写入反刍候选失败');
    } finally {
      setBrainBusy('');
    }
  };

  if (loading) {
    return <div className="nisoo-hub-card">正在加载…</div>;
  }

  return (
    <div className="nisoo-toolbox-root" aria-label="护栏与大脑">
      {error ? <UiAlert tone="danger" title="操作提示" description={error} /> : null}

      {/* 0. 文件大脑（共享索引 + 沉淀 / 体检 / 反刍） */}
      <section className="nisoo-hub-card nisoo-tb-section" aria-label="文件大脑">
        <div className="nisoo-tb-head">
          <div>
            <h3>
              <Brain size={15} aria-hidden="true" />
              <span>文件大脑</span>
            </h3>
            <p className="nisoo-muted-note">
              确定性裸索引，派发外部代理时自动注入，Obsidian 与本机 CLI 共用。
            </p>
          </div>
          <div className="nisoo-tb-badges">
            <UiBadge variant="dot" tone="success">
              {brainStatus?.noteCount ?? 0} 篇笔记
            </UiBadge>
            {(brainStatus?.mountedWikis?.length ?? 0) > 0 ? (
              <UiBadge variant="quiet" tone="info">
                已挂载 {brainStatus?.mountedWikis?.length} 个 Wiki
              </UiBadge>
            ) : null}
            {(brainStatus?.scheduledSkills?.length ?? 0) > 0 ? (
              <UiBadge variant="quiet" tone="neutral">
                {brainStatus?.scheduledSkills?.length} 个定时技能
              </UiBadge>
            ) : null}
          </div>
        </div>

        <div className="nisoo-tb-brain-actions">
          <UiButton
            size="sm"
            variant="primary"
            disabled={brainBusy !== ''}
            onClick={() => setReflectOpen((prev) => !prev)}
          >
            <Plus size={12} /> 沉淀规则
          </UiButton>
          <UiButton
            size="sm"
            variant="outline"
            disabled={brainBusy !== ''}
            onClick={() => void handleRunMeditate()}
          >
            <Sparkles size={12} /> {brainBusy === 'meditate' ? '体检中…' : '大脑体检'}
          </UiButton>
          <UiButton
            size="sm"
            variant="outline"
            disabled={brainBusy !== ''}
            onClick={() => void handleRunRuminate()}
          >
            <SearchCheck size={12} /> {brainBusy === 'ruminate' ? '扫描中…' : '历史反刍'}
          </UiButton>
          <UiButton
            size="sm"
            variant="ghost"
            disabled={brainBusy !== ''}
            onClick={() => void handleReindexBrain()}
          >
            <RefreshCw size={12} /> {brainBusy === 'reindex' ? '刷新中…' : '刷新索引'}
          </UiButton>
        </div>

        {reflectOpen ? (
          <div className="nisoo-tb-brain-form">
            <div className="nisoo-tb-brain-form-row">
              <NisooSelect
                size="sm"
                ariaLabel="沉淀分类"
                value={reflectCategory}
                onChange={(next) =>
                  setReflectCategory(next as 'principles' | 'preferences' | 'codebase' | 'plans')
                }
                options={[
                  { value: 'principles', label: '工程原则' },
                  { value: 'preferences', label: '个人偏好' },
                  { value: 'codebase', label: '代码经验' },
                  { value: 'plans', label: '计划决策' },
                ]}
              />
              <input
                type="text"
                placeholder="标题（例：禁止在主仓混入临时脚本）"
                value={reflectTitle}
                onChange={(e) => setReflectTitle(e.target.value)}
              />
            </div>
            <textarea
              rows={2}
              placeholder="一句可执行教训或偏好；可自动检查的问题会提示升格为硬约束"
              value={reflectContent}
              onChange={(e) => setReflectContent(e.target.value)}
            />
            <div className="nisoo-tb-preset-foot">
              <UiButton
                size="sm"
                variant="primary"
                disabled={brainBusy !== '' || !reflectTitle.trim() || !reflectContent.trim()}
                onClick={() => void handleSubmitReflect()}
              >
                {brainBusy === 'reflect' ? '保存中…' : '保存并刷新索引'}
              </UiButton>
            </div>
          </div>
        ) : null}

        {reflectResult ? (
          <UiAlert
            tone={reflectResult.structuralCandidate ? 'warning' : 'success'}
            title={`已沉淀 ${reflectResult.wikilink}（共 ${reflectResult.noteCount} 篇）`}
            description={reflectResult.structuralSuggestion || `已写入 ${reflectResult.relPath} 并同步裸索引。`}
          />
        ) : null}

        {meditateReport ? (
          <div className="nisoo-tb-list" aria-label="大脑体检结果">
            <div className="nisoo-tb-row">
              <div className="nisoo-tb-row-main">
                <strong>
                  体检完成
                  <UiBadge variant="quiet" tone="success">
                    裁剪 {meditateReport.prunedNotes} 篇 · 归并记忆{' '}
                    {(meditateReport.memoryDream?.deduplicated ?? 0) + (meditateReport.memoryDream?.expiredCleaned ?? 0)}{' '}
                    条 · 审计技能 {meditateReport.skillsAudited} 个
                  </UiBadge>
                </strong>
                <small>
                  {meditateReport.findings.length === 0
                    ? '知识库与技能保持精炼，未发现重复、空壳或超长膨胀项。'
                    : meditateReport.findings.slice(0, 4).map((f) => f.detail).join('；')}
                </small>
              </div>
            </div>
          </div>
        ) : null}

        {ruminateReport ? (
          <div className="nisoo-tb-list" aria-label="历史反刍候选">
            <p className="nisoo-muted-note">
              最近 {ruminateReport.daysScanned} 天扫描 {ruminateReport.messagesScanned} 条消息（数据源：
              {ruminateReport.sourcesScanned.join(' / ') || 'nisoo'}），提炼 {ruminateReport.candidates.length} 条未入脑候选：
            </p>
            {ruminateReport.candidates.slice(0, 6).map((cand) => {
              const done = promotedRumIds.has(cand.id);
              return (
                <div key={cand.id} className="nisoo-tb-row">
                  <div className="nisoo-tb-row-main">
                    <strong>
                      {cand.summary}
                      <UiBadge variant="quiet" tone="info">
                        {cand.category} · ×{cand.occurrences} · {cand.sources.join('+')}
                      </UiBadge>
                    </strong>
                    <small>{cand.sampleText}</small>
                  </div>
                  <UiButton
                    size="sm"
                    variant={done ? 'ghost' : 'outline'}
                    disabled={done || brainBusy !== ''}
                    onClick={() => void handlePromoteRuminateCandidate(cand)}
                  >
                    <CheckCircle2 size={12} /> {done ? '已入脑' : '沉淀入脑'}
                  </UiButton>
                </div>
              );
            })}
          </div>
        ) : null}
      </section>

      {/* 1. 四项运行时护栏（自动注入后台工种与看板审批） */}
      <section className="nisoo-hub-card nisoo-tb-section" aria-label="后台协作护栏">
        <div className="nisoo-tb-head">
          <div>
            <h3>
              <ShieldCheck size={15} aria-hidden="true" />
              <span>执行护栏</span>
            </h3>
            <p className="nisoo-muted-note">自动注入后台代理与右侧看板审批门。</p>
          </div>
          <UiBadge variant="dot" tone="success">
            实时生效
          </UiBadge>
        </div>

        <div className="nisoo-tb-guard-grid">
          <label className="nisoo-tb-toggle-card">
            <input
              type="checkbox"
              checked={guardrails.challengerReviewEnabled}
              disabled={savingGuard}
              onChange={(e) => void updateGuardrails({ challengerReviewEnabled: e.target.checked })}
            />
            <span>
              <strong>独立复核挑错</strong>
              <small>由独立复核模型专门检查漏洞与多余改动，避免附和式通过</small>
            </span>
          </label>

          <label className="nisoo-tb-toggle-card">
            <input
              type="checkbox"
              checked={guardrails.measureBeforePropose}
              disabled={savingGuard}
              onChange={(e) => void updateGuardrails({ measureBeforePropose: e.target.checked })}
            />
            <span>
              <strong>先测基线再提方案</strong>
              <small>无实测前后数据不立论，拒绝拍脑袋优化</small>
            </span>
          </label>

          <label className="nisoo-tb-toggle-card">
            <input
              type="checkbox"
              checked={guardrails.highRiskApprovalGate}
              disabled={savingGuard}
              onChange={(e) => void updateGuardrails({ highRiskApprovalGate: e.target.checked })}
            />
            <span>
              <strong>高危审批门 + 收益×风险排序</strong>
              <small>删除/计费/认证/外发一律停在右侧看板等你点头</small>
            </span>
          </label>

          <div className="nisoo-tb-toggle-card is-stepper">
            <span>
              <strong>无收益自动止损</strong>
              <small>连续 N 轮无实质收益自动停止汇报，防止空转烧 Token</small>
            </span>
            <NisooSelect
              size="sm"
              align="end"
              ariaLabel="连续无收益止损轮数"
              value={String(guardrails.stopLossZeroGainRounds)}
              disabled={savingGuard}
              onChange={(next) => void updateGuardrails({ stopLossZeroGainRounds: Number(next) })}
              options={[1, 2, 3, 4, 5].map((n) => ({
                value: String(n),
                label: `连续 ${n} 轮止损`,
              }))}
            />
          </div>
        </div>
      </section>

      {/* 2. 代码库 / 项目快捷流程（一键派给主控执行） */}
      <section className="nisoo-hub-card nisoo-tb-section" aria-label="快捷流程">
        <div className="nisoo-tb-head">
          <div>
            <h3>
              <Wrench size={15} aria-hidden="true" />
              <span>快捷流程</span>
            </h3>
            <p className="nisoo-muted-note">携带上方护栏派给主控执行，仅在分支或报告内工作。</p>
          </div>
        </div>

        <div className="nisoo-tb-preset-grid">
          {presets.map((preset) => (
            <article key={preset.id} className="nisoo-tb-preset-card">
              <div className="nisoo-tb-preset-top">
                <span className="nisoo-tb-tag">{preset.tag}</span>
                <span className="nisoo-tb-badges">
                  <UiBadge variant="quiet" tone={preset.riskLevel === 'high' ? 'danger' : preset.riskLevel === 'medium' ? 'warning' : 'success'}>
                    {riskLabel(preset.riskLevel)}
                  </UiBadge>
                  <UiBadge variant="quiet" tone="info">
                    {impactLabel(preset.impactLevel)}
                  </UiBadge>
                </span>
              </div>
              <h4>{preset.title}</h4>
              <p>{preset.summary}</p>
              <div className="nisoo-tb-preset-foot">
                <UiButton size="sm" variant="primary" onClick={() => onDispatchPrompt(preset.prompt)}>
                  <Play size={12} /> 派给主控执行
                </UiButton>
              </div>
            </article>
          ))}
        </div>
      </section>

      {/* 3. 6 个月多工具历史体检 + 反复失败自动提炼防再犯规则 */}
      <div className="nisoo-hub-grid">
        <section className="nisoo-hub-card nisoo-tb-section" aria-label="6 个月多工具历史留存体检">
          <div className="nisoo-tb-head">
            <div>
              <h3>
                <History size={15} aria-hidden="true" />
                <span>历史留存</span>
              </h3>
              <p className="nisoo-muted-note">
                目标 ≥ {historyAudit?.targetDays || 180} 天（只读统计，不读取凭据）。
              </p>
            </div>
            <UiButton size="sm" variant="outline" disabled={auditingHistory} onClick={() => void handleRefreshHistory()}>
              <RefreshCw size={12} /> {auditingHistory ? '扫描中…' : '重新扫描'}
            </UiButton>
          </div>

          <div className="nisoo-tb-list">
            {(historyAudit?.items || []).map((item) => (
              <div key={item.toolId} className="nisoo-tb-row">
                <div className="nisoo-tb-row-main">
                  <strong>
                    {item.label}
                    <UiBadge
                      variant="dot"
                      tone={item.status === 'healthy' ? 'success' : item.status === 'short_retention' ? 'warning' : 'neutral'}
                    >
                      {item.status === 'healthy'
                        ? `达标 · ${item.retentionDays}天`
                        : item.exists
                          ? `${item.sessionCount} 条 · ${item.retentionDays}天`
                          : '未检测到'}
                    </UiBadge>
                  </strong>
                  <small>{item.recommendation}</small>
                </div>
              </div>
            ))}
          </div>
        </section>

        <section className="nisoo-hub-card nisoo-tb-section" aria-label="反复失败提炼防再犯规则">
          <div className="nisoo-tb-head">
            <div>
              <h3>
                <Sparkles size={15} aria-hidden="true" />
                <span>错误提炼</span>
              </h3>
              <p className="nisoo-muted-note">从重复失败回执中提炼候选规则，一键写入当前项目。</p>
            </div>
            <UiButton size="sm" variant="primary" disabled={distilling} onClick={() => void handleDistillRules()}>
              <ShieldAlert size={12} /> {distilling ? '提炼中…' : '立即提炼'}
            </UiButton>
          </div>

          {candidates.length === 0 ? (
            <p className="nisoo-muted-note">点击「立即提炼」扫描本机运行库中的重复报错与阻塞记录。</p>
          ) : (
            <div className="nisoo-tb-list">
              {candidates.map((cand) => {
                const isAdopted = adoptedIds.has(cand.id);
                return (
                  <div key={cand.id} className="nisoo-tb-row">
                    <div className="nisoo-tb-row-main">
                      <strong>
                        {cand.title}
                        <UiBadge variant="quiet" tone={cand.riskLevel === 'high' ? 'danger' : 'warning'}>
                          命中 {cand.occurrences} 次 · {riskLabel(cand.riskLevel)}
                        </UiBadge>
                      </strong>
                      <small>{cand.proposedRule}</small>
                    </div>
                    <UiButton
                      size="sm"
                      variant={isAdopted ? 'ghost' : 'outline'}
                      disabled={isAdopted || adoptingId === cand.id}
                      onClick={() => void handleAdoptRule(cand)}
                    >
                      <CheckCircle2 size={12} /> {isAdopted ? '已写入' : adoptingId === cand.id ? '写入中…' : '写入规则'}
                    </UiButton>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      </div>
    </div>
  );
});
