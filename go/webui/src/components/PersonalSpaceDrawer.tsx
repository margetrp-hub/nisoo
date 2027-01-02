import { UiTabs } from '@ai-design-system/react';
import '../styles/personal-space.css';
import {
  BookOpen,
  Check,
  CheckCircle2,
  Compass,
  FolderGit2,
  Lock,
  MessageCircle,
  Newspaper,
  Orbit,
  Plus,
  RefreshCw,
  Search,
  Server,
  Target,
  Wrench,
  X,
  XCircle,
  Zap,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, collectionItems, type JsonMap } from '../lib/api';
import { MarkdownText } from './MarkdownText';
import { Button } from './ui';

type NoteSummary = {
  id: string;
  path: string;
  title: string;
  section: string;
  category: 'note' | 'goal' | 'digest';
  excerpt: string;
  tags?: string[];
  links?: string[];
  words: number;
  localOnly: boolean;
  modifiedAt: string;
  sourceUrl?: string;
};

type NoteDetail = NoteSummary & {
  content: string;
};

type GoalItem = {
  id: string;
  text: string;
  done: boolean;
  notePath: string;
  title: string;
};

type RepoStatus = {
  name: string;
  path: string;
  branch: string;
  commit: string;
  dirtyCount: number;
  inProgress: boolean;
};

type SpaceOverview = {
  rootDir: string;
  experienceMode: 'companion' | 'creator' | 'geek';
  totalNotes: number;
  totalLinks: number;
  openGoals: number;
  doneGoals: number;
  digestCount: number;
  gitRepoCount: number;
  facets: {
    notes: boolean;
    graph: boolean;
    goals: boolean;
    digests: boolean;
    assets: boolean;
  };
  recentNotes: NoteSummary[];
  goals: GoalItem[];
  digests: NoteSummary[];
  repos: RepoStatus[];
  assets: {
    configured: boolean;
    localOnly: boolean;
    items: Array<Record<string, unknown>>;
  };
};

type GraphPayload = {
  ready: boolean;
  nodes: Array<{
    id: string;
    title: string;
    section: string;
    category: string;
    words: number;
    degree: number;
    localOnly: boolean;
  }>;
  edges: Array<{ source: string; target: string }>;
};

type BridgeJobItem = {
  jobId: string;
  runner: string;
  mode: string;
  goal: string;
  status: string;
  branch?: string;
  planText?: string;
  summary?: string;
  changedFiles?: string[];
};

type SpaceTabId = 'feed' | 'notes' | 'graph' | 'goals' | 'digests' | 'assets';

function readCssColor(
  styles: CSSStyleDeclaration,
  vars: readonly string[],
  fallback: string,
): string {
  for (const name of vars) {
    const val = styles.getPropertyValue(name).trim();
    if (val) return val;
  }
  return fallback;
}

function StarMapCanvas({
  graph,
  onSelectNode,
}: {
  graph: GraphPayload | null;
  onSelectNode: (path: string) => void;
}) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const positionsRef = useRef<Array<{ id: string; title: string; x: number; y: number; r: number; color: string; localOnly: boolean }>>([]);
  const [themeVersion, setThemeVersion] = useState(0);

  useEffect(() => {
    const bump = () => setThemeVersion((v) => v + 1);
    const observer = new MutationObserver(bump);
    const attrFilter = [
      'data-nisoo-theme',
      'data-ui-palette',
      'data-ui-mode',
      'data-ui-design',
      'data-mode',
      'class',
      'style',
    ];
    observer.observe(document.documentElement, { attributes: true, attributeFilter: attrFilter });
    if (document.body) {
      observer.observe(document.body, { attributes: true, attributeFilter: attrFilter });
    }
    const mq = typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)')
      : null;
    mq?.addEventListener?.('change', bump);
    const canvas = canvasRef.current;
    const ro = typeof ResizeObserver !== 'undefined' && canvas ? new ResizeObserver(bump) : null;
    if (canvas && ro) ro.observe(canvas);
    return () => {
      observer.disconnect();
      mq?.removeEventListener?.('change', bump);
      ro?.disconnect();
    };
  }, []);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !graph || !graph.nodes.length) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const styles = getComputedStyle(canvas);
    const textColor = readCssColor(styles, ['--ui-text', '--nisoo-text', '--text'], '#18181b');
    const mutedColor = readCssColor(styles, ['--ui-muted', '--nisoo-text-secondary', '--muted'], '#6b7280');
    const borderColor = readCssColor(styles, ['--ui-border', '--nisoo-border-strong', '--line'], '#d4d4d8');
    const accentColor = readCssColor(styles, ['--ui-accent', '--accent', '--cyan'], '#c85a38');
    const successColor = readCssColor(styles, ['--ui-success', '--green'], '#16a34a');
    const warningColor = readCssColor(styles, ['--ui-warning', '--amber'], '#d97706');
    const infoColor = readCssColor(styles, ['--ui-info', '--violet', '--ui-accent', '--cyan'], '#7c629c');

    const w = canvas.clientWidth || 380;
    const h = canvas.clientHeight || 280;
    const dpr = window.devicePixelRatio || 1;
    canvas.width = w * dpr;
    canvas.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

    const nodes = graph.nodes.slice(0, 72);
    const cx = w / 2;
    const cy = h / 2;
    const placed = nodes.map((n, idx) => {
      const ring = Math.floor(idx / 10);
      const angle = ((idx % 10) / Math.min(10, nodes.length)) * Math.PI * 2 + ring * 0.45;
      const dist = 28 + ring * 42 + ((idx * 17) % 18);
      const color = n.localOnly
        ? warningColor
        : n.category === 'goal'
          ? infoColor
          : n.category === 'digest'
            ? successColor
            : accentColor;
      return {
        id: n.id,
        title: n.title,
        x: Math.max(24, Math.min(w - 24, cx + Math.cos(angle) * Math.min(dist, w * 0.43))),
        y: Math.max(24, Math.min(h - 24, cy + Math.sin(angle) * Math.min(dist, h * 0.43))),
        r: Math.min(9, 4.2 + Math.sqrt(Math.max(1, n.degree)) * 1.6),
        color,
        localOnly: n.localOnly,
      };
    });
    positionsRef.current = placed;

    const byID = new Map(placed.map((p) => [p.id, p]));
    ctx.clearRect(0, 0, w, h);

    ctx.save();
    ctx.lineWidth = 1;
    ctx.globalAlpha = 0.34;
    ctx.strokeStyle = mutedColor;
    for (const edge of graph.edges) {
      const a = byID.get(edge.source);
      const b = byID.get(edge.target);
      if (!a || !b) continue;
      ctx.beginPath();
      ctx.moveTo(a.x, a.y);
      ctx.lineTo(b.x, b.y);
      ctx.stroke();
    }
    ctx.restore();

    ctx.font = '11px system-ui, sans-serif';
    for (const p of placed) {
      ctx.beginPath();
      ctx.arc(p.x, p.y, p.r, 0, Math.PI * 2);
      ctx.fillStyle = p.color;
      ctx.fill();
      ctx.save();
      ctx.lineWidth = 1;
      ctx.strokeStyle = borderColor;
      ctx.stroke();
      ctx.restore();

      ctx.save();
      ctx.globalAlpha = 0.9;
      ctx.fillStyle = textColor;
      const short = p.title.length > 10 ? `${p.title.slice(0, 10)}…` : p.title;
      ctx.fillText(short, p.x + p.r + 4, p.y + 3);
      ctx.restore();
    }
  }, [graph, themeVersion]);

  return (
    <canvas
      ref={canvasRef}
      className="personal-space-graph-canvas"
      onClick={(e) => {
        const rect = e.currentTarget.getBoundingClientRect();
        const x = e.clientX - rect.left;
        const y = e.clientY - rect.top;
        for (const p of positionsRef.current) {
          if (Math.hypot(x - p.x, y - p.y) <= p.r + 8) {
            onSelectNode(p.id);
            break;
          }
        }
      }}
      title="点击星图节点查看或带入对话"
    />
  );
}

export const PersonalSpaceDrawer = memo(function PersonalSpaceDrawer({
  open,
  inline = false,
  onClose,
  onDiscussInChat,
  onOpenQuickSetup,
  onOverviewSynced,
}: {
  open: boolean;
  inline?: boolean;
  onClose: () => void;
  onDiscussInChat: (promptText: string) => void;
  onOpenQuickSetup?: () => void;
  onOverviewSynced?: (totalNotes: number, pendingApprovals: number) => void;
}) {
  const onOverviewSyncedRef = useRef(onOverviewSynced);
  onOverviewSyncedRef.current = onOverviewSynced;

  const [tab, setTab] = useState<SpaceTabId>('feed');
  const [overview, setOverview] = useState<SpaceOverview | null>(null);
  const [graph, setGraph] = useState<GraphPayload | null>(null);
  const [notes, setNotes] = useState<NoteSummary[]>([]);
  const [recentRuns, setRecentRuns] = useState<JsonMap[]>([]);
  const [query, setQuery] = useState('');
  const [selectedNote, setSelectedNote] = useState<NoteDetail | null>(null);
  const [bridgeConfigured, setBridgeConfigured] = useState(false);
  const [bridgeJobs, setBridgeJobs] = useState<BridgeJobItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [creatingNote, setCreatingNote] = useState(false);
  const [newTitle, setNewTitle] = useState('');
  const [newContent, setNewContent] = useState('');
  const [newLocalOnly, setNewLocalOnly] = useState(false);
  const [savingNote, setSavingNote] = useState(false);
  const [approvingId, setApprovingId] = useState('');

  const queryRef = useRef(query);
  queryRef.current = query;
  const loadCtrlRef = useRef<AbortController | null>(null);
  const notesCtrlRef = useRef<AbortController | null>(null);
  const didInitNotesRef = useRef(false);

  const loadNotes = useCallback(async (searchText: string) => {
    notesCtrlRef.current?.abort();
    const ctrl = new AbortController();
    notesCtrlRef.current = ctrl;
    try {
      const hitsRes = await apiRequest<{ items?: NoteSummary[] }>(
        `/api/v1/workbench/notes?q=${encodeURIComponent(searchText.trim())}&limit=50`,
        { signal: ctrl.signal },
      );
      if (ctrl.signal.aborted) return;
      setNotes(hitsRes.items || []);
    } catch (cause) {
      if (ctrl.signal.aborted || (cause instanceof Error && cause.name === 'AbortError')) return;
      setError(cause instanceof Error ? cause.message : '搜索笔记失败');
    }
  }, []);

  const loadAll = useCallback(async (forceRefresh = false) => {
    loadCtrlRef.current?.abort();
    const ctrl = new AbortController();
    loadCtrlRef.current = ctrl;
    setLoading(true);
    setError('');
    try {
      const ov = await apiRequest<SpaceOverview>(`/api/v1/workbench/overview${forceRefresh ? '?refresh=1' : ''}`, { signal: ctrl.signal });
      if (ctrl.signal.aborted) return;
      setOverview(ov);
      const [hitsRes, runsRes, bridgeRes] = await Promise.allSettled([
        apiRequest<{ items?: NoteSummary[] }>(
          `/api/v1/workbench/notes?q=${encodeURIComponent(queryRef.current.trim())}&limit=50`,
          { signal: ctrl.signal },
        ),
        apiRequest<unknown>('/api/v1/runs', { signal: ctrl.signal }),
        apiRequest<{
          configured?: boolean;
          jobsRaw?: { jobs?: BridgeJobItem[] };
        }>('/api/v1/workbench/bridge-jobs', { signal: ctrl.signal }),
      ]);
      if (ctrl.signal.aborted) return;
      if (hitsRes.status === 'fulfilled') {
        setNotes(hitsRes.value.items || []);
      }
      if (runsRes.status === 'fulfilled') {
        setRecentRuns(collectionItems<JsonMap>(runsRes.value).slice(0, 8));
      } else {
        setRecentRuns([]);
      }
      if (ov.facets.graph) {
        const gr = await apiRequest<GraphPayload>('/api/v1/workbench/graph', { signal: ctrl.signal }).catch(() => null);
        if (ctrl.signal.aborted) return;
        setGraph(gr);
      } else {
        setGraph(null);
      }
      const bj = bridgeRes.status === 'fulfilled' ? bridgeRes.value : { configured: false, jobsRaw: undefined };
      const jobsList = Array.isArray(bj.jobsRaw?.jobs) ? bj.jobsRaw!.jobs! : [];
      setBridgeConfigured(Boolean(bj.configured));
      setBridgeJobs(jobsList);
      onOverviewSyncedRef.current?.(
        ov.totalNotes,
        jobsList.filter((j) => j.status === 'awaiting_approval').length,
      );
    } catch (cause) {
      if (ctrl.signal.aborted || (cause instanceof Error && cause.name === 'AbortError')) return;
      setError(cause instanceof Error ? cause.message : '加载个人空间失败');
    } finally {
      if (loadCtrlRef.current === ctrl) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) {
      didInitNotesRef.current = false;
      loadCtrlRef.current?.abort();
      notesCtrlRef.current?.abort();
      return;
    }
    didInitNotesRef.current = true;
    void loadAll(false);
    return () => {
      loadCtrlRef.current?.abort();
      notesCtrlRef.current?.abort();
    };
  }, [open, loadAll]);

  useEffect(() => {
    if (!open || !didInitNotesRef.current) return;
    const timer = window.setTimeout(() => {
      void loadNotes(query);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [open, query, loadNotes]);

  const openNoteDetail = async (relPath: string) => {
    try {
      const detail = await apiRequest<NoteDetail>(`/api/v1/workbench/note?path=${encodeURIComponent(relPath)}`);
      setSelectedNote(detail);
      setTab('notes');
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '读取笔记失败');
    }
  };

  const handleSaveNewNote = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newTitle.trim() && !newContent.trim()) return;
    setSavingNote(true);
    setError('');
    try {
      const created = await apiRequest<NoteSummary>('/api/v1/workbench/notes', {
        method: 'POST',
        body: JSON.stringify({
          title: newTitle.trim(),
          content: newContent.trim(),
          localOnly: newLocalOnly,
        }),
      });
      setNewTitle('');
      setNewContent('');
      setNewLocalOnly(false);
      setCreatingNote(false);
      await loadAll(true);
      await openNoteDetail(created.path);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '保存笔记失败');
    } finally {
      setSavingNote(false);
    }
  };

  const handleApproveBridge = async (jobId: string, allow: boolean) => {
    setApprovingId(jobId);
    try {
      await apiRequest('/api/v1/workbench/bridge-approve', {
        method: 'POST',
        body: JSON.stringify({ jobId, allow, note: allow ? '在工作空间批准执行' : '在工作空间驳回' }),
      });
      await loadAll(false);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '审批失败');
    } finally {
      setApprovingId('');
    }
  };

  const tabs = useMemo(() => {
    const items: Array<{ id: SpaceTabId; label: string; badge?: number; show: boolean }> = [
      { id: 'feed', label: '动态', show: true },
      { id: 'notes', label: '书房', badge: overview?.totalNotes ?? 0, show: true },
      { id: 'graph', label: '星图', show: true },
      {
        id: 'goals',
        label: '笔记待办',
        show: Boolean(overview?.facets.goals || bridgeConfigured),
      },
      {
        id: 'digests',
        label: '简报',
        show: Boolean(overview?.facets.digests),
      },
      {
        id: 'assets',
        label: '资产箱',
        show: Boolean(overview?.facets.assets),
      },
    ];
    return items.filter((item) => item.show);
  }, [bridgeConfigured, overview]);

  type FeedEntry = {
    id: string;
    author: string;
    timeLabel: string;
    title: string;
    body: string;
    breath?: 'live' | 'working' | 'attention';
    notePath?: string;
    sourceUrl?: string;
  };

  const feedEntries = useMemo<FeedEntry[]>(() => {
    const entries: FeedEntry[] = [];
    for (const job of bridgeJobs) {
      if (job.status === 'awaiting_approval' || job.status === 'running') {
        entries.push({
          id: `job-${job.jobId}`,
          author: `开发桥梁 · ${job.runner}`,
          timeLabel: job.status === 'awaiting_approval' ? '等待确认' : '正在推进',
          title: job.goal,
          body: job.planText?.slice(0, 180) || job.summary || '正在协调任务执行阶段，可随时审批或讨论。',
          breath: job.status === 'awaiting_approval' ? 'attention' : 'working',
        });
      }
    }
    for (const run of recentRuns) {
      const id = String(run.id || entries.length);
      const summary = String(run.summary || run.replyPreview || run.taskTitle || run.triggerType || '对话与协作执行');
      const status = String(run.status || run.state || 'delivered');
      const rawTime = String(run.finishedAt || run.startedAt || run.createdAt || '');
      const parsed = rawTime ? new Date(rawTime) : null;
      const timeLabel = parsed && !Number.isNaN(parsed.getTime())
        ? parsed.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })
        : '刚刚';
      entries.push({
        id: `run-${id}`,
        author: '伙伴动态',
        timeLabel,
        title: summary.slice(0, 48),
        body: summary,
        breath: status === 'running' || status === 'queued' ? 'working' : undefined,
      });
    }
    for (const note of notes.slice(0, 5)) {
      if (note.localOnly) continue;
      entries.push({
        id: `note-${note.id || note.path}`,
        author: note.category === 'digest' ? '网页简报' : note.category === 'goal' ? '目标追踪' : '空间沉淀',
        timeLabel: note.modifiedAt ? new Date(note.modifiedAt).toLocaleDateString('zh-CN') : `${note.words} 字`,
        title: note.title,
        body: note.excerpt || `已沉淀至 ${note.path}（共 ${note.words} 字）`,
        notePath: note.path,
        sourceUrl: note.sourceUrl,
      });
    }
    return entries;
  }, [bridgeJobs, notes, recentRuns]);

  if (!open) return null;

  return (
    <aside className={`personal-space-drawer${inline ? ' is-inline' : ''}`} aria-label="动态与空间">
      <div className="personal-space-head">
        <div>
          <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
            <Compass size={15} /> 动态与空间
          </strong>
          <small style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
            {overview?.experienceMode === 'geek' ? (
              <><Wrench size={12} /> 极客全能</>
            ) : overview?.experienceMode === 'creator' ? (
              <><BookOpen size={12} /> 知识创作</>
            ) : (
              <><Compass size={12} /> 日常陪伴</>
            )}
            {overview ? ` · 已沉淀 ${overview.totalNotes} 篇笔记` : ''}
          </small>
        </div>
        <div className="personal-space-actions">
          {onOpenQuickSetup ? (
            <Button type="button" variant="ghost" onClick={onOpenQuickSetup} title="切换陪伴/创作/极客模式与绑定目录">
              模式
            </Button>
          ) : null}
          <Button
            type="button"
            variant="ghost"
            icon={<RefreshCw size={14} className={loading ? 'spin' : ''} />}
            onClick={() => void loadAll(true)}
            aria-label="刷新空间"
          />
          {!inline ? (
            <Button type="button" variant="ghost" icon={<X size={15} />} onClick={onClose} aria-label="收起动态与空间" />
          ) : null}
        </div>
      </div>

      <div className="personal-space-tabs-bar">
        <UiTabs
          variant="segment"
          size="sm"
          hidePanels
          label="空间视图"
          value={tab}
          onValueChange={(next) => setTab(next as SpaceTabId)}
          items={tabs.map((t) => ({ value: t.id, label: t.label, badge: t.badge }))}
        />
      </div>

      {error ? <div className="personal-space-error" role="alert">{error}</div> : null}

      <div className="personal-space-body">
        {tab === 'feed' ? (
          <div className="nisoo-feed-pane">
            <div className="nisoo-feed-header">
              <h2>动态</h2>
              <span className="nisoo-feed-status-badge">
                <span className={`nisoo-breath-dot ${loading ? 'is-working' : 'is-live'}`} aria-hidden="true" />
                <span>{loading ? '同步动态中…' : '实时聚合'}</span>
              </span>
            </div>

            {loading && !feedEntries.length ? (
              <div className="nisoo-feed-skeleton-list" aria-busy="true" aria-label="正在加载动态流">
                {[0, 1, 2].map((idx) => (
                  <div key={idx} className="nisoo-feed-skeleton-item">
                    <span className="nisoo-feed-sk-avatar nisoo-shimmer" />
                    <div className="nisoo-feed-sk-col">
                      <div className="nisoo-feed-sk-top">
                        <span className="nisoo-feed-sk-bar is-mid nisoo-shimmer" />
                        <span className="nisoo-feed-sk-meta">
                          <span className="nisoo-feed-sk-chip nisoo-shimmer" />
                          <span className="nisoo-feed-sk-dot nisoo-shimmer" />
                        </span>
                      </div>
                      <span className="nisoo-feed-sk-bar is-long nisoo-shimmer" />
                      <span className="nisoo-feed-sk-bar is-wide nisoo-shimmer" />
                      {idx < 2 ? <span className="nisoo-feed-sk-media nisoo-shimmer" /> : null}
                      <div className="nisoo-feed-sk-footer">
                        <span className="nisoo-feed-sk-dot nisoo-shimmer" />
                        <span className="nisoo-feed-sk-dot nisoo-shimmer" />
                        <span className="nisoo-feed-sk-pill nisoo-shimmer" />
                      </div>
                    </div>
                  </div>
                ))}
              </div>
            ) : !feedEntries.length ? (
              <div className="personal-space-empty">
                <Compass size={22} />
                <strong>暂时还没有动态更新</strong>
                <p>随着你与伙伴对话、推进目标或收藏空间笔记，这里会自动汇聚最新动态与阶段摘要。</p>
              </div>
            ) : (
              <div className="nisoo-feed-list">
                {feedEntries.map((item, idx) => (
                  <article
                    key={item.id}
                    className={`nisoo-feed-card${item.breath ? ` nisoo-card-breath is-breath-${item.breath}` : ''}`}
                    style={{ '--stagger': Math.min(idx, 8) } as React.CSSProperties}
                  >
                    <div className="nisoo-feed-card-top">
                      <div className="nisoo-feed-card-author">
                        <span className={`nisoo-breath-dot ${item.breath ? `is-${item.breath}` : 'is-live'}`} aria-hidden="true" />
                        <strong>{item.author}</strong>
                      </div>
                      <small>{item.timeLabel}</small>
                    </div>
                    <h3 className="nisoo-feed-card-title">{item.title}</h3>
                    <p className="nisoo-feed-card-body">{item.body}</p>
                    <div className="nisoo-feed-card-ops">
                      <button
                        type="button"
                        onClick={() => onDiscussInChat(`结合这条动态「${item.title}」跟我聊聊下一步：`)}
                      >
                        <MessageCircle size={13} /> 回到对话聊聊
                      </button>
                      {item.notePath ? (
                        <button type="button" onClick={() => void openNoteDetail(item.notePath!)}>
                          查看原文
                        </button>
                      ) : null}
                    </div>
                  </article>
                ))}
              </div>
            )}
          </div>
        ) : tab === 'notes' ? (
          <div className="personal-space-notes-pane">
            <div className="personal-space-search-row">
              <div className="personal-space-search-box">
                <Search size={14} />
                <input
                  type="search"
                  value={query}
                  onChange={(e) => setQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') void loadNotes(query);
                  }}
                  placeholder="搜索笔记、标签或关键词…"
                />
              </div>
              <Button
                type="button"
                variant="primary"
                icon={<Plus size={14} />}
                onClick={() => setCreatingNote((v) => !v)}
              >
                记一笔
              </Button>
            </div>

            {creatingNote ? (
              <form className="personal-space-note-form" onSubmit={(e) => void handleSaveNewNote(e)}>
                <input
                  type="text"
                  value={newTitle}
                  onChange={(e) => setNewTitle(e.target.value)}
                  placeholder="标题（例如：今日灵感 / 阅读笔记）"
                />
                <textarea
                  rows={4}
                  value={newContent}
                  onChange={(e) => setNewContent(e.target.value)}
                  placeholder="写下你的想法、Markdown 待办（- [ ]）或 [[关联笔记]]…"
                />
                <label className="personal-space-lock-check">
                  <input
                    type="checkbox"
                    checked={newLocalOnly}
                    onChange={(e) => setNewLocalOnly(e.target.checked)}
                  />
                  <span><Lock size={12} /> 仅限本地阅读（privacy: local_only，永不发给 AI 或云端模型）</span>
                </label>
                <div className="personal-space-form-btns">
                  <Button type="button" variant="ghost" onClick={() => setCreatingNote(false)}>取消</Button>
                  <Button type="submit" variant="primary" disabled={savingNote}>
                    {savingNote ? '保存中…' : '存入空间'}
                  </Button>
                </div>
              </form>
            ) : null}

            {selectedNote ? (
              <div className="personal-space-reader">
                <div className="personal-space-reader-head">
                  <button type="button" onClick={() => setSelectedNote(null)}>← 返回列表</button>
                  {selectedNote.localOnly ? (
                    <span className="personal-space-lock-pill"><Lock size={11} /> 仅本地可见</span>
                  ) : (
                    <Button
                      type="button"
                      variant="secondary"
                      icon={<Compass size={13} />}
                      onClick={() => {
                        onDiscussInChat(`请结合我空间里的笔记《${selectedNote.title}》（${selectedNote.path}）跟我继续讨论或梳理下一步：`);
                      }}
                    >
                      带入对话讨论
                    </Button>
                  )}
                </div>
                <h3>{selectedNote.title}</h3>
                <small>{selectedNote.path} · {selectedNote.words} 字</small>
                <div className="personal-space-reader-content">
                  <MarkdownText text={selectedNote.content} />
                </div>
              </div>
            ) : notes.length === 0 ? (
              <div className="personal-space-empty">
                <Compass size={22} />
                <strong>你的随身空间刚刚萌芽</strong>
                <p>在左边聊天中点击任意消息下方的「收入空间」，或点上方「记一笔」，知识网络就会慢慢生长起来。</p>
              </div>
            ) : (
              <ul className="personal-space-note-list">
                {notes.map((n) => (
                  <li key={n.path}>
                    <button type="button" className="personal-space-note-card" onClick={() => void openNoteDetail(n.path)}>
                      <div className="personal-space-note-title">
                        <strong>{n.title}</strong>
                        {n.localOnly ? <span className="personal-space-lock-pill"><Lock size={10} /> 本地私密</span> : null}
                      </div>
                      {n.excerpt ? <p>{n.excerpt}</p> : null}
                      <small>{n.path} · {n.words} 字</small>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        ) : tab === 'graph' ? (
          <div className="personal-space-graph-pane">
            {!graph || !graph.ready ? (
              <div className="personal-space-empty">
                <Orbit size={24} />
                <strong>再积累 {Math.max(0, 3 - (overview?.totalNotes ?? 0))} 篇笔记就能点亮星图</strong>
                <p>当你记下 3 篇以上笔记并用 `[[标题]]` 互相关联时，这里会自动长出可交互的知识星空图。</p>
              </div>
            ) : (
              <>
                <div className="personal-space-graph-meta">
                  <span>共 {graph.nodes.length} 个知识节点 · {graph.edges.length} 条双向连接（点击节点直达原文）</span>
                </div>
                <StarMapCanvas graph={graph} onSelectNode={(p) => void openNoteDetail(p)} />
              </>
            )}
          </div>
        ) : tab === 'goals' ? (
          <div className="personal-space-goals-pane">
            {bridgeConfigured ? (
              <section className="personal-space-section">
                <h4 style={{ display: 'flex', alignItems: 'center', gap: 6 }}><Zap size={14} /> 多引擎开发桥梁任务</h4>
                {bridgeJobs.length === 0 ? (
                  <p className="personal-space-muted">当前没有进行中的桥梁任务。你可以在私聊里直接点名 `codex` / `agy` / `claude` 派活。</p>
                ) : (
                  <div className="personal-space-card-stack">
                    {bridgeJobs.map((job) => (
                      <div key={job.jobId} className="personal-space-card">
                        <div className="personal-space-card-top">
                          <strong>[{job.runner}] {job.status}</strong>
                          <small>{job.branch || job.mode}</small>
                        </div>
                        <p>{job.goal}</p>
                        {job.planText ? <pre className="personal-space-pre">{job.planText.slice(0, 320)}</pre> : null}
                        {job.status === 'awaiting_approval' ? (
                          <div className="personal-space-approve-row">
                            <Button
                              type="button"
                              variant="primary"
                              disabled={approvingId === job.jobId}
                              icon={<Check size={13} />}
                              onClick={() => void handleApproveBridge(job.jobId, true)}
                            >
                              批准执行
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              disabled={approvingId === job.jobId}
                              icon={<XCircle size={13} />}
                              onClick={() => void handleApproveBridge(job.jobId, false)}
                            >
                              驳回
                            </Button>
                          </div>
                        ) : null}
                      </div>
                    ))}
                  </div>
                )}
              </section>
            ) : null}

            <section className="personal-space-section">
              <h4 style={{ display: 'flex', alignItems: 'center', gap: 6 }}><Target size={14} /> 进行中的待办 ({overview?.openGoals ?? 0} 未完成 / {overview?.doneGoals ?? 0} 已完成)</h4>
              {!overview?.goals.length ? (
                <p className="personal-space-muted">在任何笔记中写入 `- [ ] 事项` 就会自动汇集到这里。</p>
              ) : (
                <ul className="personal-space-goal-list">
                  {overview.goals.map((g) => (
                    <li key={g.id} className={g.done ? 'is-done' : ''}>
                      <CheckCircle2 size={14} />
                      <span>{g.text}</span>
                      <button type="button" onClick={() => void openNoteDetail(g.notePath)}>{g.title}</button>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            {overview?.repos?.length ? (
              <section className="personal-space-section">
                <h4><FolderGit2 size={14} /> 关联代码仓库</h4>
                <div className="personal-space-card-stack">
                  {overview.repos.map((r) => (
                    <div key={r.path} className="personal-space-card">
                      <div className="personal-space-card-top">
                        <strong>{r.name}</strong>
                        <small>{r.branch} @ {r.commit || 'HEAD'}</small>
                      </div>
                      <small>{r.dirtyCount > 0 ? `${r.dirtyCount} 处未提交改动` : '工作区干净'} · {r.path}</small>
                    </div>
                  ))}
                </div>
              </section>
            ) : null}
          </div>
        ) : tab === 'digests' ? (
          <div className="personal-space-card-stack">
            {!overview?.digests.length ? (
              <div className="personal-space-empty">
                <Newspaper size={22} />
                <strong>还没有资讯或网页简报</strong>
                <p>在聊天中净读网页后点「＋ 存入知识库」，或创建带 `source_url` 的笔记，即可在这里阅读整理好的简报。</p>
              </div>
            ) : (
              overview.digests.map((d) => (
                <button key={d.path} type="button" className="personal-space-note-card" onClick={() => void openNoteDetail(d.path)}>
                  <strong>{d.title}</strong>
                  <p>{d.excerpt}</p>
                  <small>{d.sourceUrl || d.path}</small>
                </button>
              ))
            )}
          </div>
        ) : (
          <div className="personal-space-assets-pane">
            <div className="personal-space-privacy-banner">
              <Lock size={14} />
              <span>数字资产箱强制 `LocalOnly`：数据只在本地界面渲染，代码层禁止注入任何大模型 Prompt 或云端接口。</span>
            </div>
            {!overview?.assets.configured ? (
              <div className="personal-space-empty">
                <Server size={22} />
                <strong>尚未配置本地资产清单</strong>
                <p>如需统一管理本机服务器或设备清单，可在你的工作区根目录创建 `.nisoo-assets.json` 数组文件。</p>
              </div>
            ) : (
              <div className="personal-space-card-stack">
                {overview.assets.items.map((item, idx) => (
                  <div key={idx} className="personal-space-card">
                    <strong>{String(item.name || item.id || `设备 #${idx + 1}`)}</strong>
                    <small>{String(item.role || item.category || item.provider || '本地记录')}</small>
                    {item.notes ? <p>{String(item.notes)}</p> : null}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </aside>
  );
});
