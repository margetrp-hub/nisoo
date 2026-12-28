import { UiSkeleton } from '@ai-design-system/react';
import { BookOpen, Check, FolderKanban, ShieldOff, Sparkles, X } from 'lucide-react';
import { lazy, Suspense, useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';
import { MemoryDetailDialog, type MemoryDetailTarget } from './MemoryDetailDialog';

const PersonalSpaceDrawer = lazy(() =>
  import('./PersonalSpaceDrawer').then((m) => ({ default: m.PersonalSpaceDrawer })),
);

export type WorkspaceProject = {
  id: string;
  name: string;
  rootPath: string;
  knowledgeBaseId: string;
  rulesMarkdown: string;
  rulesRevision: number;
  sop: string[];
  defaultStewardPersonaId: string;
  createdAt: string;
  updatedAt: string;
};

type ProjectGrant = {
  id: string;
  projectId: string;
  clientId: string;
  clientName: string;
  accessMode: 'readonly' | 'candidate_write' | 'revoked';
  connectedAt?: string;
  lastReadAt?: string;
  lastReadRulesRev: number;
  lastAppliedAt?: string;
  updatedAt: string;
};

type ProjectCandidate = {
  id: string;
  projectId: string;
  sourceClient: string;
  kind: 'artifact' | 'rule' | 'experience';
  title: string;
  content: string;
  status: 'pending' | 'confirmed' | 'rejected';
  createdAt: string;
  updatedAt: string;
};

type MemoryItem = {
  id: string;
  personaId: string;
  scopeKind: string;
  scopeReference: string;
  untrustedContent?: string;
  content?: string;
  kind: string;
  updatedAt: string;
};

type HubTab = 'projects' | 'grants' | 'rules' | 'knowledge' | 'artifacts' | 'memories';

export function MaterialsHubView({
  activeProjectId,
  personaId,
  onSelectProject,
  onCloseToChat,
  onDiscussInChat,
  onOpenQuickSetup,
  onOverviewSynced,
}: {
  activeProjectId: string;
  personaId: string;
  onSelectProject: (projectId: string) => void;
  onCloseToChat: () => void;
  onDiscussInChat: (prompt: string) => void;
  onOpenQuickSetup: () => void;
  onOverviewSynced?: (totalNotes: number, pendingApprovals: number) => void;
}) {
  const [tab, setTab] = useState<HubTab>('projects');
  const [projects, setProjects] = useState<WorkspaceProject[]>([]);
  const [grants, setGrants] = useState<ProjectGrant[]>([]);
  const [candidates, setCandidates] = useState<ProjectCandidate[]>([]);
  const [memories, setMemories] = useState<MemoryItem[]>([]);
  const [selectedMemory, setSelectedMemory] = useState<MemoryDetailTarget | null>(null);
  const [rulesDraft, setRulesDraft] = useState('');
  const [newProjName, setNewProjName] = useState('');
  const [newClientId, setNewClientId] = useState('codex-ext');
  const [newClientMode, setNewClientMode] = useState<'readonly' | 'candidate_write'>('readonly');
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  const currentProjectId = activeProjectId || 'default';

  const loadProjects = useCallback(async (signal?: AbortSignal) => {
    try {
      const res = await apiRequest<{ items: WorkspaceProject[] }>('/api/v1/projects', { signal });
      if (!signal?.aborted) setProjects(res.items || []);
    } catch {
      // ignore transient error
    }
  }, []);

  const loadProjectDetail = useCallback(async (pid: string, signal?: AbortSignal) => {
    try {
      const detail = await apiRequest<{
        project: WorkspaceProject;
        grants: ProjectGrant[];
        candidates: ProjectCandidate[];
      }>(`/api/v1/projects/${encodeURIComponent(pid)}`, { signal });
      if (signal?.aborted) return;
      setGrants(detail.grants || []);
      setCandidates(detail.candidates || []);
      setRulesDraft(detail.project?.rulesMarkdown || '');
    } catch {
      if (signal?.aborted) return;
      setGrants([]);
      setCandidates([]);
    }
  }, []);

  const loadMemories = useCallback(async (signal?: AbortSignal) => {
    if (!personaId || personaId === '__direct__') {
      setMemories([]);
      return;
    }
    try {
      const res = await apiRequest<{ items: MemoryItem[] }>(
        `/api/v1/memories?personaId=${encodeURIComponent(personaId)}&limit=50`,
        { signal },
      );
      if (!signal?.aborted) setMemories(res.items || []);
    } catch {
      if (!signal?.aborted) setMemories([]);
    }
  }, [personaId]);

  useEffect(() => {
    const controller = new AbortController();
    void loadProjects(controller.signal);
    return () => controller.abort();
  }, [loadProjects]);

  useEffect(() => {
    const controller = new AbortController();
    void loadProjectDetail(currentProjectId, controller.signal);
    return () => controller.abort();
  }, [currentProjectId, loadProjectDetail]);

  useEffect(() => {
    if (tab !== 'memories') return;
    const controller = new AbortController();
    void loadMemories(controller.signal);
    return () => controller.abort();
  }, [tab, loadMemories]);

  const currentProject = projects.find((p) => p.id === currentProjectId);

  async function handleCreateProject() {
    if (!newProjName.trim()) return;
    setError('');
    try {
      const created = await apiRequest<WorkspaceProject>('/api/v1/projects', {
        method: 'POST',
        body: JSON.stringify({ name: newProjName.trim() }),
      });
      setNewProjName('');
      await loadProjects();
      onSelectProject(created.id);
      setNotice(`已创建项目「${created.name}」`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建项目失败');
    }
  }

  async function handleSaveRules() {
    setError('');
    try {
      const updated = await apiRequest<WorkspaceProject>(`/api/v1/projects/${encodeURIComponent(currentProjectId)}`, {
        method: 'PUT',
        body: JSON.stringify({ rulesMarkdown: rulesDraft }),
      });
      setNotice(`规则已保存（当前版本 v${updated.rulesRevision}）`);
      await loadProjects();
      await loadProjectDetail(currentProjectId);
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存规则失败');
    }
  }

  async function handleUpsertGrant(clientId: string, clientName: string, accessMode: 'readonly' | 'candidate_write' | 'revoked') {
    setError('');
    try {
      await apiRequest(`/api/v1/projects/${encodeURIComponent(currentProjectId)}/grants`, {
        method: 'POST',
        body: JSON.stringify({ clientId, clientName, accessMode }),
      });
      await loadProjectDetail(currentProjectId);
      setNotice(accessMode === 'revoked' ? `已立即撤销 ${clientName} 的项目访问权限` : `已更新 ${clientName} 授权为 ${accessMode}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '更新授权失败');
    }
  }

  async function handleCandidateAction(candidateId: string, action: 'confirm' | 'reject') {
    setError('');
    try {
      await apiRequest(`/api/v1/projects/${encodeURIComponent(currentProjectId)}/candidates`, {
        method: 'POST',
        body: JSON.stringify({ candidateId, action }),
      });
      await loadProjectDetail(currentProjectId);
      setNotice(action === 'confirm' ? '已确认采纳为项目正式成果' : '已拒绝该候选条目');
    } catch (err) {
      setError(err instanceof Error ? err.message : '操作失败');
    }
  }

  return (
    <div className="nisoo-materials-hub" aria-label="资料中心">
      <div className="muse-feed-pane nisoo-materials-header">
        <div>
          <h2>资料与共享工作空间</h2>
          <p className="nisoo-muted-note">
            当前项目：{currentProject?.name || '默认工作空间'} · 规则版本 v{currentProject?.rulesRevision || 1}
          </p>
        </div>
        <div className="nisoo-materials-tabs" role="tablist" aria-label="资料分类">
          {(
            [
              ['projects', '项目'],
              ['grants', '外部会话'],
              ['rules', '规则与流程'],
              ['knowledge', '知识与文件'],
              ['artifacts', '成果'],
              ['memories', '经验与记忆'],
            ] as Array<[HubTab, string]>
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id}
              className={`nisoo-hub-tab${tab === id ? ' is-active' : ''}`}
              onClick={() => setTab(id)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      {notice ? <p className="nisoo-notice-bar" role="status">{notice}</p> : null}
      {error ? <p className="nisoo-receipt-err" role="alert">{error}</p> : null}

      {tab === 'projects' ? (
        <div className="nisoo-hub-grid">
          <section className="nisoo-hub-card" aria-label="项目列表">
            <h3><FolderKanban size={15} /> 项目切换与新建</h3>
            <div className="nisoo-project-pills">
              {projects.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  className={`nisoo-hub-tab${p.id === currentProjectId ? ' is-active' : ''}`}
                  onClick={() => onSelectProject(p.id)}
                >
                  {p.name} (v{p.rulesRevision})
                </button>
              ))}
            </div>
            <div className="nisoo-inline-form">
              <input
                aria-label="新项目名称"
                placeholder="输入新项目名称…"
                value={newProjName}
                onChange={(e) => setNewProjName(e.target.value)}
              />
              <button type="button" className="muse-goal-btn-primary" onClick={() => void handleCreateProject()}>
                新建项目
              </button>
            </div>
          </section>
        </div>
      ) : null}

      {tab === 'grants' ? (
        <div className="nisoo-hub-grid">
          <section className="nisoo-hub-card" aria-label="外部会话访问治理">
            <h3>外部客户端连接与授权证据（/mcp）</h3>
            <p className="nisoo-muted-note">
              仅开放本项目的规则与已确认成果，绝不向外部会话暴露私人角色闲聊或保险柜密钥。
            </p>
            <div className="nisoo-inline-form">
              <input
                aria-label="客户端标识"
                placeholder="例如 codex-ext / claude-code"
                value={newClientId}
                onChange={(e) => setNewClientId(e.target.value)}
              />
              <select
                aria-label="访问范围"
                value={newClientMode}
                onChange={(e) => setNewClientMode(e.target.value as 'readonly' | 'candidate_write')}
              >
                <option value="readonly">只读项目资料</option>
                <option value="candidate_write">允许提交待确认候选</option>
              </select>
              <button
                type="button"
                className="muse-goal-btn-primary"
                onClick={() => void handleUpsertGrant(newClientId.trim(), newClientId.trim(), newClientMode)}
              >
                授权连接
              </button>
            </div>
            {grants.length === 0 ? (
              <p className="nisoo-muted-note">暂无外部客户端接入此项目。</p>
            ) : (
              <div className="nisoo-grant-list">
                {grants.map((g) => (
                  <div key={g.id} className="nisoo-grant-row">
                    <div>
                      <strong>{g.clientName}</strong> <small>({g.accessMode})</small>
                      <div className="nisoo-receipt-meta">
                        <span>连接：{g.connectedAt ? new Date(g.connectedAt).toLocaleString('zh-CN') : '未连接'}</span>
                        <span>最近读取：{g.lastReadAt ? `${new Date(g.lastReadAt).toLocaleString('zh-CN')} (v${g.lastReadRulesRev})` : '尚未读取'}</span>
                        <span>最近应用：{g.lastAppliedAt ? new Date(g.lastAppliedAt).toLocaleString('zh-CN') : '暂无'}</span>
                      </div>
                    </div>
                    {g.accessMode !== 'revoked' ? (
                      <button
                        type="button"
                        className="muse-goal-btn-ghost is-danger"
                        onClick={() => void handleUpsertGrant(g.clientId, g.clientName, 'revoked')}
                      >
                        <ShieldOff size={13} /> 撤销授权
                      </button>
                    ) : (
                      <span className="nisoo-receipt-badge is-err">已撤销</span>
                    )}
                  </div>
                ))}
              </div>
            )}
          </section>
        </div>
      ) : null}

      {tab === 'rules' ? (
        <section className="nisoo-hub-card" aria-label="项目规则与流程">
          <h3><BookOpen size={15} /> 项目规则与协作流程（当前 v{currentProject?.rulesRevision || 1}）</h3>
          <textarea
            rows={8}
            className="nisoo-rules-textarea"
            aria-label="项目共享规则正文"
            placeholder="写下项目编码规范、提交流程与约束（每次保存自动递增规则版本号）"
            value={rulesDraft}
            onChange={(e) => setRulesDraft(e.target.value)}
          />
          <div className="nisoo-modal-actions-right">
            <button type="button" className="muse-goal-btn-primary" onClick={() => void handleSaveRules()}>
              保存并升级规则版本
            </button>
          </div>
        </section>
      ) : null}

      {tab === 'knowledge' ? (
        <Suspense fallback={<UiSkeleton lines={3} delayMs={160} minDurationMs={280} />}>
          <PersonalSpaceDrawer
            open
            inline
            onClose={onCloseToChat}
            onDiscussInChat={onDiscussInChat}
            onOpenQuickSetup={onOpenQuickSetup}
            onOverviewSynced={onOverviewSynced}
          />
        </Suspense>
      ) : null}

      {tab === 'artifacts' ? (
        <section className="nisoo-hub-card" aria-label="项目成果与候选审阅">
          <h3>成果清单与待确认候选</h3>
          {candidates.length === 0 ? (
            <p className="nisoo-muted-note">暂无项目成果或外部提交候选。</p>
          ) : (
            <div className="nisoo-grant-list">
              {candidates.map((c) => (
                <div key={c.id} className="nisoo-grant-row">
                  <div>
                    <strong>{c.title}</strong>{' '}
                    <span className={`nisoo-receipt-badge ${c.status === 'confirmed' ? 'is-ok' : c.status === 'pending' ? 'is-warn' : 'is-err'}`}>
                      {c.status}
                    </span>
                    <p className="nisoo-muted-note">{c.content}</p>
                    <small>来源：{c.sourceClient} · 类型：{c.kind}</small>
                  </div>
                  {c.status === 'pending' ? (
                    <div className="nisoo-receipt-actions">
                      <button type="button" className="muse-goal-btn-primary" onClick={() => void handleCandidateAction(c.id, 'confirm')}>
                        <Check size={13} /> 确认采纳
                      </button>
                      <button type="button" className="muse-goal-btn-ghost" onClick={() => void handleCandidateAction(c.id, 'reject')}>
                        <X size={13} /> 拒绝
                      </button>
                    </div>
                  ) : null}
                </div>
              ))}
            </div>
          )}
        </section>
      ) : null}

      {tab === 'memories' ? (
        <section className="nisoo-hub-card" aria-label="经验与记忆列表">
          <h3><Sparkles size={15} /> 已确认记忆（点击打开与对话同源的单条记忆详情）</h3>
          {memories.length === 0 ? (
            <p className="nisoo-muted-note">当前角色暂无长期记忆记录（无角色模式默认不写入私人角色记忆）。</p>
          ) : (
            <div className="nisoo-grant-list">
              {memories.map((m) => (
                <button
                  key={m.id}
                  type="button"
                  className="nisoo-memory-row-btn"
                  onClick={() =>
                    setSelectedMemory({
                      id: m.id,
                      personaId: m.personaId || personaId,
                      scopeKind: m.scopeKind || 'user',
                      scopeReference: m.scopeReference || 'companion-owner',
                      summary: m.untrustedContent || m.content || '',
                      kind: m.kind,
                      updatedAt: m.updatedAt,
                    })
                  }
                >
                  <strong>{m.untrustedContent || m.content}</strong>
                  <small>{m.kind} · 更新于 {new Date(m.updatedAt).toLocaleString('zh-CN')}</small>
                </button>
              ))}
            </div>
          )}
        </section>
      ) : null}

      <MemoryDetailDialog
        target={selectedMemory}
        onClose={() => setSelectedMemory(null)}
        onMutated={() => void loadMemories()}
      />
    </div>
  );
}
