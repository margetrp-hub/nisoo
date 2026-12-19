import { ArrowLeft } from 'lucide-react';
import { useState } from 'react';
import { apiRequest } from '../lib/api';

type LegacyAccount = { id: string; balance: number; users: string; identityCount: number };

export function PointsPage({ embedded = false }: { refreshKey?: number; embedded?: boolean }) {
  const [legacyAccounts, setLegacyAccounts] = useState<LegacyAccount[]>([]);
  const [checked, setChecked] = useState(false);
  const [loading, setLoading] = useState(false);
  const [note, setNote] = useState('');

  async function loadLegacyArchive() {
    if (loading) return;
    setLoading(true);
    setNote('');
    try {
      const res = await apiRequest<{ items: LegacyAccount[] }>('/api/v1/points/accounts?limit=20&offset=0');
      const items = res.items || [];
      setLegacyAccounts(items);
      if (items.length === 0) setNote('当前实例未保留历史积分记录。');
    } catch {
      setLegacyAccounts([]);
      setNote('当前实例未启用旧积分账本服务，历史数据已全部迁移至模型与用量。');
    } finally {
      setChecked(true);
      setLoading(false);
    }
  }

  return (
    <section className={`nisoo-points-retired${embedded ? ' is-embedded' : ''}`} aria-label="积分功能停用说明">
      <h2>积分功能已停用</h2>
      <p className="nisoo-muted-note">
        Nisoo 已全面停用积分换算、签到领积分与兑换流程。套餐剩余量、Token 用量与实际费用按原单位在「模型与用量」如实展示，历史账本仅作只读保留待核对。
      </p>
      <div className="nisoo-receipt-actions">
        <a href="/control" className="muse-goal-btn-ghost">
          返回控制台总览
        </a>
        <a href="/chat" className="muse-goal-btn-primary">
          <ArrowLeft size={14} /> 返回对话工作台
        </a>
      </div>
      <details className="nisoo-settings-details">
        <summary>
          <strong>历史积分账本（按需只读核对）</strong>
        </summary>
        <div className="nisoo-settings-details-body">
          <button type="button" className="muse-goal-btn-ghost" disabled={loading} onClick={() => void loadLegacyArchive()}>
            {loading ? '正在查询…' : checked ? '重新核对历史记录' : '按需查询只读历史记录'}
          </button>
          {note ? <p className="nisoo-muted-note">{note}</p> : null}
          {legacyAccounts.length > 0 ? (
            <div className="nisoo-grant-list">
              {legacyAccounts.map((acc) => (
                <div key={acc.id} className="nisoo-grant-row">
                  <span>账户 {acc.id.slice(-10)} ({acc.users || '历史记录'})</span>
                  <strong>历史余额：{acc.balance}</strong>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      </details>
    </section>
  );
}
