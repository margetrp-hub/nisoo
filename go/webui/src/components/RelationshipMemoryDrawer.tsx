import { createDelayedLoading, createScrollRestoration, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiDrawer, UiEmptyState, UiSkeleton, UiTabs, useToast } from '@ai-design-system/react';
import { BellRing, BookHeart, History, Layers, List, LoaderCircle, Network, Pin, Plus, Search, Sparkles, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, pushUndoableToast } from './ui';
import { apiRequest } from '../lib/api';
import { NisooSelect } from './NisooSelect';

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
  const toast = useToast();
  const [items, setItems] = useState<RelationshipMemoryItem[]>([]);
  const [filterCat, setFilterCat] = useState('all');
  const [memoryQuery, setMemoryQuery] = useState('');
  const [viewMode, setViewMode] = useState<'list' | 'graph' | 'core' | 'reflection'>('list');
  const [includeHistory, setIncludeHistory] = useState(false);
  const [graphData, setGraphData] = useState<MemoryGraphPayload | null>(null);
  const [selectedNode, setSelectedNode] = useState<MemoryGraphNode | null>(null);
  const [coreBlocks, setCoreBlocks] = useState<CoreMemoryBlockItem[]>([]);
  const [coreDrafts, setCoreDrafts] = useState<Record<string, string>>({});
  const [reflections, setReflections] = useState<ReflectionLogItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [showSkeleton, setShowSkeleton] = useState(false);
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

  const listScrollRef = useRef<HTMLDivElement | null>(null);
  const pendingDeletesRef = useRef<Map<string, { commitNow: () => void }>>(new Map());
  const delayLoaderRef = useRef<ReturnType<typeof createDelayedLoading> | null>(null);

  useEffect(() => {
    const loader = createDelayedLoading({
      delayMs: 160,
      minDurationMs: 280,
      onChange: setShowSkeleton,
    });
    delayLoaderRef.current = loader;
    return () => {
      loader.destroy();
      delayLoaderRef.current = null;
    };
  }, []);

  useEffect(() => {
    delayLoaderRef.current?.setLoading(loading);
  }, [loading]);

  const flushPendingDeletes = useCallback(() => {
    const map = pendingDeletesRef.current;
    if (!map.size) return;
    const entries = Array.from(map.values());
    map.clear();
    for (const entry of entries) entry.commitNow();
  }, []);

  useEffect(() => {
    if (!open) {
      flushPendingDeletes();
    }
  }, [open, flushPendingDeletes]);

  useEffect(() => () => flushPendingDeletes(), [flushPendingDeletes]);

  useEffect(() => {
    if (!open || viewMode !== 'list') return;
    const el = listScrollRef.current;
    if (!el) return;
    const scrollKey = `list:${personaId || 'default'}`;
    const restorer = createScrollRestoration({ storageKey: 'nisoo:rel-memory-scroll:v1' });
    restorer.restore(scrollKey, el);
    return () => {
      restorer.save(scrollKey, el);
    };
  }, [open, viewMode, personaId]);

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
    const nextPinned = !item.pinned;
    setError('');
    setItems((prev) =>
      prev
        .map((it) => (it.id === item.id ? { ...it, pinned: nextPinned } : it))
        .sort((a, b) => Number(b.pinned) - Number(a.pinned)),
    );
    try {
      await apiRequest(`/api/v1/relationship/memories/${encodeURIComponent(item.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ ...item, pinned: nextPinned }),
      });
    } catch (err) {
      setItems((prev) =>
        prev
          .map((it) => (it.id === item.id ? { ...it, pinned: item.pinned } : it))
          .sort((a, b) => Number(b.pinned) - Number(a.pinned)),
      );
      setError(err instanceof Error ? err.message : '更新置顶状态失败');
    }
  };

  const handleDelete = (item: RelationshipMemoryItem) => {
    const prevIndex = items.findIndex((it) => it.id === item.id);
    if (prevIndex < 0) return;
    setError('');
    setItems((prev) => {
      const next = prev.filter((it) => it.id !== item.id);
      if (filterCat === 'all' && !includeHistory) onCountChange?.(next.length);
      return next;
    });

    const restore = () => {
      setItems((prev) => {
        if (prev.some((it) => it.id === item.id)) return prev;
        const restored = [...prev];
        restored.splice(Math.min(prevIndex, restored.length), 0, item);
        if (filterCat === 'all' && !includeHistory) onCountChange?.(restored.length);
        return restored;
      });
    };

    const handle = pushUndoableToast(toast, {
      title: '已遗忘记忆',
      description: item.title,
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        pendingDeletesRef.current.delete(item.id);
        restore();
      },
      onCommit: async () => {
        pendingDeletesRef.current.delete(item.id);
        await apiRequest(`/api/v1/relationship/memories/${encodeURIComponent(item.id)}`, { method: 'DELETE' });
      },
      onCommitError: (err) => {
        restore();
        setError(err instanceof Error ? err.message : '删除记忆失败');
      },
    });

    pendingDeletesRef.current.set(item.id, {
      commitNow: () => {
        handle.cancel();
        void apiRequest(`/api/v1/relationship/memories/${encodeURIComponent(item.id)}`, { method: 'DELETE' }).catch(() => {});
      },
    });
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
      toast.notify({ tone: 'success', title: '已保存核心侧写', duration: 2600 });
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

  const filteredItems = useMemo(() => {
    const q = memoryQuery.trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) =>
      `${item.title} ${item.content} ${(item.entities || []).join(' ')}`.toLowerCase().includes(q),
    );
  }, [items, memoryQuery]);

  const zeroResultSuggestions = useMemo(() => {
    if (!memoryQuery.trim() || filteredItems.length > 0 || !items.length) return [];
    return findZeroResultSuggestions(memoryQuery, items, {
      limit: 3,
      getText: (it) => `${it.title} ${it.content} ${(it.entities || []).join(' ')}`,
    });
  }, [items, filteredItems.length, memoryQuery]);

  const reloadCurrentView = () => {
    if (viewMode === 'graph') void loadGraph();
    else if (viewMode === 'core') void loadCoreBlocks();
    else if (viewMode === 'reflection') void loadReflections();
    else void loadMemories();
  };

  return (
    <UiDrawer
      open={open}
      onOpenChange={onOpenChange}
      side="right"
      title={`${personaName || '她'}的日记 · 记忆档案与心事`}
      className="memory-drawer-dialog"
    >
      <div className="nisoo-memory-drawer-body">
      <div className="nisoo-proactive-care-bar">
        <div className="nisoo-proactive-care-left">
          <BellRing size={14} aria-hidden="true" />
          <div>
            <strong>允许{personaName || '她'}主动找我</strong>
            <small>免打扰时段 {proactiveQuiet} · 会结合日记里的忌口与近况来惦记你</small>
          </div>
        </div>
        <div className="nisoo-proactive-care-actions">
          <button
            type="button"
            className={`nisoo-proactive-switch${proactiveEnabled ? ' is-on' : ''}`}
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
      {careFeedback ? <p className="nisoo-care-feedback">{careFeedback}</p> : null}

      <div className="memory-mode-bar">
        <UiTabs
          variant="segment"
          label="记忆档案视图"
          value={viewMode}
          onValueChange={(next) => setViewMode(next as 'list' | 'core' | 'reflection' | 'graph')}
          items={[
            { value: 'list', label: '她记住的事' },
            { value: 'core', label: '对你的印象' },
            { value: 'reflection', label: '她的小日记' },
            { value: 'graph', label: '记忆星图' },
          ]}
        />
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
                onKeyDown={(e) => {
                  if (!e.nativeEvent.isComposing && e.key === 'Escape' && memoryQuery) {
                    e.stopPropagation();
                    setMemoryQuery('');
                  }
                }}
                placeholder={`搜索 ${items.length} 条记忆（标题 / 正文 / 实体标签）…`}
                aria-label="搜索长期记忆"
              />
            </label>
          ) : null}
        </>
      ) : null}

      {error ? (
        <div className="assistant-chat-error" role="alert" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span>{error}</span>
          <Button type="button" variant="ghost" onClick={reloadCurrentView}>
            重试
          </Button>
        </div>
      ) : null}

      {viewMode === 'list' ? (
      <form className="studio-form memory-add-form" onSubmit={(e) => void handleAdd(e)}>
        <div className="memory-form-row">
          <NisooSelect
            size="sm"
            ariaLabel="记忆分类"
            value={category}
            onChange={setCategory}
            options={[
              { value: 'nickname', label: '称呼关系' },
              { value: 'preference', label: '喜好忌口' },
              { value: 'routine', label: '作息习惯' },
              { value: 'milestone', label: '纪念大事' },
              { value: 'recent', label: '近期近况' },
            ]}
          />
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
          {showSkeleton && !coreBlocks.length ? (
            <div className="nisoo-skeleton-stack">
              <UiSkeleton lines={3} />
              <UiSkeleton lines={3} />
            </div>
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
          {showSkeleton && !reflections.length ? (
            <div className="nisoo-skeleton-stack">
              <UiSkeleton lines={2} />
              <UiSkeleton lines={2} />
            </div>
          ) : !reflections.length && !loading ? (
            <UiEmptyState illustration="empty" title="还没有睡眠反思记录" description="有新对话或关系记忆后，可点击上方按钮整理。" />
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
          {showSkeleton && !graphData ? (
            <div className="nisoo-skeleton-stack">
              <UiSkeleton lines={4} />
            </div>
          ) : graphNodes.length <= 1 && !loading ? (
            <UiEmptyState illustration="empty" title="星图里还没有记忆节点" description="切回列表记录一条偏好或纪念日后自动生成。" />
          ) : (
            <>
              <svg viewBox="0 0 520 350" className="memory-graph-svg" role="img" aria-label="双时序关系记忆星图">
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
                      stroke={
                        isSupersede
                          ? 'var(--ui-warning, var(--amber))'
                          : edge.active
                            ? 'color-mix(in srgb, var(--ui-accent, var(--accent)) 48%, transparent)'
                            : 'color-mix(in srgb, var(--ui-muted, var(--muted)) 34%, transparent)'
                      }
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
                    ? 'var(--ui-accent, var(--accent))'
                    : node.kind === 'category'
                      ? 'var(--ui-warning, var(--amber))'
                      : node.kind === 'entity'
                        ? 'var(--ui-success, var(--green))'
                        : node.active
                          ? 'var(--ui-info, var(--violet, var(--ui-accent)))'
                          : 'var(--ui-muted, var(--muted))';
                  return (
                    <g
                      key={node.id}
                      transform={`translate(${p.x}, ${p.y})`}
                      className="memory-graph-node"
                      onClick={() => setSelectedNode(node)}
                    >
                      <circle r={r} fill={fill} opacity={node.active ? 0.92 : 0.52} stroke="var(--ui-surface, var(--panel))" strokeWidth="1.5" />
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
                <p className="memory-graph-hint">点击节点查看详情与演进状态。</p>
              )}
            </>
          )}
        </div>
      ) : (
        <div className="memory-list" ref={listScrollRef}>
          {showSkeleton && !items.length ? (
            <div className="nisoo-skeleton-stack">
              <UiSkeleton lines={2} />
              <UiSkeleton lines={2} />
            </div>
          ) : !filteredItems.length && !loading ? (
            items.length ? (
              <UiEmptyState
                illustration="search"
                title={`未找到「${memoryQuery}」`}
                description="可试试相近词条或清空当前筛选。"
              >
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                  {zeroResultSuggestions.map((s) => (
                    <Button key={s.id} type="button" variant="ghost" onClick={() => setMemoryQuery(s.title)}>
                      {s.title}
                    </Button>
                  ))}
                  <Button type="button" variant="primary" onClick={() => setMemoryQuery('')}>
                    清空筛选
                  </Button>
                </div>
              </UiEmptyState>
            ) : (
              <UiEmptyState
                illustration="empty"
                title="还没有档案记忆"
                description="把称呼习惯或偏好填进上方表单，就会长久记住。"
              />
            )
          ) : (
            filteredItems.map((item) => {
              const isSuperseded = Boolean(item.validUntil);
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
                    {!isSuperseded ? (
                      <Button
                        type="button"
                        variant={item.pinned ? 'primary' : 'ghost'}
                        icon={<Pin size={13} />}
                        onClick={() => void togglePin(item)}
                        title={item.pinned ? '取消置顶' : '置顶优先带入'}
                        aria-label={item.pinned ? '取消置顶记忆' : '置顶这条记忆'}
                      />
                    ) : null}
                    <Button
                      type="button"
                      variant="ghost"
                      icon={<Trash2 size={14} />}
                      onClick={() => handleDelete(item)}
                      title="遗忘这条记忆（可 ⌘Z 撤销）"
                      aria-label={`遗忘记忆 ${item.title}`}
                    />
                  </div>
                </article>
              );
            })
          )}
        </div>
      )}
      </div>
    </UiDrawer>
  );
}
