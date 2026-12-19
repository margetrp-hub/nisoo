import { Blocks, Check, Download, Globe, KeyRound, Plus, RefreshCw, Shield, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { NativeAssistants } from './NativeAssistants';
import { apiRequest, collectionItems } from '../lib/api';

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
  onJumpVault,
  onFeedback,
}: {
  onJumpVault: () => void;
  onFeedback?: (msg: string, isError?: boolean) => void;
}) {
  const [presets, setPresets] = useState<PresetItem[]>([]);
  const [servers, setServers] = useState<McpServer[]>([]);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [showTechPresets, setShowTechPresets] = useState(false);
  const [showCustomForm, setShowCustomForm] = useState(false);
  const [installingId, setInstallingId] = useState('');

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
    try {
      await apiRequest(`/api/v1/mcp/servers/${encodeURIComponent(srv.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ ...srv, enabled: srv.enabled === false }),
      });
      setServers((prev) => prev.map((s) => (s.id === srv.id ? { ...s, enabled: srv.enabled === false } : s)));
      onFeedback?.(`连接器「${srv.name || srv.id}」已${srv.enabled === false ? '开启' : '暂停'}`);
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '更新连接器状态失败', true);
    }
  };

  const handleDeleteServer = async (srv: McpServer) => {
    try {
      await apiRequest(`/api/v1/mcp/servers/${encodeURIComponent(srv.id)}`, { method: 'DELETE' });
      onFeedback?.(`已移除连接器「${srv.name || srv.id}」`);
      await loadAll();
    } catch (err) {
      onFeedback?.(err instanceof Error ? err.message : '移除连接器失败', true);
    }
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

  const personalPresets = presets.filter((p) => p.category === 'personal');
  const techPresets = presets.filter((p) => p.category !== 'personal');

  return (
    <div className="muse-settings-stack">
      <NativeAssistants />
      <div className="muse-settings-card">
        <div className="muse-settings-card-row">
          <div>
            <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Blocks size={15} /> 私人连接器与自由扩展
            </strong>
            <small>一键接入邮箱、高德地图、日历、滴答清单、网盘与智能家居，也可随时添加你自己的私人 MCP 服务；授权码统一锁在「保险柜」。</small>
          </div>
          <div className="muse-inline-btn-pair">
            <button type="button" className="muse-soft-pill-sm" onClick={onJumpVault}>
              <KeyRound size={12} /> 保险柜
            </button>
            <button
              type="button"
              className="muse-primary-pill-sm"
              onClick={() => setShowCustomForm((v) => !v)}
            >
              <Plus size={13} /> {showCustomForm ? '收起表单' : '自定义连接器'}
            </button>
          </div>
        </div>
      </div>

      {showCustomForm ? (
        <div className="muse-settings-card muse-vault-form">
          <strong style={{ fontSize: 13 }}>新增自定义 MCP 连接器</strong>
          <div className="muse-vault-form-row">
            <label>
              <span>连接器名称</span>
              <input
                type="text"
                value={customName}
                onChange={(e) => setCustomName(e.target.value)}
                placeholder="例如：我的自建邮箱 / 家庭 NAS"
              />
            </label>
            <label>
              <span>传输方式</span>
              <select value={customTransport} onChange={(e) => setCustomTransport(e.target.value as 'http' | 'stdio')}>
                <option value="http">远程 HTTP / Streamable MCP</option>
                <option value="stdio">本机 / 云端容器 stdio 命令</option>
              </select>
            </label>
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
            <div className="muse-vault-form-row">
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

          <div className="muse-vault-form-row">
            <label>
              <span>绑定保险柜凭据变量（可选）</span>
              <input
                type="text"
                value={customSecretRef}
                onChange={(e) => setCustomSecretRef(e.target.value.toUpperCase())}
                placeholder="如 PERSONAL_EMAIL_PASSWORD"
              />
            </label>
            <label>
              <span>执行安全等级</span>
              <select value={customApproval} onChange={(e) => setCustomApproval(e.target.value as 'auto' | 'confirm' | 'admin_only')}>
                <option value="confirm">外发/改动需弹审批卡确认（推荐）</option>
                <option value="auto">自动执行（适合只读查询）</option>
                <option value="admin_only">仅管理员手动触发</option>
              </select>
            </label>
          </div>

          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
            <input
              type="text"
              value={customPrefix}
              onChange={(e) => setCustomPrefix(e.target.value)}
              placeholder="工具前缀（可选，如 mail_）"
              style={{ maxWidth: 180 }}
            />
            <button type="button" className="muse-primary-pill-sm" disabled={creating} onClick={() => void handleCreateCustom()}>
              <Plus size={13} /> {creating ? '保存中…' : '保存并启用'}
            </button>
          </div>
        </div>
      ) : null}

      <div className="muse-settings-group-label">精选私人生活模板 ({personalPresets.length})</div>
      <div className="muse-settings-card">
        {loading ? (
          <p className="muse-muted-hint">加载连接器模板中…</p>
        ) : (
          personalPresets.map((preset) => (
            <div key={preset.id} className="muse-settings-list-row">
              <div style={{ minWidth: 0 }}>
                <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6, flexWrap: 'wrap' }}>
                  <span>{preset.name}</span>
                  {preset.approvalMode === 'confirm' ? (
                    <span className="muse-vault-env-tag"><Shield size={10} /> 审批保护</span>
                  ) : null}
                  {preset.secretRef ? <code className="muse-vault-env-tag">{preset.secretRef}</code> : null}
                </strong>
                <small>{preset.description}</small>
              </div>
              <button
                type="button"
                className={preset.installed ? 'muse-soft-pill-sm' : 'muse-primary-pill-sm'}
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

      <div className="muse-settings-group-label" style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
        <span>已接入连接器 ({servers.length})</span>
        <button type="button" className="muse-soft-pill-sm" onClick={() => void loadAll()}>
          <RefreshCw size={11} /> 刷新
        </button>
      </div>
      <div className="muse-settings-card">
        {servers.length ? (
          servers.map((srv) => (
            <div key={srv.id} className="muse-settings-list-row">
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
                className="muse-icon-circle-sm"
                title="移除连接器"
                aria-label={`移除 ${srv.name || srv.id}`}
                onClick={() => void handleDeleteServer(srv)}
              >
                <Trash2 size={13} />
              </button>
            </div>
          ))
        ) : (
          <p className="muse-muted-hint">还没有已接入的连接器，点上方私人模板或「自定义连接器」即可添加。</p>
        )}
      </div>

      {techPresets.length > 0 ? (
        <div className="muse-settings-card">
          <button
            type="button"
            className="muse-soft-btn"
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
                <div key={preset.id} className="muse-settings-list-row">
                  <div style={{ minWidth: 0 }}>
                    <strong>{preset.name}</strong>
                    <small>{preset.description}</small>
                  </div>
                  <button
                    type="button"
                    className={preset.installed ? 'muse-soft-pill-sm' : 'muse-primary-pill-sm'}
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

      <div className="muse-settings-group-label">快速导入 SKILL ({skills.length})</div>
      <div className="muse-settings-card">
        <div className="muse-import-row">
          <input
            type="url"
            value={skillUrl}
            onChange={(e) => setSkillUrl(e.target.value)}
            placeholder="粘贴 SKILL.md 链接或 GitHub 地址…"
            aria-label="导入技能链接"
          />
          <button
            type="button"
            className="muse-primary-pill-sm"
            disabled={importingSkill || !skillUrl.trim()}
            onClick={() => void handleImportSkill()}
          >
            <Plus size={14} /> {importingSkill ? '导入中…' : '导入'}
          </button>
        </div>
      </div>
    </div>
  );
}
