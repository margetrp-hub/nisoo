import { createDelayedLoading, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiEmptyState, UiSkeleton, useToast } from '@ai-design-system/react';
import { Blocks, Check, Download, Globe, KeyRound, Plus, RefreshCw, Search, Shield, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { pushUndoableToast } from './ui';
import { apiRequest, collectionItems } from '../lib/api';
import { NisooSelect } from './NisooSelect';

type PresetItem = {
  id: string;
  name: string;
  category: string;
  description: string;
  transport: string;
  endpoint?: string;
  command?: string;
  toolPrefix?: string;
  secretRef?: string;
  approvalMode?: string;
  installHint?: string;
  installed?: boolean;
};

type McpServer = {
  id: string;
  name?: string;
  transport?: string;
  endpoint?: string;
  command?: string;
  secretRef?: string;
  approvalMode?: string;
  enabled?: boolean;
};

type SkillItem = {
  id: string;
  name?: string;
  description?: string;
  enabled?: boolean;
  activationMode?: string;
};

export function ConnectorsSection({
  sectionMode = 'all',
  onJumpVault,
  onFeedback,
}: {
  sectionMode?: 'all' | 'mcp' | 'skills';
  onJumpVault: () => void;
  onFeedback?: (msg: string, isError?: boolean) => void;
}) {
  const toast = useToast();
  const [presets, setPresets] = useState<PresetItem[]>([]);
  const [servers, setServers] = useState<McpServer[]>([]);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [presetQuery, setPresetQuery] = useState('');
  const [showTechPresets, setShowTechPresets] = useState(false);
  const [showCustomForm, setShowCustomForm] = useState(false);
  const [installingId, setInstallingId] = useState('');
  const pendingDeletesRef = useRef<Map<string, { commitNow: () => void }>>(new Map());

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading);
    return () => delayed.destroy();
  }, [loading]);

  useEffect(() => {
    return () => {
      const map = pendingDeletesRef.current;
      if (!map.size) return;
      const entries = Array.from(map.values());
      map.clear();
      for (const entry of entries) entry.commitNow();
    };
  }, []);

  // 自定义连接器表单
  const [customName, setCustomName] = useState('');
  const [customTransport, setCustomTransport] = useState<'http' | 'stdio'>('http');
  const [customEndpoint, setCustomEndpoint] = useState('');
  const [customCommand, setCustomCommand] = useState('npx');
  const [customArgs, setCustomArgs] = useState('');
  const [customPrefix, setCustomPrefix] = useState('');
  const [customSecretRef, setCustomSecretRef] = useState('');
  const [customApproval, setCustomApproval] = useState<'auto' | 'confirm' | 'admin_only'>('confirm');
  const [creating, setCreating] = useState(false);

  // SKILL 快捷导入
  const [skillUrl, setSkillUrl] = useState('');
  const [importingSkill, setImportingSkill] = useState(false);

  const loadAll = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    try {
      const [pr, sr, sk] = await Promise.all([
        apiRequest<unknown>('/api/v1/mcp/presets', { signal }).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/mcp/servers', { signal }).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/skills', { signal }).catch(() => ({ items: [] })),
      ]);
      if (signal?.aborted) return;
      setPresets(collectionItems<PresetItem>(pr));
      setServers(collectionItems<McpServer>(sr));
      setSkills(collectionItems<SkillItem>(sk));
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void loadAll(controller.signal);
    return () => controller.abort();
  }, [loadAll]);

  const handleInstallPreset = async (preset: PresetItem) => {
    setInstallingId(preset.id);
    try {
      await apiRequest('/api/v1/mcp/presets/install', {
        method: 'POST',
        body: JSON.stringify({
          presetId: preset.id,
          enable: true,
        }),
      });
      onFeedback?.(
        preset.secretRef
          ? `已安装「${preset.name}」，请确认已在「保险柜」锁入 ${preset.secretRef}。`
          : `已安装并启用「${preset.name}」。`,
      );
      await loadAll();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '安装连接器失败', true);
    } finally {
      setInstallingId('');
    }
  };

  const handleCreateCustom = async () => {
    if (!customName.trim()) {
      onFeedback?.('请填写连接器名称', true);
      return;
    }
    if (customTransport === 'http' && !customEndpoint.trim()) {
      onFeedback?.('HTTP 连接器需填写 MCP 端点地址', true);
      return;
    }
    setCreating(true);
    try {
      const id = `custom-${Date.now()}`;
      const argsList = customArgs
        .split(/\s+/)
        .map((s) => s.trim())
        .filter(Boolean);
      await apiRequest('/api/v1/mcp/servers', {
        method: 'POST',
        body: JSON.stringify({
          id,
          name: customName.trim(),
          transport: customTransport,
          endpoint: customTransport === 'http' ? customEndpoint.trim() : '',
          command: customTransport === 'stdio' ? customCommand.trim() : '',
          args: customTransport === 'stdio' ? argsList : [],
          toolPrefix: customPrefix.trim(),
          secretRef: customSecretRef.trim().toUpperCase(),
          approvalMode: customApproval,
          allowedAuthorities: ['admin'],
          enabled: true,
        }),
      });
      setCustomName('');
      setCustomEndpoint('');
      setCustomArgs('');
      setCustomPrefix('');
      setCustomSecretRef('');
      setShowCustomForm(false);
      onFeedback?.('自定义 MCP 连接器已添加。');
      await loadAll();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '添加自定义连接器失败', true);
    } finally {
      setCreating(false);
    }
  };

  const handleToggleServer = async (srv: McpServer) => {
    const nextEnabled = srv.enabled === false;
    setServers((prev) => prev.map((s) => (s.id === srv.id ? { ...s, enabled: nextEnabled } : s)));
    try {
      await apiRequest(`/api/v1/mcp/servers/${encodeURIComponent(srv.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ ...srv, enabled: nextEnabled }),
      });
      onFeedback?.(`连接器「${srv.name || srv.id}」已${nextEnabled ? '开启' : '暂停'}`);
    } catch (err) {
      setServers((prev) => prev.map((s) => (s.id === srv.id ? { ...s, enabled: !nextEnabled } : s)));
      onFeedback?.(err instanceof Error ? err.message : '更新连接器状态失败', true);
    }
  };

  const handleDeleteServer = (srv: McpServer) => {
    const prevIndex = servers.findIndex((s) => s.id === srv.id);
    if (prevIndex < 0) return;
    setServers((prev) => prev.filter((s) => s.id !== srv.id));

    const restore = () => {
      setServers((prev) => {
        if (prev.some((s) => s.id === srv.id)) return prev;
        const restored = [...prev];
        restored.splice(Math.min(prevIndex, restored.length), 0, srv);
        return restored;
      });
    };

    const handle = pushUndoableToast(toast, {
      title: '已移除连接器',
      description: srv.name || srv.id,
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        pendingDeletesRef.current.delete(srv.id);
        restore();
      },
      onCommit: async () => {
        pendingDeletesRef.current.delete(srv.id);
        await apiRequest(`/api/v1/mcp/servers/${encodeURIComponent(srv.id)}`, { method: 'DELETE' });
      },
      onCommitError: (err) => {
        restore();
        onFeedback?.(err instanceof Error ? err.message : '移除连接器失败', true);
      },
    });

    pendingDeletesRef.current.set(srv.id, {
      commitNow: () => {
        handle.cancel();
        void apiRequest(`/api/v1/mcp/servers/${encodeURIComponent(srv.id)}`, { method: 'DELETE' }).catch(() => {});
      },
    });
  };

  const handleImportSkill = async () => {
    const url = skillUrl.trim();
    if (!url) return;
    setImportingSkill(true);
    try {
      await apiRequest('/api/v1/skills/import', {
        method: 'POST',
        body: JSON.stringify({ url, activate: true }),
      });
      setSkillUrl('');
      onFeedback?.('已导入并启用新技能。');
      await loadAll();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '导入技能失败', true);
    } finally {
      setImportingSkill(false);
    }
  };

  const presetNeedle = presetQuery.trim().toLowerCase();
  const filteredPersonalPresets = useMemo(() => {
    const base = presets.filter((p) => p.category === 'personal');
    if (!presetNeedle) return base;
    return base.filter((p) => `${p.name} ${p.description} ${p.secretRef || ''}`.toLowerCase().includes(presetNeedle));
  }, [presets, presetNeedle]);
  const techPresets = useMemo(() => presets.filter((p) => p.category !== 'personal'), [presets]);
  const zeroPresetSuggestions = useMemo(() => {
    if (!presetNeedle || filteredPersonalPresets.length > 0) return [];
    return findZeroResultSuggestions(presetNeedle, presets, {
      limit: 3,
      getText: (p) => `${p.name} ${p.description}`,
    });
  }, [presets, presetNeedle, filteredPersonalPresets.length]);

  const showMcp = sectionMode === 'all' || sectionMode === 'mcp';
  const showSkills = sectionMode === 'all' || sectionMode === 'skills';

  return (
    <div className="nisoo-settings-stack">
      {showMcp ? (
        <>
      <div className="nisoo-settings-card">
        <div className="nisoo-settings-card-row">
          <div>
            <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Blocks size={15} /> MCP 工具连接器
            </strong>
            <small>一键接入常用服务或自定义 MCP；凭据统一存入保险柜。</small>
          </div>
          <div className="nisoo-inline-btn-pair">
            <button type="button" className="nisoo-soft-pill-sm" onClick={onJumpVault}>
              <KeyRound size={12} /> 保险柜
            </button>
            <button
              type="button"
              className="nisoo-primary-pill-sm"
              onClick={() => setShowCustomForm((v) => !v)}
            >
              <Plus size={13} /> {showCustomForm ? '收起表单' : '自定义连接器'}
            </button>
          </div>
        </div>
      </div>

      {showCustomForm ? (
        <div className="nisoo-settings-card nisoo-vault-form">
          <strong style={{ fontSize: 13 }}>新增自定义 MCP 连接器</strong>
          <div className="nisoo-vault-form-row">
            <label>
              <span>连接器名称</span>
              <input
                type="text"
                value={customName}
                onChange={(e) => setCustomName(e.target.value)}
                placeholder="例如：我的自建邮箱 / 家庭 NAS"
              />
            </label>
            <div className="nisoo-vault-field">
              <span>传输方式</span>
              <NisooSelect
                ariaLabel="传输方式"
                value={customTransport}
                onChange={(next) => setCustomTransport(next as 'http' | 'stdio')}
                options={[
                  { value: 'http', label: '远程 HTTP / Streamable MCP' },
                  { value: 'stdio', label: '本机 / 云端容器 stdio 命令' },
                ]}
              />
            </div>
          </div>

          {customTransport === 'http' ? (
            <label>
              <span>MCP 服务端点 URL</span>
              <input
                type="url"
                value={customEndpoint}
                onChange={(e) => setCustomEndpoint(e.target.value)}
                placeholder="https://your-mcp.example.com/mcp"
              />
            </label>
          ) : (
            <div className="nisoo-vault-form-row">
              <label>
                <span>命令</span>
                <input type="text" value={customCommand} onChange={(e) => setCustomCommand(e.target.value)} placeholder="npx / uvx" />
              </label>
              <label>
                <span>参数（空格分隔）</span>
                <input type="text" value={customArgs} onChange={(e) => setCustomArgs(e.target.value)} placeholder="-y your-mcp-package" />
              </label>
            </div>
          )}

          <div className="nisoo-vault-form-row">
            <label>
              <span>绑定保险柜凭据变量（可选）</span>
              <input
                type="text"
                value={customSecretRef}
                onChange={(e) => setCustomSecretRef(e.target.value.toUpperCase())}
                placeholder="如 PERSONAL_EMAIL_PASSWORD"
              />
            </label>
            <div className="nisoo-vault-field">
              <span>执行安全等级</span>
              <NisooSelect
                ariaLabel="执行安全等级"
                value={customApproval}
                onChange={(next) => setCustomApproval(next as 'auto' | 'confirm' | 'admin_only')}
                options={[
                  { value: 'confirm', label: '外发/改动需弹审批卡确认（推荐）' },
                  { value: 'auto', label: '自动执行（适合只读查询）' },
                  { value: 'admin_only', label: '仅管理员手动触发' },
                ]}
              />
            </div>
          </div>

          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
            <input
              type="text"
              value={customPrefix}
              onChange={(e) => setCustomPrefix(e.target.value)}
              placeholder="工具前缀（可选，如 mail_）"
              style={{ maxWidth: 180 }}
            />
            <button type="button" className="nisoo-primary-pill-sm" disabled={creating} onClick={() => void handleCreateCustom()}>
              <Plus size={13} /> {creating ? '保存中…' : '保存并启用'}
            </button>
          </div>
        </div>
      ) : null}

      <div className="nisoo-settings-group-label" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
        <span>精选私人生活模板 ({filteredPersonalPresets.length})</span>
        {presets.length > 4 ? (
          <label className="module-filter-bar" style={{ maxWidth: 220, margin: 0 }}>
            <Search size={12} aria-hidden="true" />
            <input
              type="search"
              value={presetQuery}
              onChange={(e) => setPresetQuery(e.target.value)}
              onKeyDown={(e) => {
                if (!e.nativeEvent.isComposing && e.key === 'Escape' && presetQuery) {
                  e.stopPropagation();
                  setPresetQuery('');
                }
              }}
              placeholder="筛选连接器模板…"
              aria-label="筛选连接器模板"
            />
          </label>
        ) : null}
      </div>
      <div className="nisoo-settings-card">
        {showSkeleton && !presets.length ? (
          <UiSkeleton lines={3} />
        ) : filteredPersonalPresets.length === 0 && !loading ? (
          <UiEmptyState
            illustration={presetNeedle ? 'search' : 'empty'}
            title={presetNeedle ? `未找到「${presetQuery}」` : '暂无可用连接器模板'}
            description={presetNeedle ? '试试相近服务名或清空筛选。' : '可通过上方「自定义连接器」添加。'}
          >
            {presetNeedle ? (
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                {zeroPresetSuggestions.map((s) => (
                  <button key={s.id} type="button" className="nisoo-soft-pill-sm" onClick={() => setPresetQuery(s.name)}>
                    {s.name}
                  </button>
                ))}
                <button type="button" className="nisoo-primary-pill-sm" onClick={() => setPresetQuery('')}>
                  清空筛选
                </button>
              </div>
            ) : null}
          </UiEmptyState>
        ) : (
          filteredPersonalPresets.map((preset) => (
            <div key={preset.id} className="nisoo-settings-list-row">
              <div style={{ minWidth: 0 }}>
                <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  <span>{preset.name}</span>
                  {preset.approvalMode === 'confirm' ? (
                    <span className="nisoo-vault-env-tag"><Shield size={10} /> 审批保护</span>
                  ) : null}
                  {preset.secretRef ? <code className="nisoo-vault-env-tag">{preset.secretRef}</code> : null}
                </strong>
                <small>{preset.description}</small>
              </div>
              <button
                type="button"
                className={preset.installed ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
                disabled={installingId === preset.id}
                onClick={() => void handleInstallPreset(preset)}
              >
                {preset.installed ? (
                  <>
                    <Check size={12} /> 已安装
                  </>
                ) : (
                  <>
                    <Download size={12} /> {installingId === preset.id ? '安装中…' : '一键接入'}
                  </>
                )}
              </button>
            </div>
          ))
        )}
      </div>

      <div className="nisoo-settings-group-label" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <span>已接入连接器 ({servers.length})</span>
        <button type="button" className="nisoo-soft-pill-sm" aria-busy={loading} disabled={loading} onClick={() => void loadAll()}>
          <RefreshCw size={11} /> 刷新
        </button>
      </div>
      <div className="nisoo-settings-card">
        {showSkeleton && !servers.length ? (
          <UiSkeleton lines={2} />
        ) : servers.length ? (
          servers.map((srv) => (
            <div key={srv.id} className="nisoo-settings-list-row">
              <label style={{ display: 'flex', alignItems: 'center', gap: 10, flex: 1, minWidth: 0, cursor: 'pointer' }}>
                <input type="checkbox" checked={srv.enabled !== false} onChange={() => void handleToggleServer(srv)} />
                <div style={{ minWidth: 0 }}>
                  <strong>{srv.name || srv.id}</strong>
                  <small>
                    {srv.transport || 'http'}
                    {srv.endpoint ? ` · ${srv.endpoint}` : srv.command ? ` · ${srv.command}` : ''}
                    {srv.secretRef ? ` · 保险柜:${srv.secretRef}` : ''}
                  </small>
                </div>
              </label>
              <button
                type="button"
                className="nisoo-icon-circle-sm"
                title="移除连接器（可 ⌘Z 撤销）"
                aria-label={`移除 ${srv.name || srv.id}`}
                onClick={() => handleDeleteServer(srv)}
              >
                <Trash2 size={13} />
              </button>
            </div>
          ))
        ) : !loading ? (
          <UiEmptyState illustration="empty" title="还没有已接入的连接器" description="从上方模板一键接入或新增自定义 MCP。" />
        ) : null}
      </div>

      {techPresets.length > 0 ? (
        <div className="nisoo-settings-card">
          <button
            type="button"
            className="nisoo-soft-btn"
            style={{ width: '100%', justifyContent: 'space-between' }}
            onClick={() => setShowTechPresets((v) => !v)}
          >
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Globe size={13} /> 更多开发者 / 信息抓取模板 ({techPresets.length})
            </span>
            <span>{showTechPresets ? '收起' : '展开'}</span>
          </button>
          {showTechPresets ? (
            <div style={{ marginTop: 10, display: 'flex', flexDirection: 'column', gap: 8 }}>
              {techPresets.map((preset) => (
                <div key={preset.id} className="nisoo-settings-list-row">
                  <div style={{ minWidth: 0 }}>
                    <strong>{preset.name}</strong>
                    <small>{preset.description}</small>
                  </div>
                  <button
                    type="button"
                    className={preset.installed ? 'nisoo-soft-pill-sm' : 'nisoo-primary-pill-sm'}
                    disabled={installingId === preset.id}
                    onClick={() => void handleInstallPreset(preset)}
                  >
                    {preset.installed ? '已安装' : '接入'}
                  </button>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      ) : null}
        </>
      ) : null}

      {showSkills ? (
        <>
          <div className="nisoo-settings-group-label">快速导入 SKILL ({skills.length})</div>
          <div className="nisoo-settings-card">
            <div className="nisoo-import-row">
              <input
                type="url"
                value={skillUrl}
                onChange={(e) => setSkillUrl(e.target.value)}
                placeholder="粘贴 SKILL.md 链接或 GitHub 地址…"
                aria-label="导入技能链接"
              />
              <button
                type="button"
                className="nisoo-primary-pill-sm"
                disabled={importingSkill || !skillUrl.trim()}
                onClick={() => void handleImportSkill()}
              >
                <Plus size={14} /> {importingSkill ? '导入中…' : '导入'}
              </button>
            </div>
            {skills.length > 0 ? (
              <div style={{ display: 'flex', flexDirection: 'column', gap: 8, marginTop: 8 }}>
                {skills.map((sk) => (
                  <div key={sk.id} className="nisoo-settings-list-row">
                    <div style={{ minWidth: 0 }}>
                      <strong>{sk.name || sk.id}</strong>
                      {sk.description ? <small>{sk.description}</small> : null}
                    </div>
                  </div>
                ))}
              </div>
            ) : !loading ? (
              <p className="nisoo-muted-note" style={{ marginTop: 6 }}>暂未导入外部 SKILL，可在上方粘贴 `SKILL.md` 地址导入。</p>
            ) : null}
          </div>
        </>
      ) : null}
    </div>
  );
}
