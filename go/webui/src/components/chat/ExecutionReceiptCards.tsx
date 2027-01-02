import { UiChoicePoll } from '@ai-design-system/react/ai';
import {
  AlertTriangle,
  Brain,
  ChevronDown,
  ChevronRight,
  FileText,
  HelpCircle,
  Home,
  RotateCcw,
  Terminal,
  UserMinus,
  UserPlus,
  Wrench,
} from 'lucide-react';
import { memo, useMemo, useState } from 'react';
import { ApiError, apiRequest } from '../../lib/api';

export type DecisionOptionItem = {
  id: string;
  label: string;
  description?: string;
  recommended?: boolean;
};

export type TraceThinkingStep = {
  index: number;
  kind: 'thinking' | 'tool' | 'result' | 'note' | string;
  title?: string;
  text: string;
  status?: string;
  timestamp?: string;
};

export type TraceToolCallView = {
  name: string;
  target?: string;
  status: string;
  duration?: string;
  output?: string;
};

export type ReceiptTraceDetailView = {
  receiptId: string;
  workerRole: string;
  engineLabel: string;
  tokenSource: string;
  state: string;
  honestyMark: string;
  waypoints?: string[];
  summary: string;
  duration?: string;
  tokens?: string;
  thinkingSteps: TraceThinkingStep[];
  toolCalls: TraceToolCallView[];
  diff?: string;
  output?: string;
  codexSource?: string;
};

export type ExecutionReceiptItem = {
  id: string;
  workspaceId?: string;
  sessionId?: string;
  workId?: string;
  runId?: string;
  source: string;
  eventId: string;
  seq: number;
  kind: 'approval_card' | 'diff_card' | 'command_receipt' | 'decision_card';
  state: string;
  honestyMark?: 'verified' | 'unknown' | 'failed';
  waypoints?: string[];
  actionVersion: number;
  expiresAt?: string;
  payload: Record<string, unknown>;
  decidedBy?: string;
  decidedAt?: string;
  createdAt: string;
  updatedAt: string;
};

const STATE_LABELS: Record<string, string> = {
  pending: '待批准',
  running: '执行中',
  in_progress: '执行中',
  waiting_human: '等你拍板',
  answered: '✓ 已作答',
  approved: '✓ 已批准',
  rejected: '! 已退回',
  expired: '! 已过期',
  verified: '✓ 已核实',
  completed: '✓ 已核实',
  failed: '! 失败',
  local_stopped: '! 已停止',
  cancelled: '! 已取消',
  unknown: '? 待核查',
  unknown_after_crash: '? 待核查 · 中断',
  budget_blocked: '? 已达上限',
};

export function resolveReceiptHonestyBadge(item: ExecutionReceiptItem): {
  symbol: '✓' | '?' | '!';
  label: string;
  tone: 'is-ok' | 'is-warn' | 'is-err';
} {
  const st = (item.state || '').toLowerCase();
  const mark = item.honestyMark;
  if (mark === 'verified' || st === 'verified' || st === 'approved' || st === 'answered' || st === 'completed') {
    return { symbol: '✓', label: STATE_LABELS[st] || '✓ 已核实', tone: 'is-ok' };
  }
  if (mark === 'failed' || st === 'failed' || st === 'rejected' || st === 'expired' || st === 'cancelled' || st === 'local_stopped') {
    return { symbol: '!', label: STATE_LABELS[st] || '! 失败', tone: 'is-err' };
  }
  return { symbol: '?', label: STATE_LABELS[st] || '? 待核查', tone: 'is-warn' };
}

function stateToneClass(state: string, honestyMark?: string): string {
  const st = (state || '').toLowerCase();
  if (st === 'running' || st === 'in_progress') return 'is-running';
  if (honestyMark === 'verified') return 'is-ok';
  if (honestyMark === 'failed') return 'is-err';
  switch (st) {
    case 'approved':
    case 'verified':
    case 'completed':
    case 'answered':
      return 'is-ok';
    case 'pending':
    case 'waiting_human':
    case 'unknown':
    case 'unknown_after_crash':
    case 'budget_blocked':
      return 'is-warn';
    case 'rejected':
    case 'expired':
    case 'failed':
    case 'cancelled':
    case 'local_stopped':
      return 'is-err';
    default:
      return 'is-warn';
  }
}

function deriveLocalTraceDetail(item: ExecutionReceiptItem): ReceiptTraceDetailView {
  const p = item.payload || {};
  const rawAgent = String(p.engineLabel || p.agent || item.source || 'native').trim();
  const lowAgent = rawAgent.toLowerCase();
  let workerRole = String(p.workerRole || '').trim();
  if (!workerRole) {
    if (item.kind === 'diff_card') workerRole = '文档更新';
    else workerRole = '子任务';
  }
  const engineLabel =
    rawAgent === 'codex'
      ? 'Codex CLI'
      : rawAgent === 'claude'
        ? 'Claude Code'
        : rawAgent === 'grok'
          ? 'Grok'
          : rawAgent === 'muse'
            ? 'Muse Bot'
            : rawAgent;
  let tokenSource = String(p.tokenSource || '').trim();
  if (!tokenSource) {
    if (lowAgent.includes('codex') || lowAgent.includes('cli') || lowAgent.includes('magpie')) tokenSource = 'subscription';
    else if (lowAgent.includes('ollama') || lowAgent.includes('local')) tokenSource = 'local';
    else tokenSource = 'api';
  }

  const thinkingSteps: TraceThinkingStep[] = [];
  for (const key of ['thinking', 'reasoning', 'reasoningSteps'] as const) {
    const raw = p[key];
    if (!raw) continue;
    if (typeof raw === 'string' && raw.trim()) {
      for (const seg of raw.split(/\n{2,}/)) {
        const t = seg.trim();
        if (t) {
          thinkingSteps.push({
            index: thinkingSteps.length + 1,
            kind: 'thinking',
            title: '思考过程',
            text: t,
            status: item.honestyMark || item.state,
          });
        }
      }
    } else if (Array.isArray(raw)) {
      for (const entry of raw) {
        if (typeof entry === 'string' && entry.trim()) {
          thinkingSteps.push({
            index: thinkingSteps.length + 1,
            kind: 'thinking',
            text: entry.trim(),
            status: item.honestyMark || item.state,
          });
        } else if (entry && typeof entry === 'object') {
          const obj = entry as Record<string, unknown>;
          const txt = String(obj.text || obj.content || '').trim();
          if (txt) {
            thinkingSteps.push({
              index: thinkingSteps.length + 1,
              kind: String(obj.kind || 'thinking'),
              title: String(obj.title || ''),
              text: txt,
              status: String(obj.status || item.honestyMark || item.state),
              timestamp: String(obj.timestamp || ''),
            });
          }
        }
      }
    }
  }

  const toolCalls: TraceToolCallView[] = [];
  if (Array.isArray(p.toolCalls)) {
    for (const tc of p.toolCalls) {
      if (tc && typeof tc === 'object') {
        const obj = tc as Record<string, unknown>;
        toolCalls.push({
          name: String(obj.name || 'tool'),
          target: String(obj.target || ''),
          status: String(obj.status || item.honestyMark || item.state),
          duration: String(obj.duration || ''),
          output: String(obj.output || ''),
        });
      }
    }
  }

  return {
    receiptId: item.id,
    workerRole,
    engineLabel,
    tokenSource,
    state: item.state,
    honestyMark: item.honestyMark || 'unknown',
    waypoints: item.waypoints,
    summary: String(p.pipeline || p.summary || p.filePath || `${workerRole}执行`),
    duration: String(p.duration || ''),
    tokens: String(p.tokens || ''),
    thinkingSteps,
    toolCalls,
    diff: String(p.diff || p.patch || ''),
    output: String(p.output || ''),
  };
}

function tokenSourceLabel(src: string): string {
  switch (src) {
    case 'subscription':
      return '订阅额度';
    case 'local':
      return '本机免费';
    default:
      return 'API 消耗';
  }
}

export const ExecutionReceiptCards = memo(function ExecutionReceiptCards({
  items,
  onUpdated,
  onOpenBoard,
  onDirectChatEngine,
  onSelectPartner,
  onPartnersMutated,
  onOpenProjectDoc,
  onDecisionSubmitted,
  inline = false,
  boardOpen = false,
}: {
  items: ExecutionReceiptItem[];
  onUpdated?: (updated: ExecutionReceiptItem) => void;
  onOpenBoard?: () => void;
  onDirectChatEngine?: (engineId: string) => void;
  onSelectPartner?: (personaId: string) => void;
  onPartnersMutated?: () => void;
  onOpenProjectDoc?: (projectId: string, docPath: string, projectName?: string) => void;
  onDecisionSubmitted?: (summaryPrompt: string) => void;
  inline?: boolean;
  boardOpen?: boolean;
}) {
  const [busyId, setBusyId] = useState('');
  const [errorById, setErrorById] = useState<Record<string, string>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [traceDetailById, setTraceDetailById] = useState<Record<string, ReceiptTraceDetailView>>({});
  const [traceLoadingId, setTraceLoadingId] = useState('');
  const [rerunNoticeById, setRerunNoticeById] = useState<Record<string, string>>({});
  const [selectedById, setSelectedById] = useState<Record<string, string[]>>({});
  const [customById, setCustomById] = useState<Record<string, string>>({});
  const [partnerCardStatus, setPartnerCardStatus] = useState<Record<string, 'promoted' | 'archived'>>({});

  const { actionableItems, partnerCards, docCards, traceItems } = useMemo(() => {
    const actionable: ExecutionReceiptItem[] = [];
    const partners: ExecutionReceiptItem[] = [];
    const docs: ExecutionReceiptItem[] = [];
    const traces: ExecutionReceiptItem[] = [];
    for (const item of items) {
      if (item.kind === 'approval_card' || item.kind === 'decision_card') {
        actionable.push(item);
      } else if (item.payload?.partnerAction === 'invited' && item.payload?.createdPersonaId) {
        partners.push(item);
      } else if (item.kind === 'diff_card' && item.payload?.filePath && item.payload?.projectId) {
        docs.push(item);
      } else {
        traces.push(item);
      }
    }
    return { actionableItems: actionable, partnerCards: partners, docCards: docs, traceItems: traces };
  }, [items]);

  if (!items.length) return null;

  async function toggleWorkerRow(item: ExecutionReceiptItem, rowEl?: HTMLElement | null) {
    const nextOpen = !expanded[item.id];
    setExpanded((prev) => ({ ...prev, [item.id]: nextOpen }));
    if (nextOpen && rowEl) {
      window.setTimeout(() => {
        rowEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      }, 60);
    }
    if (nextOpen && !traceDetailById[item.id]) {
      setTraceLoadingId(item.id);
      try {
        const fetched = await apiRequest<ReceiptTraceDetailView>(
          `/api/v1/execution-receipts/${encodeURIComponent(item.id)}/trace`,
        );
        setTraceDetailById((prev) => ({ ...prev, [item.id]: fetched }));
      } catch {
        // Gracefully keep local derived trace detail
      } finally {
        setTraceLoadingId((cur) => (cur === item.id ? '' : cur));
      }
    }
  }

  async function rerunWorker(item: ExecutionReceiptItem) {
    if (busyId) return;
    setBusyId(item.id);
    setErrorById((prev) => ({ ...prev, [item.id]: '' }));
    try {
      const created = await apiRequest<ExecutionReceiptItem>(
        `/api/v1/execution-receipts/${encodeURIComponent(item.id)}/rerun`,
        {
          method: 'POST',
          body: JSON.stringify({ note: '单步重跑' }),
        },
      );
      setRerunNoticeById((prev) => ({ ...prev, [item.id]: '已发起单步重跑' }));
      onUpdated?.(created);
    } catch (err) {
      setErrorById((prev) => ({
        ...prev,
        [item.id]: err instanceof ApiError ? err.message : '重跑触发失败',
      }));
    } finally {
      setBusyId('');
    }
  }

  async function decide(item: ExecutionReceiptItem, decision: 'approve' | 'reject') {
    if (busyId) return;
    setBusyId(item.id);
    setErrorById((prev) => ({ ...prev, [item.id]: '' }));
    try {
      const updated = await apiRequest<ExecutionReceiptItem>('/api/v1/approvals/decide', {
        method: 'POST',
        body: JSON.stringify({
          id: item.id,
          actionVersion: item.actionVersion,
          decision,
          actorDevice: 'webui-client',
        }),
      });
      onUpdated?.(updated);
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : '操作未能确认，请刷新核实';
      setErrorById((prev) => ({ ...prev, [item.id]: msg }));
    } finally {
      setBusyId('');
    }
  }

  async function answerDecision(item: ExecutionReceiptItem) {
    if (busyId) return;
    const selected = selectedById[item.id] || [];
    const customText = (customById[item.id] || '').trim();
    if (selected.length === 0 && !customText) {
      setErrorById((prev) => ({ ...prev, [item.id]: '请先选择至少一个选项或填写补充说明' }));
      return;
    }
    setBusyId(item.id);
    setErrorById((prev) => ({ ...prev, [item.id]: '' }));
    try {
      const updated = await apiRequest<ExecutionReceiptItem>('/api/v1/decisions/answer', {
        method: 'POST',
        body: JSON.stringify({
          id: item.id,
          actionVersion: item.actionVersion,
          selectedOptions: selected,
          customText,
          actorDevice: 'webui-client',
        }),
      });
      onUpdated?.(updated);
      if (onDecisionSubmitted) {
        const rawOpts = Array.isArray(item.payload?.options)
          ? (item.payload.options as Array<{ id?: string; label?: string }>)
          : [];
        const pickedLabels = selected.map((sid) => {
          const found = rawOpts.find((o) => String(o.id || '') === sid);
          return found?.label ? String(found.label) : sid;
        });
        const parts = [
          pickedLabels.length ? `我选择：${pickedLabels.join('、')}` : '',
          customText ? `补充说明：${customText}` : '',
        ].filter(Boolean);
        if (parts.length > 0) {
          onDecisionSubmitted(`${parts.join('；')}。请立刻按这个选择继续执行。`);
        }
      }
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : '决策提交失败，请刷新核实';
      setErrorById((prev) => ({ ...prev, [item.id]: msg }));
    } finally {
      setBusyId('');
    }
  }

  async function reconcileIntent(item: ExecutionReceiptItem, resolution: 'verified_completed' | 'mark_cancelled') {
    const intentId = String(item.payload?.intentId || '').trim();
    if (!intentId || busyId) return;
    setBusyId(item.id);
    setErrorById((prev) => ({ ...prev, [item.id]: '' }));
    try {
      await apiRequest('/api/v1/native-intents/reconcile', {
        method: 'POST',
        body: JSON.stringify({
          intentId,
          resolution,
          note: resolution === 'verified_completed' ? '用户已人工核实工作区变更' : '用户确认放弃中断批次',
        }),
      });
      onUpdated?.({
        ...item,
        state: resolution === 'verified_completed' ? 'verified' : 'cancelled',
        actionVersion: item.actionVersion + 1,
      });
    } catch (err) {
      const msg = err instanceof ApiError ? err.message : '核销意图状态失败，请刷新查看';
      setErrorById((prev) => ({ ...prev, [item.id]: msg }));
    } finally {
      setBusyId('');
    }
  }

  // Scheme B: each background worker gets its own crisp 1-line dot-status collapsible row
  const renderWorkerDotRow = (item: ExecutionReceiptItem) => {
    const isOpen = Boolean(expanded[item.id]);
    const errMsg = errorById[item.id];
    const rerunNote = rerunNoticeById[item.id];
    const detail = traceDetailById[item.id] || deriveLocalTraceDetail(item);
    const tone = stateToneClass(item.state, item.honestyMark);
    const honesty = resolveReceiptHonestyBadge(item);
    const staleReason = String(item.payload?.staleReason || '');
    const intentId = String(item.payload?.intentId || '');
    const isCrashUnknown = (item.state === 'unknown_after_crash' || item.state === 'unknown') && Boolean(intentId);
    const waypointsLine = Array.isArray(detail.waypoints) && detail.waypoints.length > 0 ? detail.waypoints.join(' → ') : '';
    const directAgentId = detail.engineLabel.toLowerCase().includes('codex')
      ? 'codex'
      : detail.engineLabel.toLowerCase().includes('claude')
        ? 'claude'
        : detail.engineLabel.toLowerCase().includes('muse')
          ? 'muse'
          : '';

    return (
      <div
        key={item.id}
        className={`nisoo-worker-row${isOpen ? ' is-open' : ''}${tone === 'is-err' ? ' is-err' : ''}`}
        aria-label={`${detail.workerRole}执行状态`}
      >
        <button
          type="button"
          className="nisoo-worker-row-btn"
          aria-expanded={isOpen}
          onClick={(e) => void toggleWorkerRow(item, e.currentTarget.closest('.nisoo-worker-row'))}
        >
          <span
            className={`nisoo-status-circle ${tone}`}
            aria-label={honesty.label}
            title={honesty.label}
          />
          <span className="nisoo-worker-role">{detail.workerRole}</span>
          <span className="nisoo-worker-engine">{detail.engineLabel}</span>
          <span className="nisoo-worker-summary">
            {isCrashUnknown ? <AlertTriangle size={11} aria-hidden="true" /> : null}
            {detail.summary}
          </span>
          {detail.duration ? (
            <span className="nisoo-worker-duration tabular-nums">{detail.duration}</span>
          ) : null}
          <span className="nisoo-worker-chevron" aria-hidden="true">
            {isOpen ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
          </span>
        </button>

        {isOpen ? (
          <div className="nisoo-worker-detail" role="region" aria-label={`${detail.workerRole}思考过程与明细`}>
            <div className="nisoo-worker-detail-meta tabular-nums">
              <span className={`nisoo-honesty-pill ${tone === 'is-running' ? 'is-warn' : tone}`}>
                {tone === 'is-running' ? '◎ 执行中' : honesty.label}
              </span>
              <span className="nisoo-worker-cost-tag">{tokenSourceLabel(detail.tokenSource)}</span>
              {detail.tokens ? <span>{detail.tokens}</span> : null}
              {staleReason === 'stale_timeout' ? <span>超 1 小时未收尾</span> : null}
              {detail.codexSource ? <span>Codex 日志 · {detail.codexSource}</span> : null}
            </div>

            {traceLoadingId === item.id && detail.thinkingSteps.length === 0 ? (
              <div className="nisoo-worker-thinking-empty">正在读取推理轨迹…</div>
            ) : detail.thinkingSteps.length > 0 ? (
              <div className="nisoo-worker-thinking-block">
                <div className="nisoo-worker-section-label">
                  <Brain size={11} aria-hidden="true" />
                  <span>思考过程</span>
                </div>
                <ol className="nisoo-worker-thinking-list">
                  {detail.thinkingSteps.map((step) => (
                    <li key={`${item.id}-th-${step.index}`} className={`nisoo-thinking-step is-${step.kind}`}>
                      <span className="nisoo-thinking-step-dot" aria-hidden="true" />
                      <div className="nisoo-thinking-step-body">
                        {step.title ? <strong>{step.title}</strong> : null}
                        <p>{step.text}</p>
                      </div>
                    </li>
                  ))}
                </ol>
              </div>
            ) : null}

            {detail.toolCalls.length > 0 ? (
              <div className="nisoo-worker-tools-block">
                <div className="nisoo-worker-section-label">
                  <Wrench size={11} aria-hidden="true" />
                  <span>工具调用</span>
                </div>
                <div className="nisoo-worker-tools-list">
                  {detail.toolCalls.map((tc, idx) => (
                    <div key={`${item.id}-tc-${idx}`} className="nisoo-worker-tool-item">
                      <span className={`nisoo-status-circle ${stateToneClass(tc.status)}`} aria-hidden="true" />
                      <code className="nisoo-worker-tool-name">{tc.name}</code>
                      {tc.target ? <span className="nisoo-worker-tool-target">{tc.target}</span> : null}
                      {tc.duration ? <span className="nisoo-worker-tool-dur tabular-nums">{tc.duration}</span> : null}
                    </div>
                  ))}
                </div>
              </div>
            ) : null}

            {detail.diff ? (
              <pre className="nisoo-receipt-pre">{detail.diff}</pre>
            ) : detail.output ? (
              <pre className="nisoo-receipt-pre">{detail.output}</pre>
            ) : null}

            {waypointsLine ? (
              <div className="nisoo-worker-waypoints tabular-nums">{waypointsLine}</div>
            ) : null}

            {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
            {rerunNote ? <p className="nisoo-worker-rerun-note" role="status">{rerunNote}</p> : null}

            {isCrashUnknown ? (
              <div className="nisoo-ia-actions">
                <button
                  type="button"
                  className="nisoo-btn-soft"
                  disabled={Boolean(busyId)}
                  onClick={() => void reconcileIntent(item, 'mark_cancelled')}
                >
                  标记取消
                </button>
                <button
                  type="button"
                  className="nisoo-btn-amber"
                  disabled={Boolean(busyId)}
                  onClick={() => void reconcileIntent(item, 'verified_completed')}
                >
                  已核实完成
                </button>
              </div>
            ) : null}

            <div className="nisoo-worker-detail-actions">
              <button
                type="button"
                className="nisoo-worker-act-btn"
                disabled={busyId === item.id}
                onClick={() => void rerunWorker(item)}
              >
                <RotateCcw size={11} aria-hidden="true" />
                <span>重跑此步</span>
              </button>
              {directAgentId && onDirectChatEngine ? (
                <button
                  type="button"
                  className="nisoo-worker-act-btn"
                  onClick={() => onDirectChatEngine(directAgentId)}
                >
                  <Terminal size={11} aria-hidden="true" />
                  <span>1 对 1 直聊 {detail.engineLabel}</span>
                </button>
              ) : null}
              {onOpenBoard ? (
                <button type="button" className="nisoo-worker-act-btn is-end" onClick={onOpenBoard}>
                  看板
                </button>
              ) : null}
            </div>
          </div>
        ) : null}
      </div>
    );
  };

  async function actPartnerCard(item: ExecutionReceiptItem, pid: string, action: 'promote' | 'archive') {
    if (busyId) return;
    setBusyId(item.id);
    setErrorById((prev) => ({ ...prev, [item.id]: '' }));
    try {
      await apiRequest(`/api/v1/companion/partners/${encodeURIComponent(pid)}/${action}`, { method: 'POST' });
      setPartnerCardStatus((prev) => ({ ...prev, [item.id]: action === 'promote' ? 'promoted' : 'archived' }));
      onPartnersMutated?.();
    } catch (err) {
      setErrorById((prev) => ({
        ...prev,
        [item.id]: err instanceof ApiError ? err.message : '伙伴状态更新失败',
      }));
    } finally {
      setBusyId('');
    }
  }

  return (
    <section className={inline ? 'nisoo-receipts-inline' : 'nisoo-receipts-stack'} aria-label="结构化执行回执">
      {traceItems.length > 0 ? (
        <div className="nisoo-worker-list" role="list" aria-label="后台子任务执行行">
          {traceItems.map(renderWorkerDotRow)}
        </div>
      ) : null}

      {/* Muse-inspired Rich Action Cards for Invited Partners */}
      {partnerCards.map((item) => {
        const pid = String(item.payload?.createdPersonaId || '');
        const pName = String(item.payload?.createdPersonaName || '新伙伴');
        const pDesc = String(item.payload?.createdPersonaDesc || item.payload?.pipeline || '已加入本会话协助处理当前任务');
        const localStatus = partnerCardStatus[item.id];
        const isResident = localStatus === 'promoted' || Boolean(item.payload?.homesteadResident);
        const isArchived = localStatus === 'archived';
        const errMsg = errorById[item.id];
        return (
          <article key={item.id} className="nisoo-rich-action-card" aria-label={`已邀请伙伴：${pName}`}>
            <div className="nisoo-rich-card-head">
              <span className="nisoo-rich-card-icon" aria-hidden="true">
                <UserPlus size={18} />
              </span>
              <div className="nisoo-rich-card-titles">
                <strong>{pName}</strong>
                <small>
                  {isArchived
                    ? '已送走归档'
                    : isResident
                      ? '已留作常驻 · 已入住家园'
                      : '受邀加入本会话 · 事实共享 / 关系独立'}
                </small>
              </div>
            </div>
            <div className="nisoo-rich-card-preview">
              <p>{pDesc}</p>
            </div>
            {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
            {!isArchived ? (
              <>
                <button
                  type="button"
                  className="nisoo-rich-card-cta"
                  onClick={() => onSelectPartner?.(pid)}
                >
                  跟 {pName} 对话
                </button>
                <div className="nisoo-rich-card-subops">
                  {!isResident ? (
                    <button
                      type="button"
                      className="nisoo-worker-act-btn"
                      disabled={busyId === item.id}
                      onClick={() => void actPartnerCard(item, pid, 'promote')}
                    >
                      <Home size={11.5} /> 留作常驻（入住家园）
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="nisoo-worker-act-btn"
                    disabled={busyId === item.id}
                    onClick={() => void actPartnerCard(item, pid, 'archive')}
                  >
                    <UserMinus size={11.5} /> 撤销送走
                  </button>
                </div>
              </>
            ) : null}
          </article>
        );
      })}

      {/* Muse-inspired Markdown Document Preview Cards (click to open right-side editor pane) */}
      {docCards.map((item) => {
        const projId = String(item.payload?.projectId || 'default');
        const projName = String(item.payload?.engineLabel || '项目文档');
        const filePath = String(item.payload?.filePath || '');
        const title = filePath.split(/[\\/]/).pop()?.replace(/\.md$/i, '') || filePath;
        const diffText = String(item.payload?.diff || '').trim();
        const previewLines = diffText
          .split(/\r?\n/)
          .filter((l) => !l.startsWith('---') && !l.startsWith('+++') && !l.startsWith('@@'))
          .map((l) => l.replace(/^[+-]\s?/, ''))
          .slice(0, 3)
          .join('\n');
        return (
          <button
            key={item.id}
            type="button"
            className="nisoo-doc-preview-card"
            onClick={() => onOpenProjectDoc?.(projId, filePath, projName)}
          >
            {previewLines ? (
              <div className="nisoo-doc-preview-excerpt">
                <pre>{previewLines}</pre>
              </div>
            ) : null}
            <div className="nisoo-doc-preview-foot">
              <span className="nisoo-doc-preview-badge">
                <FileText size={13} /> MD
              </span>
              <span className="nisoo-doc-preview-meta">
                <strong>{title}</strong>
                <small>{projName} · 点击在右侧查看与编辑</small>
              </span>
            </div>
          </button>
        );
      })}

      {actionableItems.map((item) => {
        const isOpen = Boolean(expanded[item.id]);
        const errMsg = errorById[item.id];
        const honesty = resolveReceiptHonestyBadge(item);
        const statusText = honesty.label;
        const tone = stateToneClass(item.state, item.honestyMark);

        if (item.kind === 'approval_card') {
          const target = String(item.payload?.target || item.payload?.filePath || '受控本地动作');
          const summary = String(
            item.payload?.summary ||
              item.payload?.description ||
              '对外或受控操作需你确认后才会执行。',
          );
          const scope = String(item.payload?.scope || 'scoped_action');
          const expired = Boolean(item.expiresAt && Date.parse(item.expiresAt) <= Date.now());
          const canAct = item.state === 'pending' && !expired;
          if (canAct && boardOpen) {
            return (
              <div key={item.id} className="nisoo-inline-approval-docked" role="status" aria-label="已在看板打开的待确认项">
                <span className="nisoo-inline-approval-docked-main">
                  <i className="nisoo-dot is-amber" aria-hidden="true" />
                  <strong>{target}</strong>
                </span>
                <span className="nisoo-inline-approval-docked-note">已在右侧看板打开</span>
              </div>
            );
          }
          return (
            <article
              key={item.id}
              className={`nisoo-inline-approval-card${canAct ? ' is-pending' : ' is-settled'}`}
              aria-label="审批卡片"
            >
              <div className="nisoo-ia-head">
                <span className="nisoo-ia-eyebrow">
                  <i className={`nisoo-dot ${canAct ? 'is-amber' : tone === 'is-ok' ? 'is-green' : 'is-muted'}`} aria-hidden="true" />
                  <span>{expired && item.state === 'pending' ? '已过期' : canAct ? '待确认' : statusText}</span>
                </span>
                <strong className="nisoo-ia-title">{target}</strong>
              </div>
              <p className="nisoo-ia-desc">{summary}</p>
              {isOpen ? (
                <div className="nisoo-ia-chain">
                  <span>范围：{scope}</span>
                  <span>来源：{item.source}</span>
                  <span>版本：v{item.actionVersion}</span>
                  {item.decidedBy ? <span>处理端：{item.decidedBy}</span> : null}
                  {item.expiresAt ? <span>截止：{new Date(item.expiresAt).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })}</span> : null}
                </div>
              ) : null}
              {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
              <div className="nisoo-ia-actions">
                {canAct ? (
                  <>
                    <button
                      type="button"
                      className="nisoo-btn-amber"
                      disabled={Boolean(busyId)}
                      onClick={() => void decide(item, 'approve')}
                    >
                      {busyId === item.id ? '处理中…' : '批准'}
                    </button>
                    <button
                      type="button"
                      className="nisoo-btn-soft"
                      disabled={Boolean(busyId)}
                      onClick={() => void decide(item, 'reject')}
                    >
                      退回
                    </button>
                  </>
                ) : null}
                <button
                  type="button"
                  className="nisoo-btn-soft"
                  onClick={() => setExpanded((prev) => ({ ...prev, [item.id]: !isOpen }))}
                >
                  {isOpen ? '收起链路' : '看链路'}
                </button>
                {onOpenBoard ? (
                  <button type="button" className="nisoo-btn-soft" onClick={onOpenBoard}>
                    看看板
                  </button>
                ) : null}
              </div>
            </article>
          );
        }

        const question = String(item.payload?.question || '需要你拍板一个方案');
        const scope = String(item.payload?.scope || 'business_decision');
        const multiSelect = Boolean(item.payload?.multiSelect);
        const allowCustom = Boolean(item.payload?.allowCustomText);
        const timeoutPaused = Boolean(item.payload?.timeoutPaused);
        const rawOptions = Array.isArray(item.payload?.options) ? (item.payload.options as DecisionOptionItem[]) : [];
        const answeredOpts = Array.isArray(item.payload?.selectedOptions)
          ? (item.payload.selectedOptions as string[])
          : [];
        const answeredCustom = String(item.payload?.customText || '');
        const canAnswer = item.state === 'waiting_human' || item.state === 'pending';
        const currentSelected = canAnswer ? selectedById[item.id] || [] : answeredOpts;
        return (
          <article key={item.id} className="nisoo-receipt-card is-decision" aria-label="业务决策卡片">
            <div className="nisoo-receipt-head">
              <span className="nisoo-receipt-title">
                <HelpCircle size={14} /> 方案拍板 · {question}
              </span>
              <span className={`nisoo-receipt-badge ${tone}`}>{statusText}</span>
            </div>
            <div className="nisoo-receipt-meta">
              <span>来源：{item.source}</span>
              <span>范围：{scope}</span>
              <span>版本：v{item.actionVersion}</span>
              {timeoutPaused && canAnswer ? <span>等待期间已暂停超时计时</span> : null}
              {item.decidedBy ? <span>作答端：{item.decidedBy}</span> : null}
            </div>
            <UiChoicePoll
              title={question}
              multiple={multiSelect}
              options={rawOptions.map((opt) => ({
                id: opt.id,
                label: `${opt.id}. ${opt.label}`,
                description: opt.description,
                recommended: opt.recommended,
              }))}
              value={currentSelected}
              onValueChange={(next) => {
                if (!canAnswer || Boolean(busyId)) return;
                setSelectedById((prev) => ({ ...prev, [item.id]: next }));
              }}
              submitted={!canAnswer}
              showResults={!canAnswer}
              busy={busyId === item.id}
              disabled={!canAnswer || Boolean(busyId)}
              submitLabel="确认选择并继续"
              submittedNote={answeredCustom ? `已确认 · 补充：${answeredCustom}` : '已确认该业务方案'}
              onSubmit={canAnswer ? () => void answerDecision(item) : undefined}
            />
            {canAnswer && allowCustom ? (
              <input
                type="text"
                className="nisoo-decision-custom-input"
                placeholder="补充你的定制要求（可选）"
                value={customById[item.id] || ''}
                disabled={Boolean(busyId)}
                onChange={(e) => setCustomById((prev) => ({ ...prev, [item.id]: e.target.value }))}
              />
            ) : null}
            <p className="nisoo-muted-note">仅作业务方案选择，不自动放行后续高危命令或权限审批。</p>
            {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
          </article>
        );
      })}
    </section>
  );
});
