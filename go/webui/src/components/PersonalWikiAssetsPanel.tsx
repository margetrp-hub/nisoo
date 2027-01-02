import {
  BookOpen,
  ChevronDown,
  ChevronRight,
  FolderPlus,
  HardDrive,
  RefreshCw,
  Rocket,
  Sparkles,
  Trash2,
  Upload,
} from 'lucide-react';
import { memo, useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';

type WikiMountItem = {
  id: string;
  label: string;
  rootPath: string;
  namespace: string;
  docCount: number;
  autoInject: boolean;
  enabled: boolean;
  lastIndexedAt?: string;
  lastError?: string;
};

type ContinuityOverview = {
  primaryPersonaId: string;
  primaryPersonaName: string;
  sharedFactCount: number;
  primaryRelationCount: number;
  knowledgeDocCount: number;
  projectCount: number;
  pendingCandidateCount: number;
  workspaceDir?: string;
  wikiMounts: WikiMountItem[];
  lastOrganizedAt?: string;
};

type OrganizeResult = {
  ok: boolean;
  wikiMountsScanned: number;
  wikiDocsIndexed: number;
  deduplicatedMemories: number;
  expiredCleaned: number;
  syncedFiles?: string[];
  organizedAt: string;
};

export const PersonalWikiAssetsPanel = memo(function PersonalWikiAssetsPanel({
  onProjectCreated,
  onDiscussInChat,
}: {
  onProjectCreated?: (projectId: string, name: string) => void;
  onDiscussInChat?: (prompt: string) => void;
}) {
  const [overview, setOverview] = useState<ContinuityOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState('');
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  const [wikiLabel, setWikiLabel] = useState('');
  const [wikiPath, setWikiPath] = useState('');

  const [projName, setProjName] = useState('');
  const [projWikiId, setProjWikiId] = useState('');

  const [importOpen, setImportOpen] = useState(false);
  const [importSource, setImportSource] = useState<'markdown' | 'chatgpt' | 'claude'>('markdown');
  const [importTitle, setImportTitle] = useState('');
  const [importContent, setImportContent] = useState('');

  const loadOverview = useCallback(async (signal?: AbortSignal) => {
    try {
      const data = await apiRequest<ContinuityOverview>('/api/v1/assets/continuity-overview', { signal });
      if (signal?.aborted) return;
      setOverview(data);
      if (data.wikiMounts?.length && !projWikiId) {
        setProjWikiId(data.wikiMounts[0].id);
      }
    } catch (err) {
      if (!signal?.aborted) setError(err instanceof Error ? err.message : '读取长期资产概览失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [projWikiId]);

  useEffect(() => {
    const controller = new AbortController();
    void loadOverview(controller.signal);
    return () => controller.abort();
  }, [loadOverview]);

  async function handleOrganize() {
    if (busy) return;
    setBusy('organize');
    setNotice('');
    setError('');
    try {
      const res = await apiRequest<OrganizeResult>('/api/v1/assets/organize', { method: 'POST' });
      await loadOverview();
      setNotice(
        `整理完成：索引 ${res.wikiDocsIndexed} 篇 Wiki 文档 · 去重 ${res.deduplicatedMemories} 条记忆 · 同步 ${(res.syncedFiles || []).length} 份 Markdown 镜像`,
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : '整理失败');
    } finally {
      setBusy('');
    }
  }

  async function handleMountWiki(e: React.FormEvent) {
    e.preventDefault();
    if (!wikiPath.trim() || busy) return;
    setBusy('mount');
    setNotice('');
    setError('');
    try {
      const mounted = await apiRequest<WikiMountItem>('/api/v1/assets/wiki-mounts', {
        method: 'POST',
        body: JSON.stringify({
          label: wikiLabel.trim() || undefined,
          rootPath: wikiPath.trim(),
          autoInject: true,
        }),
      });
      setWikiLabel('');
      setWikiPath('');
      await loadOverview();
      setNotice(`已挂载「${mounted.label}」，索引 ${mounted.docCount} 篇笔记`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '挂载 Wiki 目录失败');
    } finally {
      setBusy('');
    }
  }

  async function handleScanMount(mountId: string) {
    if (busy) return;
    setBusy(`scan:${mountId}`);
    setNotice('');
    setError('');
    try {
      const updated = await apiRequest<WikiMountItem>(`/api/v1/assets/wiki-mounts/${encodeURIComponent(mountId)}/scan`, {
        method: 'POST',
      });
      await loadOverview();
      setNotice(`已重新扫描「${updated.label}」：${updated.docCount} 篇文档`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '扫描失败');
    } finally {
      setBusy('');
    }
  }

  async function handleRemoveMount(mountId: string) {
    if (busy) return;
    setBusy(`del:${mountId}`);
    setNotice('');
    setError('');
    try {
      await apiRequest(`/api/v1/assets/wiki-mounts/${encodeURIComponent(mountId)}`, { method: 'DELETE' });
      await loadOverview();
      setNotice('已移除本地 Wiki 目录挂载');
    } catch (err) {
      setError(err instanceof Error ? err.message : '移除失败');
    } finally {
      setBusy('');
    }
  }

  async function handleKickstartProject(e: React.FormEvent) {
    e.preventDefault();
    if (!projName.trim() || busy) return;
    setBusy('kickstart');
    setNotice('');
    setError('');
    try {
      const created = await apiRequest<{ id: string; name: string }>('/api/v1/projects/kickstart', {
        method: 'POST',
        body: JSON.stringify({
          name: projName.trim(),
          wikiMountId: projWikiId || undefined,
        }),
      });
      setProjName('');
      await loadOverview();
      onProjectCreated?.(created.id, created.name);
      setNotice(`已基于个人知识底座快速启动项目「${created.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建项目失败');
    } finally {
      setBusy('');
    }
  }

  async function handleImportHistory(e: React.FormEvent) {
    e.preventDefault();
    if (!importContent.trim() || busy) return;
    setBusy('import');
    setNotice('');
    setError('');
    try {
      const res = await apiRequest<{ docsImported: number; factsImported: number }>('/api/v1/assets/import-history', {
        method: 'POST',
        body: JSON.stringify({
          source: importSource,
          title: importTitle.trim() || undefined,
          content: importContent,
        }),
      });
      setImportTitle('');
      setImportContent('');
      await loadOverview();
      setNotice(`已吸收 ${res.docsImported} 篇历史资料，并提炼 ${res.factsImported} 条共享事实记忆`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '历史导入失败');
    } finally {
      setBusy('');
    }
  }

  async function handleImportFile(file: File | null) {
    if (!file) return;
    try {
      const txt = await file.text();
      setImportContent(txt.slice(0, 1_500_000));
      if (!importTitle) setImportTitle(file.name.replace(/\.(md|markdown|json|txt)$/i, ''));
      if (file.name.toLowerCase().endsWith('.json') && importSource === 'markdown') {
        setImportSource('chatgpt');
      }
    } catch {
      setError('读取本地文件失败');
    }
  }

  if (loading) {
    return <div className="nisoo-hub-card">正在读取长期资产底座…</div>;
  }

  const mounts = overview?.wikiMounts || [];

  return (
    <div className="nisoo-continuity-wrap" aria-label="长期个人资产与 Wiki 底座">
      {notice ? <p className="nisoo-notice-bar" role="status">{notice}</p> : null}
      {error ? <p className="nisoo-receipt-err" role="alert">{error}</p> : null}

      <section className="nisoo-hub-card nisoo-continuity-hero">
        <div className="nisoo-continuity-hero-head">
          <div>
            <h3>
              <Sparkles size={15} aria-hidden="true" />
              <span>{overview?.primaryPersonaName || '我的'} · 本机长期资产底座</span>
            </h3>
            <p className="nisoo-muted-note">
              本地拥有 · 换模型不丢失 · 事实记忆全系统共享
            </p>
          </div>
          <div className="nisoo-continuity-hero-actions">
            <button
              type="button"
              className="nisoo-goal-btn-primary"
              disabled={busy === 'organize'}
              onClick={() => void handleOrganize()}
            >
              <RefreshCw size={13} className={busy === 'organize' ? 'spin' : undefined} />
              <span>{busy === 'organize' ? '整理中…' : '整理沉淀'}</span>
            </button>
          </div>
        </div>

        <div className="nisoo-continuity-stats tabular-nums">
          <div className="nisoo-cstat">
            <strong>{overview?.sharedFactCount ?? 0}</strong>
            <span>共享事实记忆</span>
          </div>
          <div className="nisoo-cstat">
            <strong>{overview?.knowledgeDocCount ?? 0}</strong>
            <span>项目与知识文档</span>
          </div>
          <div className="nisoo-cstat">
            <strong>{overview?.projectCount ?? 0}</strong>
            <span>延续项目</span>
          </div>
          <div className="nisoo-cstat">
            <strong>{overview?.primaryRelationCount ?? 0}</strong>
            <span>主陪伴专属记忆</span>
          </div>
        </div>
      </section>

      <div className="nisoo-hub-grid">
        <section className="nisoo-hub-card" aria-label="绑定本地知识目录">
          <h3>
            <HardDrive size={15} aria-hidden="true" />
            <span>绑定已有本地知识目录（如 Wiki / Obsidian）</span>
          </h3>
          <form className="nisoo-continuity-form" onSubmit={(e) => void handleMountWiki(e)}>
            <input
              aria-label="目录名称"
              placeholder="名称（如：我的知识库 / 工作 Wiki）"
              value={wikiLabel}
              onChange={(e) => setWikiLabel(e.target.value)}
            />
            <input
              aria-label="本机绝对路径"
              placeholder="本机路径，如 G:\wiki\knowledge"
              value={wikiPath}
              onChange={(e) => setWikiPath(e.target.value)}
            />
            <button
              type="submit"
              className="nisoo-goal-btn-primary"
              disabled={!wikiPath.trim() || busy === 'mount'}
            >
              <FolderPlus size={13} />
              <span>{busy === 'mount' ? '索引中…' : '挂载并索引'}</span>
            </button>
          </form>

          {mounts.length === 0 ? (
            <p className="nisoo-muted-note">暂未绑定本地目录。你也可以直接在左侧自由新建项目，主 BOT 自动维护项目文档。</p>
          ) : (
            <div className="nisoo-wiki-mount-list">
              {mounts.map((m) => (
                <div key={m.id} className="nisoo-wiki-mount-row">
                  <div className="nisoo-wiki-mount-meta">
                    <strong>{m.label}</strong>
                    <code className="nisoo-wiki-mount-path">{m.rootPath}</code>
                    <small className="tabular-nums">
                      已索引 {m.docCount} 篇
                      {m.lastIndexedAt ? ` · ${new Date(m.lastIndexedAt).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false })}` : ''}
                    </small>
                  </div>
                  <div className="nisoo-wiki-mount-ops">
                    <button
                      type="button"
                      className="nisoo-goal-btn-ghost"
                      disabled={Boolean(busy)}
                      onClick={() => void handleScanMount(m.id)}
                      title="重新扫描目录"
                    >
                      <RefreshCw size={12} />
                      <span>扫描</span>
                    </button>
                    <button
                      type="button"
                      className="nisoo-goal-btn-ghost is-danger"
                      disabled={Boolean(busy)}
                      onClick={() => void handleRemoveMount(m.id)}
                      title="移除挂载"
                      aria-label={`移除 ${m.label}`}
                    >
                      <Trash2 size={12} />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </section>

        <section className="nisoo-hub-card" aria-label="基于知识底座快速起新项目">
          <h3>
            <Rocket size={15} aria-hidden="true" />
            <span>继承知识底座 · 快速起新项目</span>
          </h3>
          <form className="nisoo-continuity-form" onSubmit={(e) => void handleKickstartProject(e)}>
            <input
              aria-label="新项目名称"
              placeholder="输入新项目名称…"
              value={projName}
              onChange={(e) => setProjName(e.target.value)}
            />
            {mounts.length > 0 ? (
              <select
                aria-label="继承的 Wiki 知识库"
                value={projWikiId}
                onChange={(e) => setProjWikiId(e.target.value)}
              >
                {mounts.map((m) => (
                  <option key={m.id} value={m.id}>
                    继承：{m.label}（{m.docCount} 篇）
                  </option>
                ))}
              </select>
            ) : null}
            <div className="nisoo-continuity-form-row">
              <button
                type="submit"
                className="nisoo-goal-btn-primary"
                disabled={!projName.trim() || busy === 'kickstart'}
              >
                {busy === 'kickstart' ? '创建中…' : '快速起项目'}
              </button>
              {onDiscussInChat ? (
                <button
                  type="button"
                  className="nisoo-goal-btn-ghost"
                  onClick={() =>
                    onDiscussInChat('结合我的本地 Wiki 和长期偏好，帮我梳理一下接下来要启动的新项目方案。')
                  }
                >
                  <BookOpen size={12} />
                  <span>带着 Wiki 去聊</span>
                </button>
              ) : null}
            </div>
          </form>
        </section>
      </div>

      <section className="nisoo-hub-card" aria-label="导入历史积累">
        <button
          type="button"
          className="nisoo-tp-slots-trigger"
          aria-expanded={importOpen}
          onClick={() => setImportOpen((v) => !v)}
        >
          {importOpen ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
          <Upload size={13} aria-hidden="true" />
          <span>把历史笔记 / ChatGPT / Claude 积累搬进主 BOT</span>
        </button>

        {importOpen ? (
          <form className="nisoo-continuity-import" onSubmit={(e) => void handleImportHistory(e)}>
            <div className="nisoo-continuity-form-row">
              <select
                aria-label="导入来源格式"
                value={importSource}
                onChange={(e) => setImportSource(e.target.value as 'markdown' | 'chatgpt' | 'claude')}
              >
                <option value="markdown">Markdown 笔记</option>
                <option value="chatgpt">ChatGPT conversations.json</option>
                <option value="claude">Claude 导出 JSON</option>
              </select>
              <input
                aria-label="条目名称"
                placeholder="标题（可选）"
                value={importTitle}
                onChange={(e) => setImportTitle(e.target.value)}
              />
              <label className="nisoo-goal-btn-ghost nisoo-file-pick-btn">
                <Upload size={12} />
                <span>选文件</span>
                <input
                  type="file"
                  accept=".md,.markdown,.txt,.json"
                  hidden
                  onChange={(e) => void handleImportFile(e.target.files?.[0] || null)}
                />
              </label>
            </div>
            <textarea
              rows={4}
              className="nisoo-rules-textarea"
              aria-label="粘贴历史笔记或导出内容"
              placeholder="直接粘贴 Markdown 经验总结，或选择 ChatGPT / Claude 导出的 JSON 文件…"
              value={importContent}
              onChange={(e) => setImportContent(e.target.value)}
            />
            <div className="nisoo-modal-actions-right">
              <button
                type="submit"
                className="nisoo-goal-btn-primary"
                disabled={!importContent.trim() || busy === 'import'}
              >
                {busy === 'import' ? '吸收中…' : '吸收到主 BOT 资产库'}
              </button>
            </div>
          </form>
        ) : null}
      </section>
    </div>
  );
});
