import { createDelayedLoading, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiEmptyState, UiPopconfirm, UiSkeleton } from '@ai-design-system/react';
import { AlertTriangle, CalendarClock, KeyRound, Lock, Plus, Search, ShieldCheck, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest } from '../lib/api';
import { NisooSelect } from './NisooSelect';

export type VaultItem = {
  id: string;
  kind: 'secret' | 'important';
  category: string;
  title: string;
  envKey?: string;
  accountHint?: string;
  hasSecret: boolean;
  maskedPreview?: string;
  note?: string;
  expiresAt?: string;
  remindDays: number;
  daysUntilDue?: number | null;
  expiringSoon: boolean;
  updatedAt: string;
};

const VAULT_CATEGORIES = [
  { id: 'email', label: '私人邮箱' },
  { id: 'map', label: '出行与地图' },
  { id: 'calendar', label: '日历与待办' },
  { id: 'storage', label: '网盘 / NAS' },
  { id: 'smart_home', label: '智能家居' },
  { id: 'document', label: '证件与合同' },
  { id: 'finance', label: '账单与续费' },
  { id: 'connector', label: '其他连接器' },
] as const;

const QUICK_VAULT_PRESETS = [
  { title: '私人邮箱授权码（IMAP/SMTP）', category: 'email', envKey: 'PERSONAL_EMAIL_PASSWORD', kind: 'secret' as const },
  { title: '高德地图 API Key', category: 'map', envKey: 'AMAP_MAPS_API_KEY', kind: 'secret' as const },
  { title: '日历应用专用口令', category: 'calendar', envKey: 'PERSONAL_CALENDAR_PASSWORD', kind: 'secret' as const },
  { title: '护照 / 驾照 / 车险到期', category: 'document', envKey: '', kind: 'important' as const },
];

export function VaultSection({
  onFeedback,
}: {
  onFeedback?: (msg: string, isError?: boolean) => void;
}) {
  const [items, setItems] = useState<VaultItem[]>([]);
  const [expiringSoon, setExpiringSoon] = useState<VaultItem[]>([]);
  const [vaultQuery, setVaultQuery] = useState('');
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading);
    return () => delayed.destroy();
  }, [loading]);

  const [kind, setKind] = useState<'secret' | 'important'>('secret');
  const [category, setCategory] = useState('email');
  const [title, setTitle] = useState('');
  const [envKey, setEnvKey] = useState('');
  const [accountHint, setAccountHint] = useState('');
  const [secretValue, setSecretValue] = useState('');
  const [expiresAt, setExpiresAt] = useState('');
  const [remindDays, setRemindDays] = useState(14);
  const [note, setNote] = useState('');

  const onFeedbackRef = useRef(onFeedback);
  onFeedbackRef.current = onFeedback;

  const loadVault = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const res = await apiRequest<{ items?: VaultItem[]; expiringSoon?: VaultItem[] }>('/api/v1/companion/vault', { signal });
      if (signal?.aborted) return;
      setItems(Array.isArray(res.items) ? res.items : []);
      setExpiringSoon(Array.isArray(res.expiringSoon) ? res.expiringSoon : []);
    } catch (err) {
      if (signal?.aborted || (err instanceof Error && err.name === 'AbortError')) return;
      onFeedbackRef.current?.(err instanceof Error ? err.message : '读取保险柜失败', true);
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const ctrl = new AbortController();
    void loadVault(ctrl.signal);
    return () => ctrl.abort();
  }, [loadVault]);

  const handleSave = async () => {
    if (!title.trim()) {
      onFeedback?.('请先填好条目标题', true);
      return;
    }
    setSaving(true);
    try {
      await apiRequest('/api/v1/companion/vault', {
        method: 'POST',
        body: JSON.stringify({
          kind,
          category,
          title: title.trim(),
          envKey: envKey.trim(),
          accountHint: accountHint.trim(),
          secretValue: secretValue.trim(),
          expiresAt: expiresAt.trim(),
          remindDays,
          note: note.trim(),
        }),
      });
      setTitle('');
      setEnvKey('');
      setAccountHint('');
      setSecretValue('');
      setExpiresAt('');
      setNote('');
      onFeedback?.('已使用 AES-256-GCM 加密锁入服务端保险柜（前端不保存明文）。');
      await loadVault();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '存入保险柜失败', true);
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (item: VaultItem) => {
    try {
      await apiRequest(`/api/v1/companion/vault/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
      onFeedback?.(`已从保险柜移除「${item.title}」`);
      await loadVault();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '删除失败', true);
    }
  };

  const vaultNeedle = vaultQuery.trim().toLowerCase();
  const filteredItems = useMemo(() => {
    if (!vaultNeedle) return items;
    return items.filter((it) =>
      `${it.title} ${it.envKey || ''} ${it.accountHint || ''} ${it.note || ''}`.toLowerCase().includes(vaultNeedle),
    );
  }, [items, vaultNeedle]);

  const zeroVaultSuggestions = useMemo(() => {
    if (!vaultNeedle || filteredItems.length > 0 || !items.length) return [];
    return findZeroResultSuggestions(vaultNeedle, items, {
      limit: 3,
      getText: (it) => `${it.title} ${it.envKey || ''} ${it.accountHint || ''}`,
    });
  }, [items, vaultNeedle, filteredItems.length]);

  return (
    <div className="nisoo-settings-stack">
      <div className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <ShieldCheck size={15} /> 私人保险柜 · 只进不出
            </strong>
            <small>凭据以 AES-256-GCM 加密存入服务端，不进入提示词。</small>
          </div>
        </div>
      </div>

      {expiringSoon.length > 0 ? (
        <div className="nisoo-settings-alert is-err" role="status">
          <AlertTriangle size={14} style={{ marginRight: 6, verticalAlign: -2 }} />
          有 {expiringSoon.length} 项重要到期日临近：
          {expiringSoon.map((x) => `${x.title}（${x.expiresAt}）`).join('、')}
        </div>
      ) : null}

      <div className="nisoo-settings-group-label">快速填入常用项</div>
      <div className="nisoo-vault-quick-chips">
        {QUICK_VAULT_PRESETS.map((preset) => (
          <button
            key={preset.title}
            type="button"
            className="nisoo-soft-btn"
            onClick={() => {
              setKind(preset.kind);
              setCategory(preset.category);
              setTitle(preset.title);
              setEnvKey(preset.envKey);
            }}
          >
            {preset.kind === 'secret' ? <KeyRound size={12} /> : <CalendarClock size={12} />}
            <span>{preset.title}</span>
          </button>
        ))}
      </div>

      <div className="nisoo-settings-group-label">新增到保险柜</div>
      <div className="nisoo-settings-card nisoo-vault-form">
        <div className="nisoo-vault-form-row">
          <div className="nisoo-vault-field">
            <span>类型</span>
            <NisooSelect
              ariaLabel="保险柜条目类型"
              value={kind}
              onChange={(next) => setKind(next as 'secret' | 'important')}
              options={[
                { value: 'secret', label: '加密凭据 / 授权码 / Key' },
                { value: 'important', label: '重要证件 / 账单 / 续费到期日' },
              ]}
            />
          </div>
          <div className="nisoo-vault-field">
            <span>分类</span>
            <NisooSelect
              ariaLabel="保险柜条目分类"
              value={category}
              onChange={setCategory}
              options={VAULT_CATEGORIES.map((c) => ({ value: c.id, label: c.label }))}
            />
          </div>
        </div>

        <label>
          <span>名称</span>
          <input
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="例如：QQ 邮箱授权码、高德 Key、护照到期日…"
          />
        </label>

        {kind === 'secret' ? (
          <>
            <div className="nisoo-vault-form-row">
              <label>
                <span>绑定连接器环境变量名（可选）</span>
                <input
                  type="text"
                  value={envKey}
                  onChange={(e) => setEnvKey(e.target.value.toUpperCase())}
                  placeholder="如 PERSONAL_EMAIL_PASSWORD"
                />
              </label>
              <label>
                <span>账号提示（非敏感）</span>
                <input
                  type="text"
                  value={accountHint}
                  onChange={(e) => setAccountHint(e.target.value)}
                  placeholder="如 myname@qq.com"
                />
              </label>
            </div>
            <label>
              <span>敏感密钥 / 授权码</span>
              <input
                type="password"
                autoComplete="new-password"
                value={secretValue}
                onChange={(e) => setSecretValue(e.target.value)}
                placeholder="输入授权码、Token 或 API Key…"
              />
            </label>
          </>
        ) : null}

        <div className="nisoo-vault-form-row">
          <label>
            <span>到期 / 续费日期（可选）</span>
            <input type="date" value={expiresAt} onChange={(e) => setExpiresAt(e.target.value)} />
          </label>
          <label>
            <span>提前提醒天数</span>
            <input
              type="number"
              min={1}
              max={180}
              value={remindDays}
              onChange={(e) => setRemindDays(Math.max(1, Number(e.target.value) || 7))}
            />
          </label>
        </div>

        <label>
          <span>备注（可选，勿填明文密码）</span>
          <input
            type="text"
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder="例如：仅允许只读摘要，发件必须人工批准"
          />
        </label>

        <div style={{ display: 'flex', justifyContent: 'flex-end' }}>
          <button
            type="button"
            className="nisoo-primary-pill-sm"
            disabled={saving || !title.trim()}
            onClick={() => void handleSave()}
          >
            <Plus size={14} /> {saving ? '加密锁入中…' : '锁入保险柜'}
          </button>
        </div>
      </div>

      <div className="nisoo-settings-group-label" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
        <span>保险柜清单 ({items.length})</span>
        {items.length > 3 ? (
          <label className="module-filter-bar" style={{ maxWidth: 220, margin: 0 }}>
            <Search size={12} aria-hidden="true" />
            <input
              type="search"
              value={vaultQuery}
              onChange={(e) => setVaultQuery(e.target.value)}
              onKeyDown={(e) => {
                if (!e.nativeEvent.isComposing && e.key === 'Escape' && vaultQuery) {
                  e.stopPropagation();
                  setVaultQuery('');
                }
              }}
              placeholder="搜索凭据或到期日…"
              aria-label="搜索保险柜"
            />
          </label>
        ) : null}
      </div>
      <div className="nisoo-settings-card">
        {showSkeleton && !items.length ? (
          <UiSkeleton lines={3} />
        ) : filteredItems.length === 0 && !loading ? (
          items.length ? (
            <UiEmptyState illustration="search" title={`未找到「${vaultQuery}」`} description="试试相近名称或清空筛选。">
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                {zeroVaultSuggestions.map((s) => (
                  <button key={s.id} type="button" className="nisoo-soft-pill-sm" onClick={() => setVaultQuery(s.title)}>
                    {s.title}
                  </button>
                ))}
                <button type="button" className="nisoo-primary-pill-sm" onClick={() => setVaultQuery('')}>
                  清空筛选
                </button>
              </div>
            </UiEmptyState>
          ) : (
            <UiEmptyState illustration="locked" title="保险柜还是空的" description="先在上方锁入邮箱授权码或重要到期日。" />
          )
        ) : (
          filteredItems.map((item) => (
            <div key={item.id} className="nisoo-settings-list-row">
              <div style={{ minWidth: 0 }}>
                <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
                  {item.kind === 'secret' ? <Lock size={13} /> : <CalendarClock size={13} />}
                  <span>{item.title}</span>
                  {item.envKey ? <code className="nisoo-vault-env-tag">{item.envKey}</code> : null}
                </strong>
                <small>
                  {item.hasSecret ? `已加密锁存 (${item.maskedPreview || '••••'})` : '重要档案'}
                  {item.accountHint ? ` · ${item.accountHint}` : ''}
                  {item.expiresAt
                    ? ` · 到期 ${item.expiresAt}${typeof item.daysUntilDue === 'number' ? `（剩余 ${item.daysUntilDue} 天）` : ''}`
                    : ''}
                  {item.note ? ` · ${item.note}` : ''}
                </small>
              </div>
              <UiPopconfirm
                tone="danger"
                title={`永久删除「${item.title}」？`}
                description={item.hasSecret ? '删除后不可恢复，需重新填写密钥。' : '删除后不可恢复。'}
                confirmLabel="永久删除"
                cancelLabel="取消"
                onConfirm={() => void handleDelete(item)}
                trigger={
                  <button
                    type="button"
                    className="nisoo-icon-circle-sm"
                    title="移出保险柜"
                    aria-label={`删除 ${item.title}`}
                  >
                    <Trash2 size={14} />
                  </button>
                }
              />
            </div>
          ))
        )}
      </div>
    </div>
  );
}
