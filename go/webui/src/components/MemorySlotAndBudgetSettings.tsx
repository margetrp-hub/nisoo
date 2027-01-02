import { useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';
import { NisooSelect } from './NisooSelect';

type SlotView = {
  slot: string;
  default: { connection: string; model: string; revision: number };
  persona: { connection: string; model: string; revision: number };
  effective: { connection: string; model: string; revision: number };
  source: string;
  ready: boolean;
};

type BudgetPolicy = {
  scopeType: string;
  scopeId: string;
  hardLimitUsd: number;
  warnRatio: number;
  maxTurnTokens: number;
  enabled: boolean;
  spentMonthUsd: number;
  exceeded: boolean;
  warning: boolean;
};

type ConnectionItem = { id: string; provider: string; enabled: boolean };

export function MemorySlotAndBudgetSettings({ personaId }: { personaId: string }) {
  const [slotOpened, setSlotOpened] = useState(false);
  const [budgetOpened, setBudgetOpened] = useState(false);
  const [slotView, setSlotView] = useState<SlotView | null>(null);
  const [connections, setConnections] = useState<ConnectionItem[]>([]);
  const [conn, setConn] = useState('');
  const [model, setModel] = useState('');
  const [budget, setBudget] = useState<BudgetPolicy | null>(null);
  const [limitUsd, setLimitUsd] = useState('0');
  const [budgetEnabled, setBudgetEnabled] = useState(false);
  const [notice, setNotice] = useState('');

  useEffect(() => {
    if (!slotOpened) return;
    const ctrl = new AbortController();
    void Promise.all([
      apiRequest<SlotView>(`/api/v1/models/memory-route${personaId ? `?personaId=${encodeURIComponent(personaId)}` : ''}`, { signal: ctrl.signal }).catch(() => null),
      apiRequest<{ items: ConnectionItem[] }>('/api/v1/provider-connections', { signal: ctrl.signal }).catch(() => ({ items: [] })),
    ]).then(([sv, conns]) => {
      if (ctrl.signal.aborted) return;
      if (sv) {
        setSlotView(sv);
        setConn(sv.default?.connection || '');
        setModel(sv.default?.model || '');
      }
      setConnections((conns?.items || []).filter((c) => c.enabled));
    });
    return () => ctrl.abort();
  }, [slotOpened, personaId]);

  useEffect(() => {
    if (!budgetOpened) return;
    const ctrl = new AbortController();
    void apiRequest<BudgetPolicy>('/api/v1/usage/budget', { signal: ctrl.signal })
      .catch(() => null)
      .then((b) => {
        if (ctrl.signal.aborted || !b) return;
        setBudget(b);
        setLimitUsd(String(b.hardLimitUsd || 0));
        setBudgetEnabled(Boolean(b.enabled));
      });
    return () => ctrl.abort();
  }, [budgetOpened]);

  async function saveMemorySlot() {
    if (!slotView) return;
    setNotice('');
    try {
      const updated = await apiRequest<SlotView>('/api/v1/models/memory-route', {
        method: 'PUT',
        body: JSON.stringify({
          connection: conn,
          model: conn ? model.trim() : '',
          revision: slotView.default?.revision || 0,
        }),
      });
      setSlotView(updated);
      setNotice('记忆提炼模型槽位已保存');
    } catch (err) {
      setNotice(err instanceof Error ? err.message : '保存失败');
    }
  }

  async function saveBudget() {
    setNotice('');
    try {
      const updated = await apiRequest<BudgetPolicy>('/api/v1/usage/budget', {
        method: 'PUT',
        body: JSON.stringify({
          hardLimitUsd: Math.max(0, Number(limitUsd) || 0),
          warnRatio: 0.8,
          maxTurnTokens: budget?.maxTurnTokens || 0,
          enabled: budgetEnabled,
        }),
      });
      setBudget(updated);
      setNotice('月度预算硬上限已保存');
    } catch (err) {
      setNotice(err instanceof Error ? err.message : '保存预算失败');
    }
  }

  return (
    <div className="nisoo-slot-budget-wrap">
      {notice ? <p className="nisoo-notice-bar" role="status">{notice}</p> : null}

      <details
        className="nisoo-settings-card nisoo-settings-details"
        onToggle={(e) => {
          if (e.currentTarget.open && !slotOpened) setSlotOpened(true);
        }}
      >
        <summary>
          <strong>记忆提炼模型槽位</strong>
          <small>
            {!slotView
              ? '展开配置'
              : slotView.source === 'inherited_chat'
                ? '继承默认对话模型'
                : `${slotView.effective?.connection || ''} · ${slotView.effective?.model || ''}`}
          </small>
        </summary>
        <div className="nisoo-settings-details-body">
          <div className="nisoo-field">
            <span>提炼连接（留空即继承主对话模型）</span>
            <NisooSelect
              ariaLabel="提炼连接"
              value={conn}
              onChange={setConn}
              options={[
                { value: '', label: '继承默认对话模型' },
                ...connections.map((c) => ({ value: c.id, label: `${c.provider} (${c.id})` })),
              ]}
            />
          </div>
          {conn ? (
            <label className="nisoo-field">
              <span>提炼模型名称</span>
              <input value={model} placeholder="例如 gpt-4.1-mini" onChange={(e) => setModel(e.target.value)} />
            </label>
          ) : null}
          <button type="button" className="nisoo-primary-pill-sm" onClick={() => void saveMemorySlot()}>
            保存记忆模型槽位
          </button>
        </div>
      </details>

      <details
        className="nisoo-settings-card nisoo-settings-details"
        onToggle={(e) => {
          if (e.currentTarget.open && !budgetOpened) setBudgetOpened(true);
        }}
      >
        <summary>
          <strong>月度预算上限与费用护栏</strong>
          <small>
            {budget
              ? `本月已计费 $${Number(budget.spentMonthUsd || 0).toFixed(4)}${budget.exceeded ? ' · 已达上限' : ''}`
              : '展开查看与设置'}
          </small>
        </summary>
        <div className="nisoo-settings-details-body">
          <label className="nisoo-settings-card-row is-clickable">
            <span>超限时阻断新付费外部调用</span>
            <input type="checkbox" checked={budgetEnabled} onChange={(e) => setBudgetEnabled(e.target.checked)} />
          </label>
          <label className="nisoo-field">
            <span>月度硬上限（USD，0 表示不限）</span>
            <input type="number" min="0" step="0.5" value={limitUsd} onChange={(e) => setLimitUsd(e.target.value)} />
          </label>
          <button type="button" className="nisoo-primary-pill-sm" onClick={() => void saveBudget()}>
            保存预算策略
          </button>
        </div>
      </details>
    </div>
  );
}
