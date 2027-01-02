import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Maximize2,
} from 'lucide-react';
import { memo, useEffect, useMemo, useState, type ReactNode } from 'react';
import { apiRequest } from '../../lib/api';
import type { CompanionReminderItem } from '../RemindersDialog';
import { resolveReceiptHonestyBadge, type ExecutionReceiptItem } from './ExecutionReceiptCards';
import { useMultiSessionStatuses } from './multiSessionStore';
import type { CompanionSession } from './types';
import type { BridgeApprovalNotice } from './useCompanionEvents';

function formatBoardTimestamp(raw?: string): string {
  if (!raw) return '刚刚';
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return '刚刚';
  const now = new Date();
  const isToday =
    dt.getFullYear() === now.getFullYear() &&
    dt.getMonth() === now.getMonth() &&
    dt.getDate() === now.getDate();
  const hm = dt.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false });
  if (isToday) return `今天 ${hm}`;
  const yest = new Date(now.getTime() - 86400000);
  const isYesterday =
    dt.getFullYear() === yest.getFullYear() &&
    dt.getMonth() === yest.getMonth() &&
    dt.getDate() === yest.getDate();
  if (isYesterday) return `昨天 ${hm}`;
  return `${dt.getMonth() + 1}/${dt.getDate()} ${hm}`;
}

export type NisooRightBoardPanelProps = {
  open: boolean;
  widthPx: number;
  activeView: 'board' | 'persona';
  onViewChange: (view: 'board' | 'persona') => void;
  onToggleOpen: () => void;
  personaId: string;
  sessions: CompanionSession[];
  pendingApproval: BridgeApprovalNotice | null;
  approvingQuick: boolean;
  onQuickApprove: (allow: boolean) => Promise<void> | void;
  sessionReceipts: ExecutionReceiptItem[];
  onReceiptUpdated: (updated: ExecutionReceiptItem) => void;
  onOpenSession: (sessionId: string) => Promise<void> | void;
  onOpenGoalsTab: () => void;
  refreshKey?: number;
  personaContent?: ReactNode;
  windowControls?: ReactNode;
  variant?: 'sidebar' | 'sheet';
};

/**
 * Right collapsible & resizable `看板` (Board) panel + `~30px` collapsed peek strip
 * (`<` + amber pending badge + vertical `待确认`), faithfully matching the unified
 * Nisoo prototype while wiring 100% live approval/session/reminder/run data.
 */
export const NisooRightBoardPanel = memo(function NisooRightBoardPanel({
  open,
  widthPx,
  activeView,
  onViewChange,
  onToggleOpen,
  personaId,
  sessions,
  pendingApproval,
  approvingQuick,
  onQuickApprove,
  sessionReceipts,
  onReceiptUpdated,
  onOpenSession,
  onOpenGoalsTab,
  refreshKey = 0,
  personaContent,
  windowControls,
  variant = 'sidebar',
}: NisooRightBoardPanelProps) {
  const [todoExpanded, setTodoExpanded] = useState(false);
  const [runningExpanded, setRunningExpanded] = useState(false);
  const [receiptsExpanded, setReceiptsExpanded] = useState(false);
  const [reminders, setReminders] = useState<CompanionReminderItem[]>([]);
  const [workItems, setWorkItems] = useState<Array<{
    id: string;
    target: string;
    goal: string;
    state: string;
    workSessionId?: string;
    summary?: string;
    updatedAt?: string;
  }>>([]);
  const [boardPendingReceipts, setBoardPendingReceipts] = useState<ExecutionReceiptItem[]>([]);
  const [busyReceiptId, setBusyReceiptId] = useState('');
  const [expandedChainId, setExpandedChainId] = useState('');
  const sessionStatuses = useMultiSessionStatuses();

  useEffect(() => {
    if (!open && variant === 'sidebar') return;
    const controller = new AbortController();
    const pid = encodeURIComponent(personaId || 'default');
    void Promise.allSettled([
      apiRequest<{ items?: CompanionReminderItem[] }>(`/api/v1/companion/reminders?personaId=${pid}`, {
        signal: controller.signal,
      }),
      apiRequest<{
        items?: Array<{
          id: string;
          target: string;
          goal: string;
          state: string;
          workSessionId?: string;
          summary?: string;
          updatedAt?: string;
        }>;
        pendingApprovals?: ExecutionReceiptItem[];
      }>('/api/v1/work-items', { signal: controller.signal }),
    ]).then(([remRes, workRes]) => {
      if (controller.signal.aborted) return;
      setReminders(remRes.status === 'fulfilled' && Array.isArray(remRes.value?.items) ? remRes.value.items : []);
      if (workRes.status === 'fulfilled') {
        setWorkItems(Array.isArray(workRes.value?.items) ? workRes.value.items.slice(0, 12) : []);
        setBoardPendingReceipts(Array.isArray(workRes.value?.pendingApprovals) ? workRes.value.pendingApprovals : []);
      } else {
        setWorkItems([]);
        setBoardPendingReceipts([]);
      }
    });
    return () => controller.abort();
  }, [open, personaId, refreshKey, variant]);

  function scoreReceiptRisk(item: ExecutionReceiptItem): { rank: number; riskLabel: string; impactLabel: string } {
    const serverTier = String((item as ExecutionReceiptItem & { riskTier?: string }).riskTier || '').toLowerCase();
    if (serverTier === 'high') return { rank: 3, riskLabel: '高风险', impactLabel: '需人工拍板' };
    if (serverTier === 'medium') return { rank: 2, riskLabel: '中风险', impactLabel: '收益待确认' };
    if (serverTier === 'low') return { rank: 1, riskLabel: '低风险', impactLabel: '安全可控' };
    const raw = `${String(item.payload?.target || '')} ${String(item.payload?.summary || '')} ${String(item.payload?.scope || '')} ${String(item.payload?.risk || '')}`.toLowerCase();
    if (/(delete|rm |drop|billing|charge|pay|auth|secret|token|migrate|push|merge|高风险|high)/.test(raw)) {
      return { rank: 3, riskLabel: '高风险', impactLabel: '需人工拍板' };
    }
    if (/(write|edit|install|config|deploy|medium|中风险)/.test(raw)) {
      return { rank: 2, riskLabel: '中风险', impactLabel: '收益待确认' };
    }
    return { rank: 1, riskLabel: '低风险', impactLabel: '安全可控' };
  }

  const pendingReceipts = useMemo(() => {
    const merged = new Map<string, ExecutionReceiptItem>();
    for (const item of [...boardPendingReceipts, ...sessionReceipts]) {
      const isPending =
        (item.kind === 'approval_card' && item.state === 'pending') ||
        (item.kind === 'decision_card' && (item.state === 'waiting_human' || item.state === 'pending'));
      if (isPending) merged.set(item.id, item);
    }
    return Array.from(merged.values()).sort((a, b) => scoreReceiptRisk(b).rank - scoreReceiptRisk(a).rank);
  }, [boardPendingReceipts, sessionReceipts]);

  const totalPending = (pendingApproval ? 1 : 0) + pendingReceipts.length;

  const traceReceipts = useMemo(
    () =>
      sessionReceipts
        .filter((item) => item.kind === 'command_receipt' || item.kind === 'diff_card')
        .slice(0, 6),
    [sessionReceipts],
  );

  const traceSummaryCounts = useMemo(() => {
    let ok = 0;
    let warn = 0;
    let err = 0;
    for (const rc of traceReceipts) {
      const b = resolveReceiptHonestyBadge(rc);
      if (b.symbol === '✓') ok++;
      else if (b.symbol === '!') err++;
      else warn++;
    }
    return { ok, warn, err };
  }, [traceReceipts]);

  const runningSessions = useMemo(() => {
    return sessions.filter((s) => {
      const st = sessionStatuses[s.id]?.status;
      return st === 'streaming' || st === 'waiting_approval' || st === 'waiting_external';
    });
  }, [sessionStatuses, sessions]);

  const activeWorkItems = useMemo(
    () => workItems.filter((w) => w.state === 'running' || w.state === 'queued' || w.state === 'waiting_human'),
    [workItems],
  );

  const recentWorkItems = useMemo(
    () => workItems.filter((w) => w.state === 'completed' || w.state === 'failed').slice(0, 6),
    [workItems],
  );

  const upcomingReminders = useMemo(
    () => reminders.filter((r) => String(r.status || 'pending') !== 'done' && String(r.status || '') !== 'completed'),
    [reminders],
  );

  const decideReceipt = async (item: ExecutionReceiptItem, decision: 'approve' | 'reject') => {
    if (busyReceiptId) return;
    setBusyReceiptId(item.id);
    try {
      const updated = await apiRequest<ExecutionReceiptItem>('/api/v1/approvals/decide', {
        method: 'POST',
        body: JSON.stringify({
          id: item.id,
          actionVersion: item.actionVersion,
          decision,
          actorDevice: 'webui-board',
        }),
      });
      setBoardPendingReceipts((prev) => prev.filter((x) => x.id !== item.id));
      onReceiptUpdated(updated);
    } catch {
      // keep card visible for retry
    } finally {
      setBusyReceiptId('');
    }
  };

  const answerDecisionCard = async (item: ExecutionReceiptItem, optionId: string, customText?: string) => {
    if (busyReceiptId) return;
    setBusyReceiptId(item.id);
    try {
      const updated = await apiRequest<ExecutionReceiptItem>('/api/v1/decisions/answer', {
        method: 'POST',
        body: JSON.stringify({
          id: item.id,
          actionVersion: item.actionVersion,
          selectedOptions: optionId ? [optionId] : [],
          customText: customText || '',
          actorDevice: 'webui-board',
        }),
      });
      setBoardPendingReceipts((prev) => prev.filter((x) => x.id !== item.id));
      onReceiptUpdated(updated);
    } catch {
      // keep card visible for retry
    } finally {
      setBusyReceiptId('');
    }
  };

  if (variant === 'sidebar' && !open) {
    return (
      <button
        type="button"
        className="nisoo-board-peek-strip"
        onClick={onToggleOpen}
        title="展开右侧看板与伙伴面板 (Ctrl+Shift+B)"
        aria-label={`展开看板与伙伴（${totalPending} 项待确认）`}
      >
        <ChevronLeft size={14} strokeWidth={2} className="nisoo-board-peek-arrow" aria-hidden="true" />
        <span className={`nisoo-board-peek-count tabular-nums${totalPending > 0 ? ' is-warn' : ''}`}>
          {totalPending}
        </span>
        <span className="nisoo-board-peek-label">看板</span>
      </button>
    );
  }

  const boardBody = (
    <div className="nisoo-board-scroll">
      {/* 1. 待确认（按时间排，逐条批） */}
      <section className="nisoo-board-section" aria-label="待确认事项">
        <div className="nisoo-board-sec-head">
          <span className="nisoo-board-sec-title">
            <i className="nisoo-dot is-amber" aria-hidden="true" />
            <span>待确认</span>
            <em className="nisoo-board-count-pill is-amber tabular-nums">{totalPending}</em>
          </span>
        </div>

        <div className="nisoo-board-card-stack">
          {pendingApproval ? (
            <article className="nisoo-board-approval-card">
              <div className="nisoo-board-card-time tabular-nums">刚刚</div>
              <h4 className="nisoo-board-card-title">{pendingApproval.title || '受控执行待确认'}</h4>
              <p className="nisoo-board-card-desc">
                {pendingApproval.text || '对外操作或敏感动作先停在这里等你拍板。'}
              </p>
              <div className="nisoo-board-card-actions">
                <button
                  type="button"
                  className="nisoo-btn-amber"
                  disabled={approvingQuick}
                  onClick={() => void onQuickApprove(true)}
                >
                  批准
                </button>
                <button
                  type="button"
                  className="nisoo-btn-soft"
                  disabled={approvingQuick}
                  onClick={() => void onQuickApprove(false)}
                >
                  退回
                </button>
                <button
                  type="button"
                  className="nisoo-btn-link"
                  onClick={onOpenGoalsTab}
                >
                  看链路
                </button>
              </div>
            </article>
          ) : null}

          {pendingReceipts.map((item) => {
            const title = String(item.payload?.target || item.payload?.question || item.payload?.filePath || '受控动作待确认');
            const desc = String(item.payload?.summary || item.payload?.scope || '需要你的确认后才会继续推进。');
            const riskMeta = scoreReceiptRisk(item);
            const showChain = expandedChainId === item.id;
            return (
              <article key={item.id} className="nisoo-board-approval-card">
                <div className="nisoo-board-card-time tabular-nums">
                  {formatBoardTimestamp(item.createdAt)} · {riskMeta.riskLabel} · {riskMeta.impactLabel}
                </div>
                <h4 className="nisoo-board-card-title">{title}</h4>
                <p className="nisoo-board-card-desc">{desc}</p>
                {showChain ? (
                  <ol className="nisoo-board-timeline" aria-label="派单执行链路">
                    <li className="nisoo-bt-step is-done">
                      <span className="nisoo-bt-dot" aria-hidden="true" />
                      <div className="nisoo-bt-copy">
                        <strong>对话触发派单</strong>
                        <small>{formatBoardTimestamp(item.createdAt)} · 来源 {item.source || 'agent'}</small>
                      </div>
                    </li>
                    <li className="nisoo-bt-step is-done">
                      <span className="nisoo-bt-dot" aria-hidden="true" />
                      <div className="nisoo-bt-copy">
                        <strong>后台整理与风险扫描</strong>
                        <small>作用范围：{String(item.payload?.scope || 'scoped_action')}</small>
                      </div>
                    </li>
                    <li className="nisoo-bt-step is-waiting">
                      <span className="nisoo-bt-dot" aria-hidden="true" />
                      <div className="nisoo-bt-copy">
                        <strong>停在人工审批门禁（v{item.actionVersion}）</strong>
                        <small>等待你点击「批准」后才会执行对外或写操作</small>
                      </div>
                    </li>
                  </ol>
                ) : null}
                <div className="nisoo-board-card-actions">
                  {item.kind === 'approval_card' ? (
                    <>
                      <button
                        type="button"
                        className="nisoo-btn-amber"
                        disabled={busyReceiptId === item.id}
                        onClick={() => void decideReceipt(item, 'approve')}
                      >
                        批准
                      </button>
                      <button
                        type="button"
                        className="nisoo-btn-soft"
                        disabled={busyReceiptId === item.id}
                        onClick={() => void decideReceipt(item, 'reject')}
                      >
                        退回
                      </button>
                    </>
                  ) : item.kind === 'decision_card' ? (
                    <>
                      {Array.isArray(item.payload?.options) && item.payload.options.length > 0 ? (
                        (item.payload.options as Array<{ id?: string; label?: string }>).slice(0, 3).map((opt, oi) => (
                          <button
                            key={opt.id || oi}
                            type="button"
                            className={oi === 0 ? 'nisoo-btn-amber' : 'nisoo-btn-soft'}
                            disabled={busyReceiptId === item.id}
                            onClick={() => void answerDecisionCard(item, String(opt.id || ''))}
                          >
                            {opt.label || opt.id || `选项 ${oi + 1}`}
                          </button>
                        ))
                      ) : (
                        <>
                          <button
                            type="button"
                            className="nisoo-btn-amber"
                            disabled={busyReceiptId === item.id}
                            onClick={() => void answerDecisionCard(item, '', '同意执行')}
                          >
                            确认
                          </button>
                          <button
                            type="button"
                            className="nisoo-btn-soft"
                            disabled={busyReceiptId === item.id}
                            onClick={() => void answerDecisionCard(item, '', '暂不执行')}
                          >
                            取消
                          </button>
                        </>
                      )}
                    </>
                  ) : null}
                  <button
                    type="button"
                    className="nisoo-btn-link"
                    onClick={() => setExpandedChainId(showChain ? '' : item.id)}
                  >
                    {showChain ? '收起链路' : '看链路'}
                  </button>
                </div>
              </article>
            );
          })}

          {totalPending === 0 ? (
            <div className="nisoo-board-empty-card">
              <strong>暂无待确认项</strong>
              <p>高危或对外操作会先停在这里等你拍板。</p>
            </div>
          ) : null}
        </div>
      </section>

      {/* 2. 其他进度（待开始 / 执行中） */}
      <section className="nisoo-board-section" aria-label="其他进度">
        <div className="nisoo-board-group-eyebrow">其他进度</div>

        <button
          type="button"
          className="nisoo-board-collapse-row"
          onClick={() => setTodoExpanded((v) => !v)}
          aria-expanded={todoExpanded}
        >
          <span className="nisoo-board-sec-title">
            <i className="nisoo-dot is-muted" aria-hidden="true" />
            <span>待开始</span>
            <em className="nisoo-board-count-text tabular-nums">{upcomingReminders.length}</em>
          </span>
          {todoExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
        </button>

        {todoExpanded ? (
          <div className="nisoo-board-progress-list">
            {upcomingReminders.length ? (
              upcomingReminders.slice(0, 5).map((rem, idx) => (
                <button
                  key={rem.id || idx}
                  type="button"
                  className="nisoo-board-progress-item"
                  onClick={onOpenGoalsTab}
                >
                  <strong>{rem.title || rem.message || '待提醒事项'}</strong>
                  <small>{rem.triggerAt ? formatBoardTimestamp(rem.triggerAt) : '按计划触发'}</small>
                </button>
              ))
            ) : (
              <div className="nisoo-board-progress-empty">暂无排期中的待开始任务</div>
            )}
          </div>
        ) : null}

        <button
          type="button"
          className="nisoo-board-collapse-row"
          onClick={() => setRunningExpanded((v) => !v)}
          aria-expanded={runningExpanded}
        >
          <span className="nisoo-board-sec-title">
            <i className="nisoo-dot is-blue" aria-hidden="true" />
            <span>工作</span>
            <em className="nisoo-board-count-text tabular-nums">{runningSessions.length + activeWorkItems.length + recentWorkItems.length}</em>
          </span>
          {runningExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
        </button>

        {runningExpanded ? (
          <div className="nisoo-board-progress-list">
            {runningSessions.map((sess) => (
              <button
                key={sess.id}
                type="button"
                className="nisoo-board-progress-item"
                onClick={() => void onOpenSession(sess.id)}
              >
                <strong>{sess.title || '并行会话处理中'}</strong>
                <small>进行中 · 点击进入线程</small>
              </button>
            ))}
            {activeWorkItems.map((work) => (
              <button
                key={work.id}
                type="button"
                className="nisoo-board-progress-item"
                onClick={() => {
                  if (work.workSessionId) void onOpenSession(work.workSessionId);
                  else onOpenGoalsTab();
                }}
              >
                <strong>[{work.target}] {work.goal}</strong>
                <small>{work.state === 'waiting_human' ? '待确认' : '执行中'} · 点击打开线程</small>
              </button>
            ))}
            {recentWorkItems.map((work) => (
              <button
                key={work.id}
                type="button"
                className="nisoo-board-progress-item"
                onClick={() => {
                  if (work.workSessionId) void onOpenSession(work.workSessionId);
                  else onOpenGoalsTab();
                }}
              >
                <strong>[{work.target}] {work.goal}</strong>
                <small>{work.state === 'failed' ? '失败' : '已完成'} · {work.summary || '点击查看线程'}</small>
              </button>
            ))}
            {runningSessions.length === 0 && activeWorkItems.length === 0 && recentWorkItems.length === 0 ? (
              <div className="nisoo-board-progress-empty">暂无工作线程 · 在对话里交代任务即可并行派发</div>
            ) : null}
          </div>
        ) : null}

        {traceReceipts.length > 0 ? (
          <>
            <button
              type="button"
              className="nisoo-board-collapse-row"
              onClick={() => setReceiptsExpanded((v) => !v)}
              aria-expanded={receiptsExpanded}
            >
              <span className="nisoo-board-sec-title">
                <i className="nisoo-dot is-green" aria-hidden="true" />
                <span>最近回执</span>
                <em className="nisoo-board-count-text tabular-nums">{traceReceipts.length}</em>
                {!receiptsExpanded && (traceSummaryCounts.warn > 0 || traceSummaryCounts.err > 0) ? (
                  <span className="nisoo-board-mini-marks tabular-nums">
                    {traceSummaryCounts.warn > 0 ? <i className="is-warn">? {traceSummaryCounts.warn}</i> : null}
                    {traceSummaryCounts.err > 0 ? <i className="is-err">! {traceSummaryCounts.err}</i> : null}
                  </span>
                ) : null}
              </span>
              {receiptsExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            </button>

            {receiptsExpanded ? (
              <div className="nisoo-board-progress-list" aria-label="三态诚实执行回执">
                {traceReceipts.map((rc) => {
                  const badge = resolveReceiptHonestyBadge(rc);
                  const title = String(
                    rc.payload?.pipeline || rc.payload?.summary || rc.payload?.filePath || rc.source || '后台执行',
                  );
                  return (
                    <div key={rc.id} className="nisoo-board-receipt-item">
                      <div className="nisoo-board-receipt-row">
                        <strong title={title}>{title}</strong>
                        <span className={`nisoo-honesty-pill ${badge.tone}`}>{badge.label}</span>
                      </div>
                      <small className="tabular-nums">
                        {formatBoardTimestamp(rc.updatedAt || rc.createdAt)}
                        {Array.isArray(rc.waypoints) && rc.waypoints.length > 0 ? ` · ${rc.waypoints.join(' → ')}` : ''}
                      </small>
                    </div>
                  );
                })}
              </div>
            ) : null}
          </>
        ) : null}
      </section>
    </div>
  );

  if (variant === 'sheet') {
    return (
      <div className="nisoo-board-sheet-body">
        {activeView === 'persona' && personaContent ? personaContent : boardBody}
      </div>
    );
  }

  return (
    <aside
      className="nisoo-right-board"
      aria-label="右侧看板"
      style={{ width: `${widthPx}px`, flexBasis: `${widthPx}px` }}
    >
      <header className="nisoo-board-head is-desktop-drag">
        <div className="nisoo-board-head-left">
          <div className="nisoo-board-view-pills" role="tablist" aria-label="切换右侧面板视图">
            <button
              type="button"
              role="tab"
              aria-selected={activeView === 'board'}
              className={activeView === 'board' ? 'is-active' : undefined}
              onClick={() => onViewChange('board')}
            >
              看板
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={activeView === 'persona'}
              className={activeView === 'persona' ? 'is-active' : undefined}
              onClick={() => onViewChange('persona')}
            >
              伙伴
            </button>
          </div>
        </div>
        <div className="nisoo-board-head-actions">
          <button
            type="button"
            className="nisoo-board-goals-btn"
            onClick={onOpenGoalsTab}
            title="打开全屏看板"
            aria-label="全屏看板"
          >
            <Maximize2 size={12.5} strokeWidth={1.85} aria-hidden="true" />
            <span>全屏</span>
          </button>
          <button
            type="button"
            className="nisoo-board-collapse-btn"
            onClick={onToggleOpen}
            title="收起为右缘提醒窄条 (Ctrl+Shift+B)"
            aria-label="收起看板"
          >
            <ChevronRight size={15} />
          </button>
          {windowControls}
        </div>
      </header>

      {activeView === 'persona' && personaContent ? (
        <div className="nisoo-board-scroll is-persona">{personaContent}</div>
      ) : (
        boardBody
      )}
    </aside>
  );
});
