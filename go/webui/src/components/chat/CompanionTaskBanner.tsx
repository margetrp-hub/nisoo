import { UiStepper, type StepperItem } from '@ai-design-system/react';
import { ArrowRight, CheckCircle2, Clock, Sparkles } from 'lucide-react';
import { memo } from 'react';
import type { ExecutionReceiptItem } from './ExecutionReceiptCards';

export type SwarmDelegationItem = {
  delegationId: string;
  fromAgent: string;
  toAgent: string;
  hopDepth: number;
  goal: string;
  state: string;
  progressCount: number;
  resultSummary?: string;
  errorMessage?: string;
  updatedAt: string;
};

const MAX_VISIBLE_ROWS = 4;

function delegationBadge(state: string): { label: string; tone: string } {
  switch (state) {
    case 'completed':
      return { label: '完成', tone: 'is-ok' };
    case 'running':
    case 'queued':
      return { label: '推进中', tone: 'is-warn' };
    case 'waiting_human':
      return { label: '等你拍板', tone: 'is-warn' };
    case 'budget_blocked':
      return { label: '已达上限', tone: 'is-err' };
    case 'failed':
    case 'unknown_after_crash':
      return { label: '待核实', tone: 'is-err' };
    default:
      return { label: state, tone: 'is-muted' };
  }
}

function buildDelegationSteps(item: SwarmDelegationItem): StepperItem[] {
  const isError =
    item.state === 'failed' ||
    item.state === 'budget_blocked' ||
    item.state === 'unknown_after_crash';
  const isQueued = item.state === 'queued';
  const isRunning = item.state === 'running';
  const isWaiting = item.state === 'waiting_human';
  const isDone = item.state === 'completed';

  return [
    {
      id: 'dispatch',
      title: '已派发',
      status: isQueued ? 'current' : 'done',
    },
    {
      id: 'execute',
      title: item.progressCount > 0 ? `推进中 (${item.progressCount})` : '推进中',
      status: isError
        ? 'error'
        : isDone || isWaiting
          ? 'done'
          : isRunning
            ? 'current'
            : 'pending',
    },
    {
      id: 'finish',
      title: isWaiting ? '等你拍板' : '已收口',
      status: isDone ? 'done' : isWaiting ? 'current' : 'pending',
    },
  ];
}

export function deriveCompanionTaskPhase(
  delegations: SwarmDelegationItem[],
  receipts: ExecutionReceiptItem[],
): {
  activeCount: number;
  pendingApprovalCount: number;
  pendingDecisionCount: number;
  unknownCrashCount: number;
  completedCount: number;
  agentCount: number;
  batchCompleted: boolean;
} {
  let activeCount = 0;
  let pendingApprovalCount = 0;
  let pendingDecisionCount = 0;
  let unknownCrashCount = 0;
  let completedCount = 0;
  const agents = new Set<string>();

  for (const d of delegations) {
    if (d.toAgent) agents.add(d.toAgent);
    if (d.state === 'running' || d.state === 'queued') activeCount++;
    else if (d.state === 'waiting_human') pendingDecisionCount++;
    else if (d.state === 'completed') completedCount++;
    else if (d.state === 'unknown_after_crash') unknownCrashCount++;
  }
  for (const r of receipts) {
    if (r.source) agents.add(r.source);
    if (r.kind === 'approval_card' && r.state === 'pending') pendingApprovalCount++;
    else if (r.kind === 'decision_card' && (r.state === 'waiting_human' || r.state === 'pending')) pendingDecisionCount++;
    else if (r.state === 'unknown_after_crash') unknownCrashCount++;
    else if (r.state === 'completed' || r.state === 'verified' || r.state === 'answered' || r.state === 'approved') {
      completedCount++;
    }
  }

  const batchCompleted =
    completedCount > 0 &&
    activeCount === 0 &&
    pendingApprovalCount === 0 &&
    pendingDecisionCount === 0 &&
    unknownCrashCount === 0;

  return {
    activeCount,
    pendingApprovalCount,
    pendingDecisionCount,
    unknownCrashCount,
    completedCount,
    agentCount: agents.size,
    batchCompleted,
  };
}

// CompanionTaskBanner blends calm 3-state companion rhythm (active progress -> decision spotlight ->
// completion ritual) while strictly preserving F14.2 evidence cards as the sole action authority.
export const CompanionTaskBanner = memo(function CompanionTaskBanner({
  delegations,
  receipts,
  completionDismissed,
  onJumpToReceipts,
  onDismissCompletion,
}: {
  delegations: SwarmDelegationItem[];
  receipts: ExecutionReceiptItem[];
  completionDismissed?: boolean;
  onJumpToReceipts?: () => void;
  onDismissCompletion?: () => void;
}) {
  const summary = deriveCompanionTaskPhase(delegations, receipts);
  const pendingTotal = summary.pendingApprovalCount + summary.pendingDecisionCount + summary.unknownCrashCount;

  // State 2: Spotlight pending approvals / decisions / crash checks -> jump directly to full F14.2 card.
  if (pendingTotal > 0) {
    return (
      <section className="nisoo-task-banner is-attention" aria-label="待你确认事项">
        <div className="nisoo-task-banner-head">
          <span className="nisoo-task-banner-title">
            <Clock size={14} /> 有 {pendingTotal} 项需要你亲自确认
          </span>
          {onJumpToReceipts ? (
            <button type="button" className="nisoo-task-banner-link" onClick={onJumpToReceipts}>
              查看原卡与证据 <ArrowRight size={13} />
            </button>
          ) : null}
        </div>
        <p className="nisoo-muted-note">
          {summary.pendingApprovalCount > 0 ? `权限审批 ${summary.pendingApprovalCount} 项 · ` : ''}
          {summary.pendingDecisionCount > 0 ? `方案拍板 ${summary.pendingDecisionCount} 项 · ` : ''}
          {summary.unknownCrashCount > 0 ? `崩溃待核实 ${summary.unknownCrashCount} 项 · ` : ''}
          全部操作均在结构化原卡上执行，不经角色改写。
        </p>
      </section>
    );
  }

  // State 1: Active multi-agent progress strip (max 4 concise rows, remainder collapsed).
  if (summary.activeCount > 0) {
    const visible = delegations.slice(0, MAX_VISIBLE_ROWS);
    const overflow = Math.max(0, delegations.length - visible.length);
    return (
      <section className="nisoo-task-banner is-working" aria-label="多助手协作进度">
        <div className="nisoo-task-banner-head">
          <span className="nisoo-task-banner-title">协作推进中 · {summary.activeCount} 项进行中</span>
          {overflow > 0 ? <span className="nisoo-receipt-badge is-muted">+{overflow} 项已折叠</span> : null}
        </div>
        <ul className="nisoo-task-rows">
          {visible.map((item) => {
            const badge = delegationBadge(item.state);
            const steps = buildDelegationSteps(item);
            return (
              <li key={item.delegationId} className="nisoo-task-row">
                <div className="nisoo-task-row-top">
                  <strong>{item.toAgent}</strong>
                  <span className="nisoo-task-row-goal">{item.goal}</span>
                  <span className={`nisoo-receipt-badge ${badge.tone}`}>{badge.label}</span>
                </div>
                <UiStepper
                  variant="dots"
                  className="nisoo-task-stepper"
                  label={`${item.toAgent} 协作阶段`}
                  steps={steps}
                />
              </li>
            );
          })}
        </ul>
      </section>
    );
  }

  // State 3: Calm completion ritual card with 3 stat tiles + archive button.
  if (summary.batchCompleted && !completionDismissed) {
    return (
      <section className="nisoo-task-banner is-celebrate" aria-label="本批任务已完成">
        <div className="nisoo-task-banner-head">
          <span className="nisoo-task-banner-title">
            <Sparkles size={14} /> 全部完成，本轮已收口
          </span>
          {onDismissCompletion ? (
            <button type="button" className="nisoo-goal-btn-ghost" onClick={onDismissCompletion}>
              <CheckCircle2 size={13} /> 收工归档
            </button>
          ) : null}
        </div>
        <div className="nisoo-task-metrics">
          <div className="nisoo-task-metric">
            <strong className="tabular-nums">{summary.completedCount}</strong>
            <span>已完成步骤</span>
          </div>
          <div className="nisoo-task-metric">
            <strong className="tabular-nums">{Math.max(1, summary.agentCount)}</strong>
            <span>参与助手</span>
          </div>
          <div className="nisoo-task-metric">
            <strong className="tabular-nums">0</strong>
            <span>待跟进事项</span>
          </div>
        </div>
      </section>
    );
  }

  return null;
});
