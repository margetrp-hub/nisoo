import { AlertTriangle, Check, ChevronDown, ChevronRight, FileDiff, HelpCircle, ShieldAlert, Terminal, X } from 'lucide-react';
import { memo, useState } from 'react';
import { ApiError, apiRequest } from '../../lib/api';

export type DecisionOptionItem = {
  id: string;
  label: string;
  description?: string;
  recommended?: boolean;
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
  waiting_human: '等你拍板',
  answered: '已作答',
  approved: '已批准',
  rejected: '已拒绝',
  expired: '已过期',
  verified: '已核实',
  completed: '已完成',
  failed: '失败',
  local_stopped: '已停止',
  cancelled: '已取消',
  unknown_after_crash: '结果未知 · 请先核实',
  budget_blocked: '已达防环上限',
};

function stateToneClass(state: string): string {
  switch (state) {
    case 'approved':
    case 'verified':
    case 'completed':
    case 'answered':
      return 'is-ok';
    case 'pending':
    case 'waiting_human':
    case 'unknown_after_crash':
    case 'budget_blocked':
      return 'is-warn';
    case 'rejected':
    case 'expired':
    case 'failed':
      return 'is-err';
    default:
      return 'is-muted';
  }
}

export const ExecutionReceiptCards = memo(function ExecutionReceiptCards({
  items,
  onUpdated,
}: {
  items: ExecutionReceiptItem[];
  onUpdated?: (updated: ExecutionReceiptItem) => void;
}) {
  const [busyId, setBusyId] = useState('');
  const [errorById, setErrorById] = useState<Record<string, string>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [selectedById, setSelectedById] = useState<Record<string, string[]>>({});
  const [customById, setCustomById] = useState<Record<string, string>>({});

  if (!items.length) return null;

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

  function toggleDecisionOption(cardId: string, optId: string, multiSelect: boolean) {
    setSelectedById((prev) => {
      const cur = prev[cardId] || [];
      if (!multiSelect) {
        return { ...prev, [cardId]: cur.includes(optId) ? [] : [optId] };
      }
      return {
        ...prev,
        [cardId]: cur.includes(optId) ? cur.filter((x) => x !== optId) : [...cur, optId],
      };
    });
  }

  return (
    <section className="nisoo-receipts-stack" aria-label="结构化执行回执">
      {items.map((item) => {
        const isOpen = Boolean(expanded[item.id]);
        const errMsg = errorById[item.id];
        const statusText = STATE_LABELS[item.state] || item.state;
        const tone = stateToneClass(item.state);

        if (item.kind === 'approval_card') {
          const target = String(item.payload?.target || item.payload?.filePath || '受控本地动作');
          const scope = String(item.payload?.scope || 'scoped_action');
          const expired = Boolean(item.expiresAt && Date.parse(item.expiresAt) <= Date.now());
          const canAct = item.state === 'pending' && !expired;
          return (
            <article key={item.id} className="nisoo-receipt-card is-approval" aria-label="审批卡片">
              <div className="nisoo-receipt-head">
                <span className="nisoo-receipt-title">
                  <ShieldAlert size={14} /> 审批确认 · {target}
                </span>
                <span className={`nisoo-receipt-badge ${tone}`}>
                  {expired && item.state === 'pending' ? '已过期' : statusText}
                </span>
              </div>
              <div className="nisoo-receipt-meta">
                <span>范围：{scope}</span>
                <span>版本：v{item.actionVersion}</span>
                {item.decidedBy ? <span>处理端：{item.decidedBy}</span> : null}
                {item.expiresAt ? <span>截止：{new Date(item.expiresAt).toLocaleTimeString('zh-CN')}</span> : null}
              </div>
              {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
              {canAct ? (
                <div className="nisoo-receipt-actions">
                  <button
                    type="button"
                    className="muse-goal-btn-ghost"
                    disabled={Boolean(busyId)}
                    onClick={() => void decide(item, 'reject')}
                  >
                    <X size={13} /> 拒绝
                  </button>
                  <button
                    type="button"
                    className="muse-goal-btn-primary"
                    disabled={Boolean(busyId)}
                    onClick={() => void decide(item, 'approve')}
                  >
                    <Check size={13} /> 批准执行
                  </button>
                </div>
              ) : null}
            </article>
          );
        }

        if (item.kind === 'diff_card') {
          const filePath = String(item.payload?.filePath || '');
          const targetSha = String(item.payload?.targetSha || '');
          const patch = String(item.payload?.patch || '');
          return (
            <article key={item.id} className="nisoo-receipt-card is-diff" aria-label="文件差异卡片">
              <div className="nisoo-receipt-head">
                <button
                  type="button"
                  className="nisoo-receipt-toggle"
                  onClick={() => setExpanded((prev) => ({ ...prev, [item.id]: !isOpen }))}
                >
                  {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                  <FileDiff size={14} /> 变更回执 · {filePath || item.id}
                </button>
                <span className={`nisoo-receipt-badge ${tone}`}>{statusText}</span>
              </div>
              {targetSha ? (
                <div className="nisoo-receipt-meta">
                  <span>SHA-256：{targetSha.slice(0, 16)}…</span>
                  {item.payload?.summaryOnly ? <span>已自动折叠超长差异</span> : null}
                </div>
              ) : null}
              {isOpen && patch ? <pre className="nisoo-receipt-pre">{patch}</pre> : null}
            </article>
          );
        }

        if (item.kind === 'decision_card') {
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
                <span>{multiSelect ? '多选' : '单选'}</span>
                {timeoutPaused && canAnswer ? <span>等待期间已暂停超时计时</span> : null}
                {item.decidedBy ? <span>作答端：{item.decidedBy}</span> : null}
              </div>
              <div className="nisoo-decision-options" role="group" aria-label="决策选项">
                {rawOptions.map((opt) => {
                  const active = currentSelected.includes(opt.id);
                  return (
                    <button
                      key={opt.id}
                      type="button"
                      className={`nisoo-decision-opt${active ? ' is-selected' : ''}`}
                      disabled={!canAnswer || Boolean(busyId)}
                      aria-pressed={active}
                      onClick={() => toggleDecisionOption(item.id, opt.id, multiSelect)}
                    >
                      <span className="nisoo-decision-opt-head">
                        <strong>
                          {opt.id}. {opt.label}
                        </strong>
                        {opt.recommended ? <span className="nisoo-decision-rec">推荐</span> : null}
                      </span>
                      {opt.description ? <span className="nisoo-decision-opt-desc">{opt.description}</span> : null}
                    </button>
                  );
                })}
              </div>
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
              {!canAnswer && answeredCustom ? (
                <p className="nisoo-muted-note">补充说明：{answeredCustom}</p>
              ) : null}
              <p className="nisoo-muted-note">仅作业务方案选择，不自动放行后续高危命令或权限审批。</p>
              {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
              {canAnswer ? (
                <div className="nisoo-receipt-actions">
                  <button
                    type="button"
                    className="muse-goal-btn-primary"
                    disabled={Boolean(busyId)}
                    onClick={() => void answerDecision(item)}
                  >
                    <Check size={13} /> 确认选择并继续
                  </button>
                </div>
              ) : null}
            </article>
          );
        }

        // command_receipt
        const agent = String(item.payload?.agent || item.source || 'native');
        const thread = String(item.payload?.thread || '');
        const turn = String(item.payload?.turn || '');
        const exitCode = item.payload?.exitCode !== undefined ? String(item.payload.exitCode) : 'unknown';
        const output = String(item.payload?.output || '');
        const handoffFrom = String(item.payload?.handoffFromThread || '');
        const contextMode = String(item.payload?.contextMode || '');
        const intentId = String(item.payload?.intentId || '');
        const isCrashUnknown = item.state === 'unknown_after_crash' && Boolean(intentId);
        return (
          <article key={item.id} className="nisoo-receipt-card is-command" aria-label="原生执行回执">
            <div className="nisoo-receipt-head">
              <button
                type="button"
                className="nisoo-receipt-toggle"
                onClick={() => setExpanded((prev) => ({ ...prev, [item.id]: !isOpen }))}
              >
                {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                {isCrashUnknown ? <AlertTriangle size={14} /> : <Terminal size={14} />} {agent.toUpperCase()} 原生回执
              </button>
              <span className={`nisoo-receipt-badge ${tone}`}>{statusText} · exit {exitCode}</span>
            </div>
            <div className="nisoo-receipt-meta">
              {thread ? <span>线程：{thread.slice(0, 18)}</span> : null}
              {turn ? <span>轮次：{turn.slice(0, 18)}</span> : null}
              {contextMode ? <span>上下文：{contextMode === 'delta' ? '增量节流' : '全量同步'}</span> : null}
              {handoffFrom ? <span>接力自：{handoffFrom.slice(0, 16)}</span> : null}
            </div>
            {errMsg ? <p className="nisoo-receipt-err" role="alert">{errMsg}</p> : null}
            {isCrashUnknown ? (
              <div className="nisoo-receipt-actions">
                <button
                  type="button"
                  className="muse-goal-btn-ghost"
                  disabled={Boolean(busyId)}
                  onClick={() => void reconcileIntent(item, 'mark_cancelled')}
                >
                  <X size={13} /> 标记取消
                </button>
                <button
                  type="button"
                  className="muse-goal-btn-primary"
                  disabled={Boolean(busyId)}
                  onClick={() => void reconcileIntent(item, 'verified_completed')}
                >
                  <Check size={13} /> 已核实完成
                </button>
              </div>
            ) : null}
            {isOpen && output ? <pre className="nisoo-receipt-pre">{output}</pre> : null}
          </article>
        );
      })}
    </section>
  );
});
