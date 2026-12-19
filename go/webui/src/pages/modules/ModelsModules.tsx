import { normalizeForgivingInput } from '@ai-design-system/effects';
import { UiButton, UiDialog } from '@ai-design-system/react';
import { Check, CheckCircle2, Cpu, Gauge, HardDrive, KeyRound, Pencil, Play, Plus, RefreshCw, Search, Trash2, X } from 'lucide-react';
import { useState } from 'react';
import { Button, Panel, PanelHeading, StatusDot } from '../../components/ui';
import { projectSettings } from '../../lib/settings-contracts';
import { apiRequest, collectionItems, readSettingsRecord, type JsonMap, type ModuleData } from '../../lib/api';
import { PolicyPanel } from './PolicyPanel';
import {
  asRecord,
  CollapsiblePanel,
  EmptyState,
  enabled,
  endpoint,
  filterSuggestions,
  handleSearchEscape,
  itemId,
  MetricRail,
  ModuleShell,
  number,
  RecordRow,
  RecordTable,
  SectionTabs,
  text,
  useSessionState,
  WorkspaceHeader,
  WorkspaceSplit,
  type RenderContext,
} from './shared';

const QUICK_MODEL_PRESETS = [
  { id: 'deepseek', label: 'DeepSeek', apiBase: 'https://api.deepseek.com/v1', model: 'deepseek-chat' },
  { id: 'siliconflow', label: '硅基流动', apiBase: 'https://api.siliconflow.cn/v1', model: 'Qwen/Qwen2.5-72B-Instruct' },
  { id: 'dashscope', label: '通义千问', apiBase: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-plus' },
  { id: 'gemini', label: 'Gemini', apiBase: 'https://generativelanguage.googleapis.com/v1beta', model: 'gemini-3.5-flash' },
  { id: 'openai', label: 'OpenAI', apiBase: 'https://api.openai.com/v1', model: 'gpt-4o-mini' },
  { id: 'openrouter', label: 'OpenRouter', apiBase: 'https://openrouter.ai/api/v1', model: 'openai/gpt-4o-mini' },
  { id: 'ollama', label: '本地 Ollama', apiBase: 'http://127.0.0.1:11434/v1', model: 'qwen2.5:14b' },
  { id: 'custom', label: '自定义中转', apiBase: '', model: 'gpt-4o-mini' },
] as const;

const CREDENTIAL_QUICK_SLOTS = [
  { name: 'ERDAI_MODEL_API_KEY', label: '对话主力 Key' },
  { name: 'FISH_API_KEY', label: 'Fish 语音 Key' },
  { name: 'XAI_API_KEY', label: 'Grok / xAI Key' },
  { name: 'GEMINI_API_KEY', label: 'Gemini Key' },
  { name: 'OPENAI_API_KEY', label: 'OpenAI Key' },
] as const;

export function CredentialPanel({
  credentials,
  serviceTokens = [],
  credentialFileConfigured,
  onReload,
}: {
  credentials: JsonMap[];
  serviceTokens?: JsonMap[];
  credentialFileConfigured: boolean;
  onReload: () => void;
}) {
  const [values, setValues] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState('');
  const [notice, setNotice] = useState('');
  const [customName, setCustomName] = useState('');
  const [customValue, setCustomValue] = useState('');
  const [pendingClear, setPendingClear] = useState<{ name: string; label: string; isServiceToken: boolean } | null>(null);

  const sanitizeSecret = (raw: string) =>
    normalizeForgivingInput(raw, 'text')
      .replace(/[\u200B-\u200D\uFEFF]/g, '')
      .replace(/^Bearer\s+/i, '')
      .trim();

  const saveCredential = async (name: string, value: string, isServiceToken = false) => {
    const cleaned = value === '' ? '' : sanitizeSecret(value);
    if (value !== '' && !cleaned) {
      setNotice('请输入有效的密钥值。');
      return;
    }
    setSaving(name);
    setNotice('');
    try {
      const route = isServiceToken
        ? `/api/v1/system/service-tokens/${encodeURIComponent(name)}`
        : `/api/v1/credentials/${encodeURIComponent(name)}`;
      await apiRequest(route, {
        method: cleaned === '' ? 'DELETE' : 'PUT',
        ...(cleaned === '' ? {} : { body: JSON.stringify({ value: cleaned }) }),
      });
      setValues((current) => ({ ...current, [name]: '' }));
      setNotice(`${name} ${cleaned === '' ? '已清除' : '已保存'}，当前进程立即热生效并持久化至托管凭据文件。`);
      onReload();
    } catch (cause) {
      setNotice(cause instanceof Error ? cause.message : '凭据保存失败');
    } finally {
      setSaving('');
    }
  };

  const addCustomCredential = async (event: React.FormEvent) => {
    event.preventDefault();
    const key = customName.trim().toUpperCase();
    if (!/^[A-Z][A-Z0-9_]{2,95}$/.test(key)) {
      setNotice('凭据名称须为大写字母/数字/下划线组成（如 ERDAI_MY_KEY 或 OPENAI_API_KEY）。');
      return;
    }
    if (!customValue.trim()) {
      setNotice('请输入凭据密钥值。');
      return;
    }
    await saveCredential(key, customValue);
    setCustomName('');
    setCustomValue('');
  };

  const renderRows = (items: JsonMap[], isServiceToken: boolean) => (
    <div className="credential-grid">
      {items.map((credential) => {
        const name = text(credential.name, '');
        const current = values[name] || '';
        const configured = enabled(credential.configured);
        return (
          <form
            className="credential-row"
            key={name}
            onSubmit={(event) => {
              event.preventDefault();
              if (current.trim()) void saveCredential(name, current, isServiceToken);
            }}
          >
            <div className="credential-copy">
              <strong>{text(credential.label, name)}</strong>
              <small>
                {name} · {configured ? '已配置' : '未配置'} · {text(credential.source, '未配置')}
              </small>
            </div>
            <input
              className="credential-input"
              type="password"
              autoComplete="new-password"
              value={current}
              placeholder={configured ? '输入新值覆盖' : '输入密钥'}
              onChange={(event) => setValues((itemsState) => ({ ...itemsState, [name]: event.target.value }))}
              disabled={saving === name}
            />
            <div className="credential-actions">
              <Button
                type="submit"
                variant="primary"
                icon={saving === name ? <RefreshCw className="spin" size={14} /> : <KeyRound size={14} />}
                disabled={!current.trim() || saving === name}
              >
                保存
              </Button>
              {configured && !enabled(credential.required) ? (
                <Button
                  type="button"
                  variant="ghost"
                  icon={<Trash2 size={14} />}
                  disabled={saving === name}
                  onClick={() => setPendingClear({ name, label: text(credential.label, name), isServiceToken })}
                >
                  清除
                </Button>
              ) : null}
            </div>
          </form>
        );
      })}
    </div>
  );

  return (
    <>
    <WorkspaceSplit
      ratio="wide"
      primary={
        <Panel accent="cyan">
          <PanelHeading title="业务与平台凭据" description="默认加密落盘，不回显明文。" />
          {!credentialFileConfigured ? (
            <div className="module-notice module-notice-inline">
              <HardDrive size={15} />
              托管凭据文件将在首次保存后自动创建。
            </div>
          ) : null}
          {notice ? (
            <div className="module-notice module-notice-inline">
              <CheckCircle2 size={15} />
              {notice}
            </div>
          ) : null}
          {renderRows(credentials, false)}
          {!credentials.length ? <EmptyState text="暂无已登记的业务凭据。" /> : null}
        </Panel>
      }
      aside={
        <>
          <Panel accent="cyan">
            <PanelHeading title="快速新增自定义凭据" />
            <div className="credential-quick-chips">
              {CREDENTIAL_QUICK_SLOTS.map((slot) => (
                <button
                  type="button"
                  key={slot.name}
                  className={`quick-preset-chip ${customName === slot.name ? 'is-active' : ''}`}
                  onClick={() => setCustomName(slot.name)}
                >
                  {slot.label}
                </button>
              ))}
            </div>
            <form className="ws-vertical-form" onSubmit={(e) => void addCustomCredential(e)} style={{ marginTop: 10 }}>
              <label>
                <span>凭据名</span>
                <input
                  type="text"
                  value={customName}
                  onChange={(e) => setCustomName(e.target.value)}
                  placeholder="如 ERDAI_MODEL_API_KEY"
                  aria-label="自定义凭据名"
                />
              </label>
              <label>
                <span>密钥值</span>
                <input
                  type="password"
                  autoComplete="new-password"
                  value={customValue}
                  onChange={(e) => setCustomValue(e.target.value)}
                  placeholder="粘贴密钥值（保存即生效）"
                  aria-label="自定义凭据值"
                />
              </label>
              <Button type="submit" variant="primary" icon={<Plus size={14} />} disabled={Boolean(saving)}>
                保存凭据
              </Button>
            </form>
          </Panel>
          {serviceTokens.length ? (
            <Panel accent="amber">
              <PanelHeading title="内部服务令牌" />
              {renderRows(serviceTokens, true)}
            </Panel>
          ) : null}
        </>
      }
    />
    <UiDialog
      open={Boolean(pendingClear)}
      onOpenChange={(open) => { if (!open && !saving) setPendingClear(null); }}
      title={`确认清除凭据「${pendingClear?.label || ''}」`}
      description={`将立即删除托管凭据 ${pendingClear?.name || ''} 并在当前进程热生效，可能中断依赖该凭据的模型或渠道调用。`}
      footer={
        <div className="module-confirm-footer">
          <UiButton size="sm" variant="ghost" disabled={Boolean(saving)} onClick={() => setPendingClear(null)}>取消</UiButton>
          <UiButton
            size="sm"
            variant="danger"
            disabled={Boolean(saving)}
            onClick={() => {
              if (!pendingClear) return;
              const target = pendingClear;
              setPendingClear(null);
              void saveCredential(target.name, '', target.isServiceToken);
            }}
          >
            确认清除
          </UiButton>
        </div>
      }
    />
    </>
  );
}

const MODEL_TABS = new Set(['connections', 'endpoints', 'routing', 'search']);

export function ModelsModule({ data, ctx }: { data: ModuleData; ctx: RenderContext }) {
  const models = collectionItems<JsonMap>(data.models);
  const connections = collectionItems<JsonMap>(data.providerConnections);
  const drivers = collectionItems<JsonMap>(data.providerDrivers);
  const lanes = collectionItems<JsonMap>(data.lanes);
  const control = asRecord(data.control);
  const locks = asRecord(control.locks);
  const integrations = collectionItems<JsonMap>(data.integrations);
  const searchPolicy = asRecord(integrations.find((item) => text(item.id) === 'search_policy')?.config);
  const providerPolicy = asRecord(integrations.find((item) => text(item.id) === 'provider_policy')?.config);
  const health = asRecord(data.health);

  const initialEngines = asRecord(data.localEngines);
  const [liveEngines, setLiveEngines] = useState<JsonMap | null>(null);
  const [probingEngines, setProbingEngines] = useState(false);
  const enginesData = liveEngines || initialEngines;
  const localEngineList = Array.isArray(enginesData.engines) ? (enginesData.engines as JsonMap[]) : [];
  const localSummary = asRecord(enginesData.summary);

  const active = MODEL_TABS.has(ctx.tab)
    ? ctx.tab
    : ctx.tab === 'engines'
      ? 'routing'
      : ctx.tab === 'drivers'
        ? 'search'
        : 'connections';
  const [quickPreset, setQuickPreset] = useState<string>('deepseek');
  const [quickBase, setQuickBase] = useState<string>(QUICK_MODEL_PRESETS[0].apiBase);
  const [quickModel, setQuickModel] = useState<string>(QUICK_MODEL_PRESETS[0].model);
  const [quickKey, setQuickKey] = useState('');
  const [quickBusy, setQuickBusy] = useState<'test' | 'save' | ''>('');
  const [quickStatus, setQuickStatus] = useState<{ ok: boolean; text: string } | null>(null);
  const [endpointFilter, setEndpointFilter] = useSessionState('nisoo:mod-models-q', '');
  const [endpointStateFilter, setEndpointStateFilter] = useState<'all' | 'enabled' | 'disabled'>('all');

  // Routing simulator state
  const [simLane, setSimLane] = useState<string>(text(lanes[0]?.lane, 'chat'));
  const [simBusy, setSimBusy] = useState(false);
  const [simResult, setSimResult] = useState<JsonMap | null>(null);
  const [simError, setSimError] = useState('');

  const endpointFilterNorm = endpointFilter.trim().toLowerCase();
  const filteredModels = models.filter((model) => {
    if (endpointStateFilter === 'enabled' && !enabled(model.enabled)) return false;
    if (endpointStateFilter === 'disabled' && enabled(model.enabled)) return false;
    return (
      !endpointFilterNorm ||
      `${text(model.provider, '')} ${text(model.model, '')} ${itemId(model)} ${text(model.capabilities, '')} ${text(model.executionKind, '')}`
        .toLowerCase()
        .includes(endpointFilterNorm)
    );
  });

  const selectQuickPreset = (id: string) => {
    const preset = QUICK_MODEL_PRESETS.find((item) => item.id === id);
    if (!preset) return;
    setQuickPreset(id);
    if (preset.apiBase) setQuickBase(preset.apiBase);
    setQuickModel(preset.model);
    setQuickStatus(null);
  };

  const runQuickTest = async () => {
    setQuickBusy('test');
    setQuickStatus(null);
    try {
      const res = await apiRequest<{ ok: boolean; message?: string }>('/api/v1/quick-setup/test', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: quickPreset,
          apiBase: quickBase.trim(),
          apiKey: quickKey.trim(),
          model: quickModel.trim(),
        }),
      });
      setQuickStatus({ ok: Boolean(res.ok), text: res.message || (res.ok ? '连通测试通过' : '连接失败') });
    } catch (cause) {
      setQuickStatus({ ok: false, text: cause instanceof Error ? cause.message : '测试失败' });
    } finally {
      setQuickBusy('');
    }
  };

  const runQuickSave = async () => {
    setQuickBusy('save');
    setQuickStatus(null);
    try {
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: quickPreset,
          apiBase: quickBase.trim(),
          apiKey: quickKey.trim(),
          model: quickModel.trim(),
        }),
      });
      setQuickKey('');
      setQuickStatus({ ok: true, text: `已接通并启用 ${quickModel.trim()}` });
      ctx.reload();
    } catch (cause) {
      setQuickStatus({ ok: false, text: cause instanceof Error ? cause.message : '保存失败' });
    } finally {
      setQuickBusy('');
    }
  };

  const toggleModel = async (model: JsonMap) => {
    try {
      const path = endpoint('/api/v1/model-endpoints', itemId(model));
      const current = projectSettings(path, 'PUT', await readSettingsRecord(path));
      await apiRequest(path, {
        method: 'PUT',
        body: JSON.stringify({ ...current, enabled: !enabled(current.enabled) }),
      });
      ctx.notify?.(`端点 ${text(model.model, itemId(model))} 已${enabled(current.enabled) ? '停用' : '启用'}。`);
      ctx.reload();
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '模型端点状态更新失败', true);
    }
  };

  const reprobeLocalEngines = async () => {
    setProbingEngines(true);
    try {
      const fresh = await apiRequest<JsonMap>('/api/v1/system/local-engines');
      setLiveEngines(fresh);
      ctx.notify?.('本地自研引擎探活已刷新。');
    } catch (cause) {
      ctx.notify?.(cause instanceof Error ? cause.message : '本地引擎探活失败', true);
    } finally {
      setProbingEngines(false);
    }
  };

  const runRouteSimulation = async () => {
    setSimBusy(true);
    setSimError('');
    try {
      const res = await apiRequest<JsonMap>('/api/v1/routing/simulate', {
        method: 'POST',
        body: JSON.stringify({ lane: simLane || 'chat' }),
      });
      setSimResult(res);
    } catch (cause) {
      setSimError(cause instanceof Error ? cause.message : '路由模拟失败');
    } finally {
      setSimBusy(false);
    }
  };

  const usage = models.reduce<{ calls: number; tokens: number; cost: number }>(
    (total, model) => {
      const item = asRecord(model.usage);
      return {
        calls: total.calls + Number(item.calls || 0),
        tokens: total.tokens + Number(item.totalTokens || 0),
        cost: total.cost + Number(item.estimatedCost || 0),
      };
    },
    { calls: 0, tokens: 0, cost: 0 },
  );

  const enabledModelsCount = models.filter((item) => enabled(item.enabled)).length;
  const localHealthy = Number(localSummary.healthy || 0);
  const localConfigured = Number(localSummary.configured || 0);

  return (
    <ModuleShell accent="cyan">
      <WorkspaceHeader
        title="模型、引擎与路由"
        badge={
          <span className={`ws-header-badge ${localHealthy > 0 ? 'is-ok' : ''}`}>
            本地引擎 {localHealthy}/{localConfigured || 3} 在线
          </span>
        }
        actions={
          active === 'endpoints' ? (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() => {
                const newModelId = crypto.randomUUID();
                ctx.openEditor(
                  '新增模型端点',
                  {
                    id: newModelId,
                    provider: '',
                    model: '',
                    connectionId: '',
                    enabled: false,
                    capabilities: ['chat'],
                    qualityScore: 0.5,
                    priority: 0,
                    maxContextTokens: 0,
                    executionKind: 'llm',
                    adapterRef: '',
                  },
                  endpoint('/api/v1/model-endpoints', newModelId),
                  'PUT',
                );
              }}
            >
              新增模型端点
            </Button>
          ) : active === 'routing' ? (
            <Button variant="secondary" icon={<RefreshCw size={14} className={probingEngines ? 'spin' : ''} />} disabled={probingEngines} onClick={() => void reprobeLocalEngines()}>
              {probingEngines ? '探活中…' : '重新探活本地引擎'}
            </Button>
          ) : (
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() => {
                const newConnectionId = crypto.randomUUID();
                ctx.openEditor(
                  '新增供应商连接',
                  {
                    id: newConnectionId,
                    provider: '',
                    protocol: 'openai_chat_completion',
                    apiBase: '',
                    pricingUrl: '',
                    credentialRef: 'ERDAI_MODEL_API_KEY',
                    timeoutSeconds: 120,
                    enabled: false,
                  },
                  endpoint('/api/v1/provider-connections', newConnectionId),
                  'PUT',
                );
              }}
            >
              新增供应商连接
            </Button>
          )
        }
      />

      <MetricRail
        items={[
          { label: '供应商连接', value: number(connections.length), note: 'API 通道与协议鉴权' },
          { label: '启用端点', value: `${number(enabledModelsCount)} / ${number(models.length)}`, note: `探针健康 ${text(health.healthy, '0')} 个` },
          { label: '路由模式', value: text(control.mode, 'auto'), note: `已锁定 ${number(Object.keys(locks).length)} 条通道` },
          {
            label: '本地语义边车',
            value: `${number(localHealthy)} / ${number(localConfigured || localEngineList.length)}`,
            tone: localHealthy > 0 ? 'ok' : localConfigured > 0 ? 'warn' : 'idle',
            note: `累计调用 ${number(usage.calls)} 次`,
          },
        ]}
      />

      <SectionTabs
        label="模型与调度模块"
        active={active}
        onChange={ctx.setTab}
        tabs={[
          { id: 'connections', label: '供应商', count: connections.length },
          { id: 'endpoints', label: '端点', count: models.length },
          { id: 'routing', label: '自动调度', count: lanes.length },
          { id: 'search', label: '搜索', count: drivers.length },
        ]}
      />

      {active === 'connections' ? (
        <WorkspaceSplit
          ratio="wide"
          primary={
            <>
              <Panel accent="cyan">
                <PanelHeading title="已登记供应商连接" />
                <div className="module-record-list">
                  {connections.map((connection) => (
                    <RecordRow
                      key={itemId(connection)}
                      item={connection}
                      title={`${text(connection.provider, itemId(connection))} · ${text(connection.protocol)}`}
                      icon="server"
                      detail={`${text(connection.apiBase, '未设置 API Base')} · ${enabled(connection.credentialConfigured) ? '凭据已就绪' : '凭据缺失'}`}
                      meta={[
                        `超时 ${text(connection.timeoutSeconds, '120')} 秒`,
                        text(connection.pricingUrl, '价格源未配置'),
                        `调用 ${text(asRecord(connection.usage).calls, '0')} 次`,
                      ]}
                      actions={
                        <>
                          <Button
                            variant="ghost"
                            icon={<Gauge size={14} />}
                            onClick={async () => {
                              try {
                                const result = await apiRequest<JsonMap>(endpoint('/api/v1/provider-connections', itemId(connection)) + '/test', {
                                  method: 'POST',
                                  body: '{}',
                                });
                                ctx.notify?.(
                                  enabled(result.healthy)
                                    ? `连接正常，延迟 ${text(result.latencyMs, '-')} ms`
                                    : `连接失败：${text(result.statusMessage, '未知错误')}`,
                                  !enabled(result.healthy),
                                );
                                ctx.reload();
                              } catch (cause) {
                                ctx.notify?.(cause instanceof Error ? cause.message : '连接测试失败', true);
                              }
                            }}
                          >
                            测试
                          </Button>
                          <Button
                            variant="ghost"
                            icon={<Pencil size={14} />}
                            onClick={() => ctx.openEditor('编辑供应商连接', connection, endpoint('/api/v1/provider-connections', itemId(connection)))}
                          >
                            编辑
                          </Button>
                          <Button
                            variant="ghost"
                            icon={<Trash2 size={14} />}
                            aria-label={`删除供应商连接 ${text(connection.provider, itemId(connection))}`}
                            onClick={() => ctx.remove(endpoint('/api/v1/provider-connections', itemId(connection)), '确定删除这个供应商连接？')}
                          />
                        </>
                      }
                    />
                  ))}
                  {!connections.length ? <EmptyState text="暂无供应商连接，可在右侧快速接入模型。" /> : null}
                </div>
              </Panel>
              {Object.keys(providerPolicy).length ? (
                <CollapsiblePanel title="默认模型调用兜底策略" summaryMeta="超时重试与上游降级参数">
                  <PolicyPanel
                    title="默认模型调用兜底策略"
                    value={providerPolicy}
                    endpointPath="/api/v1/integrations/provider_policy"
                    accent="cyan"
                    onEdit={ctx.openEditor}
                  />
                </CollapsiblePanel>
              ) : null}
            </>
          }
          aside={
            <Panel accent="cyan">
              <PanelHeading title="快速接入新模型" />
              <div className="quick-model-card">
                <div className="quick-model-presets">
                  {QUICK_MODEL_PRESETS.map((item) => (
                    <button
                      type="button"
                      key={item.id}
                      className={`quick-preset-chip ${quickPreset === item.id ? 'is-active' : ''}`}
                      onClick={() => selectQuickPreset(item.id)}
                    >
                      {item.label}
                    </button>
                  ))}
                </div>
                <div className="ws-vertical-form" style={{ marginTop: 10 }}>
                  <label>
                    <span>接口地址（API Base）</span>
                    <input
                      type="url"
                      value={quickBase}
                      onChange={(e) => setQuickBase(e.target.value)}
                      placeholder="https://api.deepseek.com/v1"
                    />
                  </label>
                  <label>
                    <span>模型名称</span>
                    <input
                      type="text"
                      value={quickModel}
                      onChange={(e) => setQuickModel(e.target.value)}
                      placeholder="deepseek-chat"
                    />
                  </label>
                  <label>
                    <span>API Key</span>
                    <input
                      type="password"
                      autoComplete="new-password"
                      value={quickKey}
                      disabled={quickPreset === 'ollama'}
                      onChange={(e) => setQuickKey(e.target.value)}
                      placeholder={quickPreset === 'ollama' ? '本地 Ollama 免 Key' : '粘贴 API Key（自动保存凭据）'}
                    />
                  </label>
                  <div className="quick-model-actions">
                    <Button variant="secondary" disabled={Boolean(quickBusy)} onClick={() => void runQuickTest()}>
                      {quickBusy === 'test' ? '测试中…' : '连通测试'}
                    </Button>
                    <Button variant="primary" disabled={Boolean(quickBusy)} onClick={() => void runQuickSave()}>
                      {quickBusy === 'save' ? '保存中…' : '一键启用'}
                    </Button>
                  </div>
                </div>
                {quickStatus ? (
                  <div className={`module-notice ${quickStatus.ok ? '' : 'is-error'}`} style={{ marginTop: 10 }}>
                    {quickStatus.text}
                  </div>
                ) : null}
              </div>
            </Panel>
          }
        />
      ) : null}

      {active === 'endpoints' ? (
        <Panel accent="cyan">
          <PanelHeading title="模型端点清单" />
          <div className="sticker-filter-bar" style={{ marginBottom: 10 }}>
            <select
              value={endpointStateFilter}
              onChange={(e) => setEndpointStateFilter(e.target.value as 'all' | 'enabled' | 'disabled')}
              aria-label="按启用状态筛选端点"
            >
              <option value="all">全部端点（{models.length}）</option>
              <option value="enabled">已启用（{enabledModelsCount}）</option>
              <option value="disabled">已停用（{models.length - enabledModelsCount}）</option>
            </select>
            <label className="module-filter-bar" style={{ marginBottom: 0, flex: 1 }}>
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={endpointFilter}
                onChange={(e) => setEndpointFilter(e.target.value)}
                onKeyDown={(e) => handleSearchEscape(e, () => setEndpointFilter(''))}
                placeholder={`筛选 ${models.length} 个模型端点（供应商 / 模型名 / 能力）…`}
                aria-label="筛选模型端点"
              />
            </label>
          </div>
          <div className="module-record-list">
            {filteredModels.map((model) => {
              const modelHealth = asRecord(model.health);
              return (
                <RecordRow
                  key={itemId(model)}
                  item={model}
                  title={`${text(model.provider, 'unknown')} / ${text(model.model, itemId(model))}`}
                  icon="cpu"
                  detail={`${text(model.executionKind, 'llm')} · ${text(model.capabilities, '无能力声明')}`}
                  meta={[
                    `质量 ${text(model.qualityScore, '未设置')}`,
                    `健康 ${text(modelHealth.status, '未检查')}`,
                    `价格 ${text(model.pricingSource, '未配置')}`,
                    `调用 ${text(asRecord(model.usage).calls, '0')}`,
                  ]}
                  actions={
                    <>
                      <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑模型端点', model, endpoint('/api/v1/model-endpoints', itemId(model)))}>
                        编辑
                      </Button>
                      <Button variant="ghost" icon={enabled(model.enabled) ? <X size={14} /> : <Check size={14} />} onClick={() => void toggleModel(model)}>
                        {enabled(model.enabled) ? '停用' : '启用'}
                      </Button>
                      <Button
                        variant="ghost"
                        icon={<Trash2 size={14} />}
                        aria-label={`删除模型端点 ${text(model.model, itemId(model))}`}
                        onClick={() => ctx.remove(endpoint('/api/v1/model-endpoints', itemId(model)), '确定删除这个模型端点？')}
                      />
                    </>
                  }
                />
              );
            })}
            {!filteredModels.length ? (
              <EmptyState
                illustration={models.length ? 'search' : 'empty'}
                text={models.length ? `未匹配到“${endpointFilter}”相关模型端点` : '暂无模型端点'}
                suggestions={filterSuggestions(
                  endpointFilter,
                  models,
                  (m) => `${text(m.provider, '')} ${text(m.model, '')} ${text(m.capabilities, '')}`,
                  (m) => text(m.model, text(m.provider, itemId(m))),
                  (label) => {
                    setEndpointStateFilter('all');
                    setEndpointFilter(label);
                  },
                )}
                onClear={
                  endpointFilter || endpointStateFilter !== 'all'
                    ? () => {
                        setEndpointStateFilter('all');
                        setEndpointFilter('');
                      }
                    : undefined
                }
              />
            ) : null}
          </div>
        </Panel>
      ) : null}

      {active === 'routing' ? (
        <>
          <WorkspaceSplit
            ratio="wide"
            primary={
              <Panel accent="cyan">
                <PanelHeading title="能力通道分工" />
                <div className="module-record-list">
                  {lanes.map((lane) => (
                    <RecordRow
                      key={itemId(lane)}
                      item={lane}
                      title={text(lane.lane, itemId(lane))}
                      icon="route"
                      detail={`必需能力：${text(lane.requiredCapabilities, '无')}`}
                      meta={[`偏好能力 ${text(lane.preferredCapabilities, '无')}`, `锁定端点 ${text(locks[text(lane.lane)], '未锁定')}`]}
                      actions={
                        <Button variant="ghost" icon={<Pencil size={14} />} onClick={() => ctx.openEditor(`编辑路由通道 · ${text(lane.lane)}`, lane, '/api/v1/routing/lanes')}>
                          编辑
                        </Button>
                      }
                    />
                  ))}
                  {!lanes.length ? <EmptyState text="暂无能力通道。" /> : null}
                </div>
              </Panel>
            }
            aside={
              <>
                <Panel accent="cyan">
                  <PanelHeading
                    title="全局路由控制"
                    action={
                      <Button variant="secondary" icon={<Pencil size={14} />} onClick={() => ctx.openEditor('编辑全局路由控制', control, '/api/v1/routing/control')}>
                        编辑控制
                      </Button>
                    }
                  />
                  <div className="policy-preview is-compact">
                    <div>
                      <span>路由模式</span>
                      <strong>{text(control.mode, 'auto')}</strong>
                    </div>
                    <div>
                      <span>锁定场景</span>
                      <strong>{number(Object.keys(locks).length)}</strong>
                    </div>
                    {Object.entries(locks).map(([lane, model]) => (
                      <div key={lane}>
                        <span>{lane}</span>
                        <strong>{text(model)}</strong>
                      </div>
                    ))}
                  </div>
                </Panel>

                <Panel accent="amber">
                  <PanelHeading title="路由模拟验证" />
                  <div className="ws-vertical-form">
                    <label>
                      <span>目标通道</span>
                      <select value={simLane} onChange={(e) => setSimLane(e.target.value)}>
                        {(lanes.length ? lanes.map((l) => text(l.lane, itemId(l))) : ['chat', 'task', 'vision', 'image', 'video', 'embedding']).map((name) => (
                          <option key={name} value={name}>
                            {name}
                          </option>
                        ))}
                      </select>
                    </label>
                    <Button variant="primary" icon={<Play size={14} />} disabled={simBusy} onClick={() => void runRouteSimulation()}>
                      {simBusy ? '模拟中…' : '模拟路由选路'}
                    </Button>
                    {simError ? <p className="module-notice is-error">{simError}</p> : null}
                    {simResult ? (() => {
                      const selectedRec = asRecord(simResult.selected);
                      const selectedEndpoint = asRecord(selectedRec.endpoint);
                      const hitModel = selectedEndpoint.model || selectedRec.model || simResult.endpointId || simResult.selectedEndpointId;
                      const hitProvider = selectedEndpoint.provider || selectedRec.provider || simResult.provider;
                      const hitReason = simResult.explanation || simResult.reason || simResult.routeReason;
                      return (
                        <div className="ws-sim-result">
                          <div className="bento-kv-list">
                            <div className="bento-kv-row">
                              <span>命中端点</span>
                              <strong>{text(hitModel, '未命中')}</strong>
                            </div>
                            <div className="bento-kv-row">
                              <span>供应商</span>
                              <strong>{text(hitProvider, '-')}</strong>
                            </div>
                            <div className="bento-kv-row">
                              <span>选路原因</span>
                              <strong>{text(hitReason, '规则匹配')}</strong>
                            </div>
                          </div>
                        </div>
                      );
                    })() : null}
                  </div>
                </Panel>
              </>
            }
          />

          <Panel accent="cyan">
            <PanelHeading
              title="本地自研语义与质检引擎"
              action={
                <Button variant="secondary" icon={<RefreshCw size={14} className={probingEngines ? 'spin' : ''} />} disabled={probingEngines} onClick={() => void reprobeLocalEngines()}>
                  {probingEngines ? '探活中…' : '重新探活'}
                </Button>
              }
            />
            <div className="ws-engine-grid">
              {localEngineList.map((eng) => {
                const id = text(eng.id, 'engine');
                const healthy = enabled(eng.healthy);
                const configured = enabled(eng.configured);
                const details = asRecord(eng.details);
                const heads = Array.isArray(details.router_heads) ? (details.router_heads as string[]) : [];
                const tone = healthy ? 'ok' : configured ? 'bad' : 'idle';
                return (
                  <article className="ws-engine-card" key={id}>
                    <div className="ws-engine-head">
                      <div>
                        <strong>{text(eng.name, id)}</strong>
                        <small>{text(eng.role, '')}</small>
                      </div>
                      <span className="module-status">
                        <StatusDot tone={tone} />
                        {healthy ? '在线' : configured ? '离线' : '未启用'}
                      </span>
                    </div>
                    <p className="ws-engine-desc">
                      {text(eng.message, '')}
                      {eng.latencyMs ? ` · 延迟 ${number(eng.latencyMs)} ms` : ''}
                    </p>
                    {id === 'patch-sidecar' && Object.keys(details).length > 0 ? (
                      <div className="ws-engine-meta">
                        <span className="ws-tag is-accent">
                          <Cpu size={11} /> 路由 {text(details.router_model, '未知')}
                        </span>
                        <span className={`ws-tag ${details.router_multi_task ? 'is-ok' : ''}`}>
                          {details.router_multi_task ? `4头多任务 (${heads.join('/') || 'emotion/social/memory'})` : '单头路由'}
                        </span>
                        <span className="ws-tag is-accent">守卫 {text(details.guard_model, '未知')}</span>
                        <span className={`ws-tag ${details.guard_context_aware ? 'is-ok' : ''}`}>
                          {details.guard_context_aware ? '双段上下文感知' : '单句守卫'}
                        </span>
                        <span className="ws-tag">重排 {text(details.reranker_model, '未知')}</span>
                      </div>
                    ) : (
                      <div className="ws-engine-meta">
                        {eng.endpoint ? <span className="ws-tag">{text(eng.endpoint)}</span> : null}
                        {details.model ? <span className="ws-tag is-accent">模型 {text(details.model)}</span> : null}
                      </div>
                    )}
                  </article>
                );
              })}
            </div>
            {!localEngineList.length ? <EmptyState text="尚未获取到本地自研引擎状态，可点击右上角重新探活。" /> : null}
          </Panel>
        </>
      ) : null}

      {active === 'search' ? (
        <div style={{ display: 'grid', gap: 14 }}>
          <PolicyPanel
            title="统一联网搜索策略"
            value={searchPolicy}
            endpointPath="/api/v1/integrations/search_policy"
            accent="cyan"
            maxFields={10}
            onEdit={ctx.openEditor}
          />
          <Panel accent="amber">
            <PanelHeading title="内置协议驱动" />
            <RecordTable
              items={drivers}
              columns={[
                { key: 'label', label: '驱动' },
                { key: 'capabilities', label: '能力' },
                { key: 'probePath', label: '探针路径' },
              ]}
              empty="暂无协议驱动。"
            />
          </Panel>
        </div>
      ) : null}
    </ModuleShell>
  );
}
