import { Check, ChevronDown, ChevronRight, FileDiff, ShieldAlert, Terminal, X } from 'lucide-react';
import { memo, useState } from 'react';
import { ApiError, apiRequest } from '../../lib/api';

export type ExecutionReceiptItem = {
  id: string;
  workspaceId?: string;
  sessionId?: string;
  workId?: string;
  runId?: string;
  source: string;
  eventId: string;
  seq: number;
  kind: 'approval_card' | 'diff_card' | 'command_receipt';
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
  approved: '已批准',
  rejected: '已拒绝',
  expired: '已过期',
  verified: '已核实',
  completed: '已完成',
  failed: '失败',
  local_stopped: '已停止',
  cancelled: '已取消',
};

function stateToneClass(state: string): string {
  switch (state) {
    case 'approved':
    case 'verified':
    case 'completed':
      return 'is-ok';
    case 'pending':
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

        // command_receipt
        const agent = String(item.payload?.agent || item.source || 'native');
        const thread = String(item.payload?.thread || '');
        const turn = String(item.payload?.turn || '');
        const exitCode = item.payload?.exitCode !== undefined ? String(item.payload.exitCode) : 'unknown';
        const output = String(item.payload?.output || '');
        const handoffFrom = String(item.payload?.handoffFromThread || '');
        return (
          <article key={item.id} className="nisoo-receipt-card is-command" aria-label="原生执行回执">
            <div className="nisoo-receipt-head">
              <button
                type="button"
                className="nisoo-receipt-toggle"
                onClick={() => setExpanded((prev) => ({ ...prev, [item.id]: !isOpen }))}
              >
                {isOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                <Terminal size={14} /> {agent.toUpperCase()} 原生回执
              </button>
              <span className={`nisoo-receipt-badge ${tone}`}>{statusText} · exit {exitCode}</span>
            </div>
            <div className="nisoo-receipt-meta">
              {thread ? <span>线程：{thread.slice(0, 18)}</span> : null}
              {turn ? <span>轮次：{turn.slice(0, 18)}</span> : null}
              {handoffFrom ? <span>接力自：{handoffFrom.slice(0, 16)}</span> : null}
            </div>
            {isOpen && output ? <pre className="nisoo-receipt-pre">{output}</pre> : null}
          </article>
        );
      })}
    </section>
  );
});
