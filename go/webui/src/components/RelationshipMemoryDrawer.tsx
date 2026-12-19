import { UiSkeleton } from '@ai-design-system/react';
import { BellRing, BookHeart, HeartHandshake, History, Layers, List, LoaderCircle, Moon, Network, Pin, Plus, Search, Sparkles, Trash2 } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { Button, InfoDialog } from './ui';
import { apiRequest } from '../lib/api';

export type RelationshipMemoryItem = {
  id: string;
  personaId: string;
  category: 'nickname' | 'preference' | 'routine' | 'milestone' | 'recent' | 'shared_moment' | string;
  title: string;
  content: string;
  importance: number;
  pinned: boolean;
  validFrom?: string;
  validUntil?: string;
  supersededBy?: string;
  entities?: string[];
  updatedAt: string;
};

type MemoryGraphNode = {
  id: string;
  kind: 'core' | 'category' | 'memory' | 'entity' | string;
  label: string;
  category?: string;
  detail?: string;
  validFrom?: string;
  validUntil?: string;
  active: boolean;
  weight: number;
  entities?: string[];
};

type MemoryGraphEdge = {
  from: string;
  to: string;
  kind: string;
  active: boolean;
};

type MemoryGraphPayload = {
  center?: { id: string; label: string };
  nodes?: MemoryGraphNode[];
  edges?: MemoryGraphEdge[];
  stats?: { activeCount: number; historyCount: number; entityCount: number };
};

type CoreMemoryBlockItem = {
  personaId: string;
  blockKey: string;
  label: string;
  content: string;
  version: number;
  updatedAt?: string;
};

type ReflectionLogItem = {
  id: string;
  personaId: string;
  runDate: string;
  summary: string;
  status: string;
  createdAt: string;
};

const CATEGORY_LABELS: Record<string, string> = {
  all: '全部',
  nickname: '称呼关系',
  preference: '喜好忌口',
  routine: '作息习惯',
  milestone: '纪念大事',
  recent: '近期近况',
  shared_moment: '温暖瞬间',
};

function computeGraphPositions(nodes: MemoryGraphNode[]) {
  const pos: Record<string, { x: number; y: number }> = {};
  const cx = 260;
  const cy = 175;
  pos['core:companion'] = { x: cx, y: cy };

  const categories = nodes.filter((n) => n.kind === 'category');
  const memories = nodes.filter((n) => n.kind === 'memory').slice(0, 18);
  const entities = nodes.filter((n) => n.kind === 'entity').slice(0, 14);

  categories.forEach((n, idx) => {
    const angle = (idx / Math.max(1, categories.length)) * Math.PI * 2 - Math.PI / 2;
    pos[n.id] = { x: cx + Math.cos(angle) * 72, y: cy + Math.sin(angle) * 58 };
  });
  memories.forEach((n, idx) => {
    const angle = (idx / Math.max(1, memories.length)) * Math.PI * 2 - Math.PI / 3;
    const radiusX = n.active ? 148 : 172;
    const radiusY = n.active ? 114 : 132;
    pos[n.id] = { x: cx + Math.cos(angle) * radiusX, y: cy + Math.sin(angle) * radiusY };
  });
  entities.forEach((n, idx) => {
    const angle = (idx / Math.max(1, entities.length)) * Math.PI * 2 + Math.PI / 6;
    pos[n.id] = { x: cx + Math.cos(angle) * 212, y: cy + Math.sin(angle) * 144 };
  });
  return pos;
}

export function RelationshipMemoryDrawer({
  open,
  onOpenChange,
  personaId,
  personaName,
  sessionId,
  onCountChange,
  onProactiveSent,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  personaId: string;
  personaName?: string;
  sessionId?: string;
  onCountChange?: (count: number) => void;
  onProactiveSent?: (payload: { sessionId?: string; text: string; innerThought?: string; slotLabel?: string }) => void;
}) {
  const [items, setItems] = useState<RelationshipMemoryItem[]>([]);
  const [filterCat, setFilterCat] = useState('all');
  const [memoryQuery, setMemoryQuery] = useState('');
  const [confirmDeleteId, setConfirmDeleteId] = useState('');
  const [viewMode, setViewMode] = useState<'list' | 'graph' | 'core' | 'reflection'>('list');
  const [includeHistory, setIncludeHistory] = useState(false);
  const [graphData, setGraphData] = useState<MemoryGraphPayload | null>(null);
  const [selectedNode, setSelectedNode] = useState<MemoryGraphNode | null>(null);
  const [coreBlocks, setCoreBlocks] = useState<CoreMemoryBlockItem[]>([]);
  const [coreDrafts, setCoreDrafts] = useState<Record<string, string>>({});
  const [reflections, setReflections] = useState<ReflectionLogItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [proactiveEnabled, setProactiveEnabled] = useState(false);
  const [proactiveQuiet, setProactiveQuiet] = useState('23:30–08:00');
  const [pingingCare, setPingingCare] = useState(false);
  const [careFeedback, setCareFeedback] = useState('');

  const [category, setCategory] = useState('preference');
  const [title, setTitle] = useState('');
  const [content, setContent] = useState('');
  const [pinned, setPinned] = useState(true);

  const loadMemories = async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const qs = new URLSearchParams();
      if (personaId) qs.set('personaId', personaId);
      if (filterCat !== 'all') qs.set('category', filterCat);
      if (includeHistory) qs.set('includeHistory', '1');
      const res = await apiRequest<{ items?: RelationshipMemoryItem[] }>(`/api/v1/relationship/memories?${qs.toString()}`, { signal });
      if (signal?.aborted) return;
      const next = Array.isArray(res.items) ? res.items : [];
      setItems(next);
      if (filterCat === 'all' && !includeHistory) {
        onCountChange?.(next.length);
      }
    } catch (err) {
      if (signal?.aborted) return;
      setError(err instanceof Error ? err.message : '读取长期记忆档案失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  };

  const loadGraph = async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const qs = new URLSearchParams();
      if (personaId) qs.set('personaId', personaId);
      const data = await apiRequest<MemoryGraphPayload>(`/api/v1/relationship/memories/graph?${qs.toString()}`, { signal });
      if (!signal?.aborted) setGraphData(data);
    } catch (err) {
      if (signal?.aborted) return;
      setError(err instanceof Error ? err.message : '加载关系记忆星图失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  };

  const loadCoreBlocks = async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const qs = new URLSearchParams();
      if (personaId) qs.set('personaId', personaId);
      const data = await apiRequest<{ items?: CoreMemoryBlockItem[] }>(`/api/v1/relationship/core-blocks?${qs.toString()}`, { signal });
      if (signal?.aborted) return;
      const next = Array.isArray(data.items) ? data.items : [];
      setCoreBlocks(next);
      setCoreDrafts(Object.fromEntries(next.map((b) => [b.blockKey, b.content || ''])));
    } catch (err) {
      if (signal?.aborted) return;
      setError(err instanceof Error ? err.message : '读取核心陪伴侧写失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  };

  const loadReflections = async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const qs = new URLSearchParams();
      if (personaId) qs.set('personaId', personaId);
      const data = await apiRequest<{ items?: ReflectionLogItem[] }>(`/api/v1/relationship/reflections?${qs.toString()}`, { signal });
      if (!signal?.aborted) setReflections(Array.isArray(data.items) ? data.items : []);
    } catch (err) {
      if (signal?.aborted) return;
      setError(err instanceof Error ? err.message : '加载睡眠反思记录失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setCareFeedback('');
    void apiRequest<{ enabled?: boolean; quietStart?: string; quietEnd?: string }>('/api/v1/companion/theater/policy', { signal: controller.signal })
      .then((pol) => {
        if (controller.signal.aborted) return;
        setProactiveEnabled(Boolean(pol.enabled));
        if (pol.quietStart && pol.quietEnd) {
          setProactiveQuiet(`${pol.quietStart}–${pol.quietEnd}`);
        }
      })
      .catch(() => {});
    return () => controller.abort();
  }, [open]);

  const toggleProactiveCare = async () => {
    const next = !proactiveEnabled;
    setProactiveEnabled(next);
    try {
      await apiRequest('/api/v1/companion/theater/policy', {
        method: 'PUT',
        body: JSON.stringify({ enabled: next }),
      });
    } catch (err) {
      setProactiveEnabled(!next);
      setError(err instanceof Error ? err.message : '更新主动关怀开关失败');
    }
  };

  const triggerProactiveCareNow = async () => {
    setPingingCare(true);
    setError('');
    setCareFeedback('');
    try {
      const res = await apiRequest<{ sessionId?: string; text?: string; innerThought?: string; slotLabel?: string }>(
        '/api/v1/companion/proactive/care',
        {
          method: 'POST',
          body: JSON.stringify({ personaId, sessionId }),
        },
      );
      if (res.text) {
        onProactiveSent?.({
          sessionId: res.sessionId,
          text: res.text,
          innerThought: res.innerThought,
          slotLabel: res.slotLabel,
        });
        setCareFeedback(`已收到${personaName || '她'}的主动关怀，可返回聊天查看`);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '触发主动关怀失败');
    } finally {
      setPingingCare(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    if (viewMode === 'graph') {
      void loadGraph(controller.signal);
    } else if (viewMode === 'core') {
      void loadCoreBlocks(controller.signal);
    } else if (viewMode === 'reflection') {
      void loadReflections(controller.signal);
    } else {
      void loadMemories(controller.signal);
    }
    return () => controller.abort();
  }, [open, personaId, filterCat, includeHistory, viewMode]);

  const handleAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!title.trim() && !content.trim()) return;
    setSaving(true);
    setError('');
    try {
      await apiRequest('/api/v1/relationship/memories', {
        method: 'POST',
        body: JSON.stringify({
          personaId,
          category,
          title: title.trim() || content.trim().slice(0, 18),
          content: content.trim() || title.trim(),
          importance: pinned ? 5 : 3,
          pinned,
        }),
      });
      setTitle('');
      setContent('');
      if (viewMode === 'graph') {
        await loadGraph();
      } else {
        await loadMemories();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存记忆失败');
    } finally {
      setSaving(false);
    }
  };

  const togglePin = async (item: RelationshipMemoryItem) => {
    try {
      await apiRequest(`/api/v1/relationship/memories/${encodeURIComponent(item.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ ...item, pinned: !item.pinned }),
      });
      await loadMemories();
    } catch (err) {
      setError(err instanceof Error ? err.message : '更新置顶状态失败');
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await apiRequest(`/api/v1/relationship/memories/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadMemories();
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除记忆失败');
    }
  };

  const saveCoreBlock = async (blockKey: string) => {
    setSaving(true);
    setError('');
    try {
      await apiRequest(`/api/v1/relationship/core-blocks/${encodeURIComponent(blockKey)}`, {
        method: 'PUT',
        body: JSON.stringify({ personaId, content: coreDrafts[blockKey] || '' }),
      });
      await loadCoreBlocks();
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存核心侧写失败');
    } finally {
      setSaving(false);
    }
  };

  const triggerReflectionRun = async () => {
    setSaving(true);
    setError('');
    try {
      await apiRequest('/api/v1/relationship/reflections/run', {
        method: 'POST',
        body: JSON.stringify({ personaId, force: true }),
      });
      await Promise.all([loadReflections(), loadCoreBlocks()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : '执行睡眠反思失败');
    } finally {
      setSaving(false);
    }
  };

  const rollbackReflection = async (id: string) => {
    setSaving(true);
    setError('');
    try {
      await apiRequest(`/api/v1/relationship/reflections/${encodeURIComponent(id)}/rollback`, {
        method: 'POST',
      });
      await Promise.all([loadReflections(), loadCoreBlocks()]);
    } catch (err) {
      setError(err instanceof Error ? err.message : '回滚睡眠反思失败');
    } finally {
      setSaving(false);
    }
  };

  const graphNodes = useMemo(() => graphData?.nodes || [], [graphData]);
  const graphEdges = useMemo(() => graphData?.edges || [], [graphData]);
  const positions = useMemo(() => computeGraphPositions(graphNodes), [graphNodes]);

  useEffect(() => {
    if (!confirmDeleteId) return;
    const timer = window.setTimeout(() => setConfirmDeleteId(''), 3200);
    return () => window.clearTimeout(timer);
  }, [confirmDeleteId]);

  const filteredItems = useMemo(() => {
    const q = memoryQuery.trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) =>
      `${item.title} ${item.content} ${(item.entities || []).join(' ')}`.toLowerCase().includes(q),
    );
  }, [items, memoryQuery]);

  return (
    <InfoDialog
      open={open}
      onOpenChange={onOpenChange}
      title={`${personaName || '她'}的日记 · 记忆档案与心事`}
      description="透明查看并手改她记住的忌口、偏好、对你的印象与每日日记，所有修改即时生效，告别黑盒失忆。"
      className="memory-drawer-dialog"
    >
      <div className="muse-proactive-care-bar">
        <div className="muse-proactive-care-left">
          <BellRing size={14} aria-hidden="true" />
          <div>
            <strong>允许{personaName || '她'}主动找我</strong>
            <small>免打扰时段 {proactiveQuiet} · 会结合日记里的忌口与近况来惦记你</small>
          </div>
        </div>
        <div className="muse-proactive-care-actions">
          <button
            type="button"
            className={`muse-proactive-switch${proactiveEnabled ? ' is-on' : ''}`}
            role="switch"
            aria-checked={proactiveEnabled}
            onClick={() => void toggleProactiveCare()}
          >
            {proactiveEnabled ? '已开启' : '已关闭'}
          </button>
          <Button
            type="button"
            variant="ghost"
            icon={<Sparkles size={12} />}
            disabled={pingingCare}
            onClick={() => void triggerProactiveCareNow()}
          >
            {pingingCare ? '发来中…' : '让她现在发一句'}
          </Button>
        </div>
      </div>
      {careFeedback ? <p className="muse-care-feedback">{careFeedback}</p> : null}

      <div className="memory-mode-bar">
        <div className="studio-tabs">
          <Button type="button" variant={viewMode === 'list' ? 'primary' : 'ghost'} icon={<List size={13} />} onClick={() => setViewMode('list')}>
            她记住的事
          </Button>
          <Button type="button" variant={viewMode === 'core' ? 'primary' : 'ghost'} icon={<Layers size={13} />} onClick={() => setViewMode('core')}>
            对你的印象
          </Button>
          <Button type="button" variant={viewMode === 'reflection' ? 'primary' : 'ghost'} icon={<BookHeart size={13} />} onClick={() => setViewMode('reflection')}>
            她的小日记
          </Button>
          <Button
            type="button"
            variant={viewMode === 'graph' ? 'primary' : 'ghost'}
            icon={<Network size={13} />}
            aria-label="切换关系星图"
            onClick={() => setViewMode('graph')}
          >
            记忆星图
          </Button>
        </div>
        {viewMode === 'list' ? (
          <label className="memory-pin-check">
            <input type="checkbox" checked={includeHistory} onChange={(e) => setIncludeHistory(e.target.checked)} />
            <span><History size={12} /> 含已演进历史</span>
          </label>
        ) : graphData?.stats ? (
          <span className="studio-badge">
            活跃 {graphData.stats.activeCount} · 演进历史 {graphData.stats.historyCount} · 实体 {graphData.stats.entityCount}
          </span>
        ) : null}
      </div>

      {viewMode === 'list' ? (
        <>
          <div className="studio-tabs">
            {Object.entries(CATEGORY_LABELS).map(([key, label]) => (
              <Button key={key} type="button" variant={filterCat === key ? 'primary' : 'ghost'} onClick={() => setFilterCat(key)}>
                {label}
              </Button>
            ))}
          </div>
          {items.length > 3 ? (
            <label className="module-filter-bar" style={{ marginTop: 8 }}>
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={memoryQuery}
                onChange={(e) => setMemoryQuery(e.target.value)}
                placeholder={`搜索 ${items.length} 条记忆（标题 / 正文 / 实体标签）…`}
                aria-label="搜索长期记忆"
              />
            </label>
          ) : null}
        </>
      ) : null}

      {error ? <p className="assistant-chat-error" role="alert">{error}</p> : null}

      {viewMode === 'list' ? (
      <form className="studio-form memory-add-form" onSubmit={(e) => void handleAdd(e)}>
        <div className="memory-form-row">
          <select value={category} onChange={(e) => setCategory(e.target.value)} aria-label="记忆分类">
            <option value="nickname">称呼关系</option>
            <option value="preference">喜好忌口</option>
            <option value="routine">作息习惯</option>
            <option value="milestone">纪念大事</option>
            <option value="recent">近期近况</option>
          </select>
          <input type="text" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="标题（同名新事实会自动形成演进链）" />
          <label className="memory-pin-check">
            <input type="checkbox" checked={pinned} onChange={(e) => setPinned(e.target.checked)} />
            <span>置顶优先</span>
          </label>
        </div>
        <div className="memory-form-row">
          <input type="text" value={content} onChange={(e) => setContent(e.target.value)} placeholder="详细内容（如：最近改喝冰美式，晚九点后不喝咖啡）" />
          <Button type="submit" variant="primary" disabled={saving} icon={saving ? <LoaderCircle size={14} className="spin" /> : <Plus size={14} />}>
            记下来
          </Button>
        </div>
      </form>
      ) : null}

      {viewMode === 'core' ? (
        <div className="memory-list">
          {loading && !coreBlocks.length ? (
            <p className="studio-loading"><LoaderCircle size={15} className="spin" /> 正在读取核心陪伴侧写…</p>
          ) : (
            coreBlocks.map((blk) => {
              const draft = coreDrafts[blk.blockKey] ?? '';
              return (
                <article key={blk.blockKey} className="memory-card">
                  <div style={{ width: '100%' }}>
                    <div className="memory-card-head">
                      <span className="studio-badge">{blk.label}</span>
                      <small>{draft.length} / 300 字 · v{blk.version}</small>
                    </div>
                    <textarea
                      rows={3}
                      style={{ width: '100%', marginTop: 8 }}
                      value={draft}
                      onChange={(e) => setCoreDrafts((prev) => ({ ...prev, [blk.blockKey]: e.target.value }))}
                      placeholder={`填写${blk.label}（最多 300 字，加密持久化并注入对话前缀）`}
                    />
                    <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 8 }}>
                      <Button type="button" variant="primary" disabled={saving} onClick={() => void saveCoreBlock(blk.blockKey)}>
                        保存{blk.label}
                      </Button>
                    </div>
                  </div>
                </article>
              );
            })
          )}
        </div>
      ) : viewMode === 'reflection' ? (
        <div className="memory-list">
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 10 }}>
            <small>每日夜间自动沉淀近聊与关系变化至「核心侧写」，支持随时回滚。</small>
            <Button type="button" variant="primary" disabled={saving} onClick={() => void triggerReflectionRun()}>
              立即睡眠反思整理
            </Button>
          </div>
          {loading && !reflections.length ? (
            <p className="studio-loading"><LoaderCircle size={15} className="spin" /> 正在加载反思日志…</p>
          ) : !reflections.length ? (
            <div className="memory-empty">
              <History size={22} />
              <p>还没有睡眠反思记录。有新对话或关系记忆后，可点击上方按钮立即整理一次。</p>
            </div>
          ) : (
            reflections.map((log) => (
              <article key={log.id} className="memory-card">
                <div>
                  <div className="memory-card-head">
                    <span className="studio-badge">{log.runDate}</span>
                    <strong>{log.status === 'rolled_back' ? '已回滚' : '已完成'}</strong>
                  </div>
                  <p>{log.summary}</p>
                </div>
                {log.status !== 'rolled_back' ? (
                  <div className="studio-card-actions">
                    <Button type="button" variant="ghost" disabled={saving} onClick={() => void rollbackReflection(log.id)}>
                      回滚
                    </Button>
                  </div>
                ) : null}
              </article>
            ))
          )}
        </div>
      ) : viewMode === 'graph' ? (
        <div className="memory-graph-stage">
          {loading ? (
            <p className="studio-loading"><LoaderCircle size={15} className="spin" /> 正在编织关系星图…</p>
          ) : graphNodes.length <= 1 ? (
            <div className="memory-empty">
              <Network size={22} />
              <p>星图里还没有记忆节点，先在上方记录一条偏好或纪念日试试看吧。</p>
            </div>
          ) : (
            <>
              <svg viewBox="0 0 520 350" className="memory-graph-svg" role="img" aria-label="阿栖双时序关系记忆星图">
                {graphEdges.map((edge, idx) => {
                  const p1 = positions[edge.from];
                  const p2 = positions[edge.to];
                  if (!p1 || !p2) return null;
                  const isSupersede = edge.kind === 'superseded_by';
                  return (
                    <line
                      key={idx}
                      x1={p1.x}
                      y1={p1.y}
                      x2={p2.x}
                      y2={p2.y}
                      stroke={isSupersede ? '#f59e0b' : edge.active ? 'rgba(56,189,248,0.45)' : 'rgba(148,163,184,0.28)'}
                      strokeWidth={isSupersede ? 1.8 : 1.1}
                      strokeDasharray={isSupersede || !edge.active ? '4 3' : undefined}
                    />
                  );
                })}
                {graphNodes.map((node) => {
                  const p = positions[node.id];
                  if (!p) return null;
                  const r = node.kind === 'core' ? 24 : node.kind === 'category' ? 14 : node.kind === 'memory' ? 10 : 7;
                  const fill = node.kind === 'core'
                    ? '#0ea5e9'
                    : node.kind === 'category'
                      ? '#0d9488'
                      : node.kind === 'entity'
                        ? '#10b981'
                        : node.active ? '#38bdf8' : '#64748b';
                  return (
                    <g
                      key={node.id}
                      transform={`translate(${p.x}, ${p.y})`}
                      className="memory-graph-node"
                      onClick={() => setSelectedNode(node)}
                    >
                      <circle r={r} fill={fill} opacity={node.active ? 0.92 : 0.52} stroke="#0f172a" strokeWidth="1.5" />
                      <text y={r + 12} textAnchor="middle" fontSize={node.kind === 'core' ? '11' : '9.5'} fill="currentColor">
                        {node.label.slice(0, 10)}
                      </text>
                    </g>
                  );
                })}
              </svg>
              {selectedNode ? (
                <div className="memory-graph-inspector">
                  <strong>{selectedNode.label}</strong>
                  {selectedNode.detail ? <p>{selectedNode.detail}</p> : null}
                  <small>
                    {selectedNode.active ? '当前生效事实' : `历史演进节点 (已于 ${selectedNode.validUntil?.slice(0, 10) || '先前'} 演进)`}
                  </small>
                </div>
              ) : (
                <p className="memory-graph-hint">点击星图中的记忆或实体圆点可查看详细内容与双时序演进状态。</p>
              )}
            </>
          )}
        </div>
      ) : (
        <div className="memory-list">
          {loading && !items.length ? (
            <div className="erdai-skeleton-stack">
              <UiSkeleton lines={2} />
              <UiSkeleton lines={2} />
            </div>
          ) : !filteredItems.length ? (
            <div className="memory-empty">
              <HeartHandshake size={22} />
              <p>{items.length ? `未匹配到“${memoryQuery}”相关记忆。` : '还没有手动添加档案卡片。把你的称呼习惯或偏好填进上方表单，阿栖就会长久记在心里。'}</p>
            </div>
          ) : (
            filteredItems.map((item) => {
              const isSuperseded = Boolean(item.validUntil);
              const isConfirming = confirmDeleteId === item.id;
              return (
                <article
                  key={item.id}
                  className={`memory-card ${item.pinned ? 'memory-card-pinned' : ''} ${isSuperseded ? 'memory-card-history' : ''}`}
                >
                  <div>
                    <div className="memory-card-head">
                      <span className="studio-badge">{CATEGORY_LABELS[item.category] || item.category}</span>
                      <strong>{item.title}</strong>
                      {isSuperseded ? <span className="memory-history-badge">历史演进 · 已更新</span> : null}
                    </div>
                    <p>{item.content}</p>
                    {item.entities && item.entities.length > 0 ? (
                      <div className="memory-entity-tags">
                        {item.entities.map((ent) => (
                          <span key={ent} className="memory-entity-chip">#{ent}</span>
                        ))}
                      </div>
                    ) : null}
                  </div>
                  <div className="studio-card-actions">
                    {!isSuperseded && !isConfirming ? (
                      <Button
                        type="button"
                        variant={item.pinned ? 'primary' : 'ghost'}
                        icon={<Pin size={13} />}
                        onClick={() => void togglePin(item)}
                        title={item.pinned ? '取消置顶' : '置顶优先带入'}
                        aria-label={item.pinned ? '取消置顶记忆' : '置顶这条记忆'}
                      />
                    ) : null}
                    {isConfirming ? (
                      <button
                        type="button"
                        className="session-delete-confirm-pill"
                        onClick={() => {
                          setConfirmDeleteId('');
                          void handleDelete(item.id);
                        }}
                      >
                        确认遗忘
                      </button>
                    ) : (
                      <Button
                        type="button"
                        variant="ghost"
                        icon={<Trash2 size={14} />}
                        onClick={() => setConfirmDeleteId(item.id)}
                        title="遗忘这条记忆"
                        aria-label={`遗忘记忆 ${item.title}`}
                      />
                    )}
                  </div>
                </article>
              );
            })
          )}
        </div>
      )}
    </InfoDialog>
  );
}
