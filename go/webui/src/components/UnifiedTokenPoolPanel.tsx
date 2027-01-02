import { UiTabs } from '@ai-design-system/react';
import {
  Check,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  GitBranch,
  Layers,
  LoaderCircle,
  Plus,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { apiRequest } from '../lib/api';

export type TokenPoolItem = {
  id: string;
  kind: 'api_key' | 'subscription_cli' | 'native_bot';
  refId: string;
  label: string;
  provider: string;
  model?: string;
  models?: string[];
  keyCount?: number;
  latencyMs?: number;
  apiBase?: string;
  priority: number;
  enabled: boolean;
  ready: boolean;
  costTier: 'subscription' | 'metered' | 'local';
  cooldownUntil?: string;
  lastError?: string;
};

export type RoutingPoolStrategy = 'smart' | 'order' | 'rotate' | 'cheap';

export type RoutingPoolView = {
  id: string;
  name: string;
  description: string;
  strategy: RoutingPoolStrategy;
  memberIds: string[];
  effectiveMembers: string[];
  autoAssigned: boolean;
  autoFailover: boolean;
  cooldownSeconds: number;
  enabled: boolean;
  activeCount: number;
  healthyCount: number;
  coolingCount: number;
  updatedAt?: string;
};

export type TokenPoolSlotOverride = {
  slot: 'chat' | 'worker' | 'fast' | 'sensory';
  label: string;
  orderedIds?: string[];
  inherited: boolean;
};

type TokenPoolSnapshot = {
  items: TokenPoolItem[];
  pools?: RoutingPoolView[];
  slots: TokenPoolSlotOverride[];
  updatedAt: string;
};

type CleanupDisabledResponse = TokenPoolSnapshot & {
  ok?: boolean;
  removedCount?: number;
};

type InlinePresetId =
  | 'anthropic'
  | 'openai'
  | 'gemini'
  | 'xai'
  | 'deepseek'
  | 'openrouter'
  | 'dashscope'
  | 'zhipu'
  | 'custom'
  | 'ollama';

type InlinePresetSpec = {
  id: InlinePresetId;
  label: string;
  apiBase: string;
  model: string;
  placeholder?: string;
  optionalKey?: boolean;
};

const STRATEGY_OPTIONS: Array<{ id: RoutingPoolStrategy; label: string; hint: string }> = [
  { id: 'smart', label: '智能', hint: '综合健康度、低延迟与缓存亲和，遇限流自动切健康席位' },
  { id: 'order', label: '顺序兜底', hint: '按顺序优先 1 号席位，异常时无缝降级至备用' },
  { id: 'rotate', label: '轮询分摊', hint: '多 Key / 多供应商轮转并发分摊压力' },
  { id: 'cheap', label: '省钱优先', hint: '优先本机与官方订阅额度，最后才消耗按量 API' },
];

/** Ordered by overall flagship capability (high -> practical -> local). */
const INLINE_PRESETS: InlinePresetSpec[] = [
  { id: 'anthropic', label: 'Claude', apiBase: 'https://api.anthropic.com/v1', model: 'claude-sonnet-4-6', placeholder: 'sk-ant-...' },
  { id: 'openai', label: 'OpenAI', apiBase: 'https://api.openai.com/v1', model: 'gpt-5.4', placeholder: 'sk-proj-...' },
  { id: 'gemini', label: 'Gemini', apiBase: 'https://generativelanguage.googleapis.com/v1beta', model: 'gemini-2.5-pro', placeholder: 'AIza...' },
  { id: 'xai', label: 'Grok', apiBase: 'https://api.x.ai/v1', model: 'grok-4', placeholder: 'xai-...' },
  { id: 'deepseek', label: 'DeepSeek', apiBase: 'https://api.deepseek.com/v1', model: 'deepseek-reasoner', placeholder: 'sk-...' },
  { id: 'openrouter', label: 'OpenRouter', apiBase: 'https://openrouter.ai/api/v1', model: 'anthropic/claude-sonnet-4-6', placeholder: 'sk-or-...' },
  { id: 'dashscope', label: '通义千问', apiBase: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen3-max', placeholder: 'sk-...' },
  { id: 'zhipu', label: '智谱 GLM', apiBase: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-4.7', placeholder: 'API Key' },
  { id: 'custom', label: '自定义中转', apiBase: 'https://your-relay.example.com/v1', model: 'gpt-5.4', placeholder: 'sk-...' },
  { id: 'ollama', label: 'Ollama 本地', apiBase: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:14b', placeholder: '免密钥', optionalKey: true },
];

const KIND_LABELS: Record<TokenPoolItem['kind'], string> = {
  subscription_cli: '官方订阅',
  api_key: 'API',
  native_bot: '原生 Bot',
};

function formatHost(raw?: string): string {
  if (!raw) return '';
  try {
    return new URL(raw).host;
  } catch {
    return raw;
  }
}

export const UnifiedTokenPoolPanel = memo(function UnifiedTokenPoolPanel({
  view = 'all',
  onOpenQuickSetup,
  onPoolChanged,
  onJumpProviders,
}: {
  view?: 'pools' | 'providers' | 'all';
  onOpenQuickSetup?: () => void;
  onPoolChanged?: () => void;
  onJumpProviders?: () => void;
}) {
  const [items, setItems] = useState<TokenPoolItem[]>([]);
  const [pools, setPools] = useState<RoutingPoolView[]>([]);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);
  const [expandedPoolId, setExpandedPoolId] = useState('');
  const [disabledOpen, setDisabledOpen] = useState(false);
  const [confirmCleanup, setConfirmCleanup] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState('');

  // Per-provider "+ 加模型" mini input
  const [addingModelConnId, setAddingModelConnId] = useState('');
  const [addingModelDraft, setAddingModelDraft] = useState('');

  // Inline "+ 新增供应商" form state
  const [addOpen, setAddOpen] = useState(false);
  const [presetId, setPresetId] = useState<InlinePresetId>('anthropic');
  const [apiBase, setApiBase] = useState(INLINE_PRESETS[0].apiBase);
  const [apiKey, setApiKey] = useState('');
  const [modelName, setModelName] = useState(INLINE_PRESETS[0].model);
  const [showKey, setShowKey] = useState(false);
  const [testingAdd, setTestingAdd] = useState(false);
  const [savingAdd, setSavingAdd] = useState(false);
  const [addStatus, setAddStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  const activePreset = useMemo(
    () => INLINE_PRESETS.find((p) => p.id === presetId) || INLINE_PRESETS[0],
    [presetId],
  );

  const apiProviders = useMemo(() => items.filter((it) => it.kind === 'api_key'), [items]);
  const activeProviders = useMemo(() => apiProviders.filter((it) => it.enabled), [apiProviders]);
  const disabledProviders = useMemo(() => apiProviders.filter((it) => !it.enabled), [apiProviders]);
  const seatCandidates = useMemo(() => items.filter((it) => it.enabled), [items]);
  const itemById = useMemo(() => {
    const map = new Map<string, TokenPoolItem>();
    for (const it of items) map.set(it.id, it);
    return map;
  }, [items]);

  const applySnapshot = useCallback((snap: TokenPoolSnapshot) => {
    setItems(Array.isArray(snap.items) ? snap.items : []);
    setPools(Array.isArray(snap.pools) ? snap.pools : []);
  }, []);

  const loadPool = useCallback(async (signal?: AbortSignal) => {
    try {
      const snap = await apiRequest<TokenPoolSnapshot>('/api/v1/token-pool', { signal });
      if (signal?.aborted) return;
      applySnapshot(snap);
    } catch {
      // keep existing state
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [applySnapshot]);

  useEffect(() => {
    const controller = new AbortController();
    void loadPool(controller.signal);
    return () => controller.abort();
  }, [loadPool]);

  const selectPreset = (spec: InlinePresetSpec) => {
    setPresetId(spec.id);
    setApiBase(spec.apiBase);
    setModelName(spec.model);
    setAddStatus(null);
  };

  const updateRoutingPool = async (
    pool: RoutingPoolView,
    patch: Partial<{ strategy: RoutingPoolStrategy; memberIds: string[]; autoFailover: boolean; enabled: boolean }>,
    msg: string,
  ) => {
    setSaving(true);
    setNotice(null);
    try {
      const snap = await apiRequest<TokenPoolSnapshot>(`/api/v1/token-pool/pools/${encodeURIComponent(pool.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          strategy: patch.strategy ?? pool.strategy,
          memberIds: patch.memberIds ?? pool.memberIds,
          autoFailover: patch.autoFailover ?? pool.autoFailover,
          cooldownSeconds: pool.cooldownSeconds || 60,
          enabled: patch.enabled ?? pool.enabled,
        }),
      });
      applySnapshot(snap);
      setNotice({ tone: 'ok', text: msg });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '更新路由池失败' });
    } finally {
      setSaving(false);
    }
  };

  const togglePoolMember = (pool: RoutingPoolView, seatId: string) => {
    const effective = pool.effectiveMembers ?? [];
    const explicit = pool.memberIds ?? [];
    const current = pool.autoAssigned ? [...effective] : [...explicit];
    const exists = current.includes(seatId);
    const next = exists ? current.filter((id) => id !== seatId) : [...current, seatId];
    void updateRoutingPool(
      pool,
      { memberIds: next },
      next.length === 0 ? `「${pool.name}」已恢复自动纳管` : `已更新「${pool.name}」参与席位（${next.length} 席）`,
    );
  };

  const toggleProviderEnabled = async (item: TokenPoolItem) => {
    const nextEnabled = !item.enabled;
    const updated = items.map((it) => (it.id === item.id ? { ...it, enabled: nextEnabled } : it));
    setSaving(true);
    setNotice(null);
    setConfirmDeleteId('');
    setConfirmCleanup(false);
    try {
      const snap = await apiRequest<TokenPoolSnapshot>('/api/v1/token-pool/order', {
        method: 'PUT',
        body: JSON.stringify({
          items: updated.map((it) => ({
            id: it.id,
            kind: it.kind,
            refId: it.refId,
            label: it.label,
            provider: it.provider,
            model: it.model || '',
            enabled: it.enabled,
          })),
        }),
      });
      applySnapshot(snap);
      setNotice({
        tone: 'ok',
        text: nextEnabled ? `已启用供应商「${item.label}」，自动纳入路由池` : `已停用「${item.label}」（已收纳至底部历史）`,
      });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '切换状态失败' });
      void loadPool();
    } finally {
      setSaving(false);
    }
  };

  const deleteApiProvider = async (item: TokenPoolItem) => {
    if (confirmDeleteId !== item.id) {
      setConfirmDeleteId(item.id);
      return;
    }
    setSaving(true);
    setNotice(null);
    setConfirmDeleteId('');
    try {
      const snap = await apiRequest<TokenPoolSnapshot>(
        `/api/v1/token-pool/items/${encodeURIComponent(item.id)}`,
        { method: 'DELETE' },
      );
      applySnapshot(snap);
      setNotice({ tone: 'ok', text: `已彻底移除供应商「${item.label}」` });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '删除供应商失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleCleanupDisabled = async () => {
    if (disabledProviders.length === 0) return;
    if (!confirmCleanup) {
      setConfirmCleanup(true);
      return;
    }
    setSaving(true);
    setNotice(null);
    setConfirmCleanup(false);
    try {
      const res = await apiRequest<CleanupDisabledResponse>('/api/v1/token-pool/cleanup-disabled', {
        method: 'POST',
        body: JSON.stringify({}),
      });
      applySnapshot(res);
      setNotice({ tone: 'ok', text: `已清理 ${res.removedCount ?? disabledProviders.length} 条停用 API 供应商` });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '批量清理失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleAddModelsToProvider = async (connRefId: string) => {
    const parsed = addingModelDraft
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    if (parsed.length === 0) return;
    setSaving(true);
    setNotice(null);
    try {
      const snap = await apiRequest<TokenPoolSnapshot>(
        `/api/v1/token-pool/providers/${encodeURIComponent(connRefId)}/models`,
        {
          method: 'POST',
          body: JSON.stringify({ models: parsed }),
        },
      );
      applySnapshot(snap);
      setAddingModelConnId('');
      setAddingModelDraft('');
      setNotice({ tone: 'ok', text: `已添加模型：${parsed.join('、')}` });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '添加模型失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleRemoveModelFromProvider = async (connRefId: string, model: string) => {
    setSaving(true);
    setNotice(null);
    try {
      const snap = await apiRequest<TokenPoolSnapshot>(
        `/api/v1/token-pool/providers/${encodeURIComponent(connRefId)}/models/${encodeURIComponent(model)}`,
        { method: 'DELETE' },
      );
      applySnapshot(snap);
      setNotice({ tone: 'ok', text: `已从该供应商移除模型「${model}」` });
      onPoolChanged?.();
    } catch (err) {
      setNotice({ tone: 'err', text: err instanceof Error ? err.message : '移除模型失败' });
    } finally {
      setSaving(false);
    }
  };

  const handleTestAddChannel = async () => {
    const cleanedBase = apiBase.trim();
    const cleanedKey = apiKey.trim();
    const models = modelName.split(/[,，]+/).map((s) => s.trim()).filter(Boolean);
    const firstModel = models[0] || '';
    if (!activePreset.optionalKey && !cleanedKey) {
      setAddStatus({ tone: 'err', text: '请先填写 API Key' });
      return;
    }
    if (!cleanedBase || !firstModel) {
      setAddStatus({ tone: 'err', text: '请填写完整的接口地址与模型名' });
      return;
    }
    setTestingAdd(true);
    setAddStatus(null);
    try {
      const res = await apiRequest<{ ok: boolean; latencyMs?: number; message?: string }>('/api/v1/quick-setup/test', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: presetId,
          apiBase: cleanedBase,
          apiKey: cleanedKey,
          model: firstModel,
        }),
      });
      setAddStatus({
        tone: res.ok ? 'ok' : 'err',
        text: res.message || (res.ok ? `连通正常 · ${firstModel}（${res.latencyMs ?? 0}ms）` : '测通失败，请检查地址与 Key'),
      });
    } catch (err) {
      setAddStatus({ tone: 'err', text: err instanceof Error ? err.message : '测通失败' });
    } finally {
      setTestingAdd(false);
    }
  };

  const handleSaveAddChannel = async (ev: FormEvent) => {
    ev.preventDefault();
    const cleanedBase = apiBase.trim();
    const cleanedKey = apiKey.trim();
    const models = modelName.split(/[,，]+/).map((s) => s.trim()).filter(Boolean);
    const firstModel = models[0] || '';
    if (!activePreset.optionalKey && !cleanedKey) {
      setAddStatus({ tone: 'err', text: '请先填写 API Key' });
      return;
    }
    if (!cleanedBase || !firstModel) {
      setAddStatus({ tone: 'err', text: '请填写完整的接口地址与模型名' });
      return;
    }
    setSavingAdd(true);
    setAddStatus(null);
    try {
      const payload: Record<string, string> = {
        providerPreset: presetId,
        apiBase: cleanedBase,
        model: firstModel,
        replyStylePresetId: 'lively-natural',
      };
      if (cleanedKey) payload.apiKey = cleanedKey;
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      if (models.length > 1) {
        await apiRequest(`/api/v1/token-pool/providers/${encodeURIComponent(`quick-${presetId}`)}/models`, {
          method: 'POST',
          body: JSON.stringify({ models: models.slice(1) }),
        }).catch(() => null);
      }
      setApiKey('');
      setAddOpen(false);
      await loadPool();
      setNotice({ tone: 'ok', text: `已登记供应商「${activePreset.label}」并自动加入路由池` });
      onPoolChanged?.();
    } catch (err) {
      setAddStatus({ tone: 'err', text: err instanceof Error ? err.message : '保存供应商失败' });
    } finally {
      setSavingAdd(false);
    }
  };

  const renderProviderRow = (item: TokenPoolItem) => {
    const cooling = Boolean(item.cooldownUntil && Date.parse(item.cooldownUntil) > Date.now());
    const dotClass = !item.enabled ? 'is-muted' : cooling ? 'is-warn' : item.ready ? 'is-ok' : 'is-warn';
    const host = formatHost(item.apiBase);
    const models = item.models && item.models.length > 0 ? item.models : item.model ? [item.model] : [];
    const isConfirmingDel = confirmDeleteId === item.id;
    const isAddingModel = addingModelConnId === item.refId;

    return (
      <li key={item.id} className={`nisoo-rp-provider-row${!item.enabled ? ' is-disabled' : ''}`}>
        <div className="nisoo-rp-provider-top">
          <span className={`nisoo-status-circle ${dotClass}`} aria-hidden="true" />
          <div className="nisoo-tp-info">
            <div className="nisoo-tp-name-line">
              <strong>{item.label}</strong>
              {host ? <span className="nisoo-tp-sub">{host}</span> : null}
              {item.costTier === 'local' ? <span className="nisoo-pill-badge">本机</span> : null}
              {item.keyCount && item.keyCount > 1 ? (
                <span className="nisoo-pill-badge is-ok tabular-nums">{item.keyCount} 把 Key</span>
              ) : null}
              {cooling ? <span className="nisoo-tp-tier is-warn">限流冷却中</span> : null}
            </div>
          </div>
          <div className="nisoo-tp-ops">
            <button
              type="button"
              className={`nisoo-tp-del-btn${isConfirmingDel ? ' is-confirm' : ''}`}
              disabled={saving}
              onClick={() => void deleteApiProvider(item)}
              onBlur={() => {
                if (isConfirmingDel) setConfirmDeleteId('');
              }}
              title={isConfirmingDel ? '再次点击确认彻底删除该供应商' : '删除此供应商'}
              aria-label={isConfirmingDel ? `确认删除 ${item.label}` : `删除 ${item.label}`}
            >
              {isConfirmingDel ? <span>确认删</span> : <Trash2 size={12.5} />}
            </button>
            <button
              type="button"
              role="switch"
              aria-checked={item.enabled}
              className={`nisoo-tp-toggle${item.enabled ? ' is-on' : ''}`}
              disabled={saving}
              onClick={() => void toggleProviderEnabled(item)}
              aria-label={item.enabled ? `停用 ${item.label}` : `启用 ${item.label}`}
            >
              <span />
            </button>
          </div>
        </div>

        {/* 1 供应商 → 多模型标签条 */}
        {item.enabled ? (
          <div className="nisoo-rp-model-chips" aria-label={`${item.label} 下挂载的模型`}>
            {models.map((m) => (
              <span key={m} className="nisoo-rp-model-chip">
                <span>{m}</span>
                {models.length > 1 ? (
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void handleRemoveModelFromProvider(item.refId, m)}
                    aria-label={`移除模型 ${m}`}
                    title={`移除 ${m}`}
                  >
                    <X size={10} />
                  </button>
                ) : null}
              </span>
            ))}
            {isAddingModel ? (
              <span className="nisoo-rp-add-model-inline">
                <input
                  type="text"
                  autoFocus
                  value={addingModelDraft}
                  onChange={(e) => setAddingModelDraft(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void handleAddModelsToProvider(item.refId);
                    } else if (e.key === 'Escape') {
                      setAddingModelConnId('');
                      setAddingModelDraft('');
                    }
                  }}
                  placeholder="模型名，逗号可填多个"
                />
                <button
                  type="button"
                  disabled={saving || !addingModelDraft.trim()}
                  onClick={() => void handleAddModelsToProvider(item.refId)}
                  aria-label="确认添加模型"
                >
                  <Check size={11} />
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setAddingModelConnId('');
                    setAddingModelDraft('');
                  }}
                  aria-label="取消"
                >
                  <X size={11} />
                </button>
              </span>
            ) : (
              <button
                type="button"
                className="nisoo-rp-add-model-btn"
                onClick={() => {
                  setAddingModelConnId(item.refId);
                  setAddingModelDraft('');
                }}
              >
                <Plus size={10.5} /> 模型
              </button>
            )}
          </div>
        ) : null}
      </li>
    );
  };

  return (
    <div className="nisoo-settings-stack">
      {notice ? (
        <div className={`nisoo-settings-alert ${notice.tone === 'err' ? 'is-err' : 'is-ok'}`} role="status">
          {notice.text}
        </div>
      ) : null}

      {/* Block 1: Magpie 式语义路由池（配一次、自动容灾） */}
      {view !== 'providers' ? (
        <>
          <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <GitBranch size={13.5} aria-hidden="true" /> 路由组
            </span>
            {onJumpProviders && view === 'pools' ? (
              <button type="button" className="nisoo-settings-adv-link" onClick={onJumpProviders}>
                <span>管理供应商</span>
                <ChevronRight size={13} />
              </button>
            ) : null}
          </div>

          {loading ? (
            <div className="nisoo-settings-card">
              <div className="nisoo-tp-empty">正在读取路由池与健康状态…</div>
            </div>
          ) : (
            <section className="nisoo-settings-card nisoo-rp-unified-card" aria-label="语义路由池列表">
              {pools.map((pool, poolIdx) => {
                const expanded = expandedPoolId === pool.id;
                const strategyMeta = STRATEGY_OPTIONS.find((s) => s.id === pool.strategy) || STRATEGY_OPTIONS[0];
                return (
                  <div key={pool.id} className="nisoo-rp-pool-row">
                    {poolIdx > 0 ? <span className="nisoo-settings-divider" /> : null}
                    <div className="nisoo-rp-pool-head">
                      <div style={{ minWidth: 0 }}>
                        <div className="nisoo-tp-name-line">
                          <strong>{pool.name}</strong>
                          <span className={`nisoo-pill-badge${pool.healthyCount > 0 ? ' is-ok' : ''} tabular-nums`}>
                            {pool.autoAssigned ? '自动纳管' : '自定义'} · {pool.healthyCount}/{pool.activeCount} 就绪
                          </span>
                          {pool.coolingCount > 0 ? (
                            <span className="nisoo-tp-tier is-warn tabular-nums">{pool.coolingCount} 冷却中</span>
                          ) : null}
                        </div>
                        <small>{pool.description}</small>
                      </div>

                      <UiTabs
                        className="nisoo-rp-strategy-tabs"
                        variant="segment"
                        size="sm"
                        hidePanels
                        label={`${pool.name}调度策略`}
                        value={pool.strategy}
                        onValueChange={(next) => {
                          const opt = STRATEGY_OPTIONS.find((s) => s.id === next);
                          if (!opt || opt.id === pool.strategy) return;
                          void updateRoutingPool(pool, { strategy: opt.id }, `「${pool.name}」调度策略已切为「${opt.label}」`);
                        }}
                        items={STRATEGY_OPTIONS.map((opt) => ({
                          value: opt.id,
                          label: opt.label,
                          disabled: saving,
                        }))}
                      />
                    </div>

                    <div className="nisoo-rp-pool-subrow">
                      <button
                        type="button"
                        className="nisoo-tp-slots-trigger"
                        aria-expanded={expanded}
                        onClick={() => setExpandedPoolId(expanded ? '' : pool.id)}
                      >
                        {expanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                        <span>
                          {strategyMeta.label} · 席位：
                          {(pool.effectiveMembers ?? []).length > 0
                            ? (pool.effectiveMembers ?? [])
                                .slice(0, 3)
                                .map((id) => itemById.get(id)?.label || id)
                                .join(' → ')
                            : '暂无可用席位'}
                          {(pool.effectiveMembers ?? []).length > 3 ? ` 等 ${(pool.effectiveMembers ?? []).length} 席` : ''}
                        </span>
                      </button>
                      {!pool.autoAssigned ? (
                        <button
                          type="button"
                          className="nisoo-tp-discover-link"
                          disabled={saving}
                          onClick={() =>
                            void updateRoutingPool(pool, { memberIds: [] }, `「${pool.name}」已恢复自动纳管`)
                          }
                        >
                          恢复自动
                        </button>
                      ) : null}
                    </div>

                    {expanded ? (
                      <div className="nisoo-rp-seat-picker">
                        {seatCandidates.length === 0 ? (
                          <span className="nisoo-tp-sub">请先在「供应商」或「官方账号 / 原生 Bot」启用至少一个可用席位。</span>
                        ) : (
                          seatCandidates.map((seat) => {
                            const checked = pool.autoAssigned
                              ? (pool.effectiveMembers ?? []).includes(seat.id)
                              : (pool.memberIds ?? []).includes(seat.id);
                            return (
                              <button
                                key={seat.id}
                                type="button"
                                className={`nisoo-rp-seat-pill${checked ? ' is-selected' : ''}`}
                                disabled={saving}
                                aria-pressed={checked}
                                onClick={() => togglePoolMember(pool, seat.id)}
                              >
                                {checked ? <Check size={11} /> : <Plus size={11} />}
                                <span>{seat.label}</span>
                                <em>{KIND_LABELS[seat.kind]}</em>
                              </button>
                            );
                          })
                        )}
                      </div>
                    ) : null}
                  </div>
                );
              })}
            </section>
          )}
        </>
      ) : null}

      {/* Block 2: 已登记模型供应商（1 供应商 = 多模型 + 多 Key 池） */}
      {view !== 'pools' ? (
        <>
          <div className="nisoo-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Layers size={13.5} aria-hidden="true" /> 供应商（启用 {activeProviders.length}）
            </span>
            <button
              type="button"
              className={addOpen ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
              aria-expanded={addOpen}
              onClick={() => {
                setAddOpen((v) => !v);
                setAddStatus(null);
              }}
            >
              {addOpen ? '收起' : <><Plus size={13} /> 新增供应商</>}
            </button>
          </div>

          <section className="nisoo-settings-card" aria-label="已登记模型供应商">
            {addOpen ? (
              <form className="nisoo-tp-add-form" onSubmit={(ev) => void handleSaveAddChannel(ev)}>
                <div className="nisoo-tp-preset-row" role="group" aria-label="选择模型服务商">
                  {INLINE_PRESETS.map((spec) => (
                    <button
                      key={spec.id}
                      type="button"
                      className={`nisoo-tp-preset-pill${presetId === spec.id ? ' is-active' : ''}`}
                      onClick={() => selectPreset(spec)}
                    >
                      {spec.label}
                    </button>
                  ))}
                </div>

                <div className="nisoo-tp-field-grid">
                  <label className="nisoo-tp-field">
                    <span>接口地址 (URL)</span>
                    <input
                      type="url"
                      value={apiBase}
                      onChange={(e) => setApiBase(e.target.value)}
                      placeholder="https://api.example.com/v1"
                      required
                    />
                  </label>

                  <label className="nisoo-tp-field">
                    <span>挂载模型（逗号分隔可一次填多个）</span>
                    <input
                      type="text"
                      value={modelName}
                      onChange={(e) => setModelName(e.target.value)}
                      placeholder={activePreset.model}
                      required
                    />
                  </label>

                  <label className="nisoo-tp-field is-full">
                    <span>API Key{activePreset.optionalKey ? '（本机服务可留空）' : ''}</span>
                    <div className="nisoo-tp-key-wrap">
                      <input
                        type={showKey ? 'text' : 'password'}
                        autoComplete="new-password"
                        value={apiKey}
                        onChange={(e) => setApiKey(e.target.value)}
                        placeholder={activePreset.placeholder || 'sk-...'}
                      />
                      <button
                        type="button"
                        className="nisoo-tp-key-eye"
                        onClick={() => setShowKey((v) => !v)}
                        aria-label={showKey ? '隐藏密钥' : '显示密钥'}
                      >
                        {showKey ? <EyeOff size={13} /> : <Eye size={13} />}
                      </button>
                    </div>
                  </label>
                </div>

                {addStatus ? (
                  <p className={`nisoo-tp-test-msg is-${addStatus.tone}`} role="status">
                    {addStatus.text}
                  </p>
                ) : null}

                <div className="nisoo-tp-form-actions">
                  {onOpenQuickSetup ? (
                    <button type="button" className="nisoo-tp-discover-link" onClick={onOpenQuickSetup}>
                      <Sparkles size={12} /> 扫描本机网关 / 环境变量
                    </button>
                  ) : <span />}
                  <div className="nisoo-tp-form-btns">
                    <button
                      type="button"
                      className="nisoo-soft-pill-sm"
                      disabled={testingAdd || savingAdd}
                      onClick={() => void handleTestAddChannel()}
                    >
                      {testingAdd ? <LoaderCircle size={12} className="spin" /> : null}
                      <span>{testingAdd ? '测试中…' : '连通测试'}</span>
                    </button>
                    <button type="submit" className="nisoo-primary-pill-sm" disabled={savingAdd || testingAdd}>
                      {savingAdd ? '保存中…' : '保存并入池'}
                    </button>
                  </div>
                </div>
              </form>
            ) : null}

            {loading ? (
              <div className="nisoo-tp-empty">正在读取已登记供应商…</div>
            ) : activeProviders.length === 0 ? (
              <div className="nisoo-tp-empty">
                暂无已启用的 API 供应商。点右上角「新增供应商」登记一次，或在左侧「官方账号」接入订阅额度。
              </div>
            ) : (
              <ul className="nisoo-rp-provider-list" aria-label="已启用的模型供应商列表">
                {activeProviders.map((item) => renderProviderRow(item))}
              </ul>
            )}

            {disabledProviders.length > 0 ? (
              <div className="nisoo-tp-disabled-wrap">
                <div className="nisoo-tp-disabled-head">
                  <button
                    type="button"
                    className="nisoo-tp-slots-trigger"
                    aria-expanded={disabledOpen}
                    onClick={() => setDisabledOpen((v) => !v)}
                  >
                    {disabledOpen ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
                    <span>已停用 / 历史供应商（{disabledProviders.length}）</span>
                  </button>
                  <button
                    type="button"
                    className={`nisoo-tp-cleanup-btn${confirmCleanup ? ' is-confirm' : ''}`}
                    disabled={saving}
                    onClick={() => void handleCleanupDisabled()}
                    onBlur={() => {
                      if (confirmCleanup) setConfirmCleanup(false);
                    }}
                  >
                    <Trash2 size={11.5} />
                    <span>
                      {confirmCleanup ? `再点确认清理（${disabledProviders.length}）` : `清理停用 API（${disabledProviders.length}）`}
                    </span>
                  </button>
                </div>
                {disabledOpen ? (
                  <ul className="nisoo-rp-provider-list is-disabled-list" aria-label="已停用供应商列表">
                    {disabledProviders.map((item) => renderProviderRow(item))}
                  </ul>
                ) : null}
              </div>
            ) : null}
          </section>
        </>
      ) : null}
    </div>
  );
});
