import { createDelayedLoading, findZeroResultSuggestions } from '@ai-design-system/effects';
import { UiDrawer, UiEmptyState, UiSkeleton, useToast } from '@ai-design-system/react';
import { Clock, Play, Plus, Search, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest } from '../lib/api';
import { Button, pushUndoableToast } from './ui';
import { NisooSelect } from './NisooSelect';

export type CompanionReminderItem = {
  id: string;
  personaId: string;
  sessionId: string;
  title: string;
  message: string;
  triggerAt: string;
  repeatRule: string;
  quietRespect: boolean;
  status: string;
  lastFiredAt?: string;
};

function formatReminderTime(raw: string): string {
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return raw;
  return dt.toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' });
}

export function RemindersDialog({
  open,
  onOpenChange,
  personaId,
  sessionId,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  personaId: string;
  sessionId: string;
}) {
  const toast = useToast();
  const [items, setItems] = useState<CompanionReminderItem[]>([]);
  const [query, setQuery] = useState('');
  const [loading, setLoading] = useState(false);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const [title, setTitle] = useState('');
  const [message, setMessage] = useState('');
  const [mode, setMode] = useState<'delay' | 'daily'>('delay');
  const [delayMinutes, setDelayMinutes] = useState(15);
  const [dailyTime, setDailyTime] = useState('22:30');
  const [quietRespect, setQuietRespect] = useState(true);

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
    if (!open) flushPendingDeletes();
  }, [open, flushPendingDeletes]);

  useEffect(() => () => flushPendingDeletes(), [flushPendingDeletes]);

  const loadReminders = useCallback(async (signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const qs = personaId ? `?personaId=${encodeURIComponent(personaId)}` : '';
      const res = await apiRequest<{ items?: CompanionReminderItem[] }>(`/api/v1/companion/reminders${qs}`, { signal });
      if (!signal?.aborted) setItems(Array.isArray(res.items) ? res.items : []);
    } catch (err) {
      if (!signal?.aborted) setError(err instanceof Error ? err.message : '读取提醒列表失败');
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, [personaId]);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setNotice('');
    void loadReminders(controller.signal);
    return () => controller.abort();
  }, [open, loadReminders]);

  const createReminder = async () => {
    const cleanMsg = message.trim();
    if (!cleanMsg) {
      setError('请填写提醒内容');
      return;
    }
    setSaving(true);
    setError('');
    setNotice('');
    try {
      await apiRequest('/api/v1/companion/reminders', {
        method: 'POST',
        body: JSON.stringify({
          title: title.trim() || 'Nisoo 定时提醒',
          message: cleanMsg,
          personaId,
          sessionId,
          quietRespect,
          ...(mode === 'daily' ? { dailyTime, repeatRule: 'daily' } : { delayMinutes }),
        }),
      });
      setTitle('');
      setMessage('');
      setNotice('已设置定时提醒，到点会通过实时通道主动提醒你。');
      toast.notify({ tone: 'success', title: '已添加定时提醒', description: cleanMsg, duration: 3000 });
      await loadReminders();
    } catch (err) {
      setError(err instanceof Error ? err.message : '创建提醒失败');
    } finally {
      setSaving(false);
    }
  };

  const triggerNow = async (id: string) => {
    setError('');
    try {
      await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}/trigger`, { method: 'POST' });
      setNotice('已触发提醒并推送到当前对话流。');
      toast.notify({ tone: 'success', title: '已触发提醒', description: '已推送至当前对话流。', duration: 2800 });
      await loadReminders();
    } catch (err) {
      setError(err instanceof Error ? err.message : '触发失败');
    }
  };

  const deleteItem = (target: CompanionReminderItem) => {
    const prevIndex = items.findIndex((it) => it.id === target.id);
    if (prevIndex < 0) return;
    setError('');
    setItems((prev) => prev.filter((it) => it.id !== target.id));

    const restore = () => {
      setItems((prev) => {
        if (prev.some((it) => it.id === target.id)) return prev;
        const restored = [...prev];
        restored.splice(Math.min(prevIndex, restored.length), 0, target);
        return restored;
      });
    };

    const handle = pushUndoableToast(toast, {
      title: '已删除提醒',
      description: target.title || target.message,
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        pendingDeletesRef.current.delete(target.id);
        restore();
      },
      onCommit: async () => {
        pendingDeletesRef.current.delete(target.id);
        await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(target.id)}`, { method: 'DELETE' });
      },
      onCommitError: (err) => {
        restore();
        setError(err instanceof Error ? err.message : '删除失败');
      },
    });

    pendingDeletesRef.current.set(target.id, {
      commitNow: () => {
        handle.cancel();
        void apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(target.id)}`, { method: 'DELETE' }).catch(() => {});
      },
    });
  };

  const filteredItems = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((it) => `${it.title} ${it.message}`.toLowerCase().includes(q));
  }, [items, query]);

  const zeroResultSuggestions = useMemo(() => {
    if (!query.trim() || filteredItems.length > 0 || !items.length) return [];
    return findZeroResultSuggestions(query, items, {
      limit: 3,
      getText: (it) => `${it.title} ${it.message}`,
    });
  }, [items, filteredItems.length, query]);

  return (
    <UiDrawer
      open={open}
      onOpenChange={onOpenChange}
      side="right"
      title="定时提醒与主动关怀"
      className="nisoo-reminders-drawer"
    >
      <div className="nisoo-memory-drawer-body">
      {notice ? <p className="studio-notice">{notice}</p> : null}
      {error ? (
        <div className="assistant-chat-error" role="alert" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <span>{error}</span>
          <Button type="button" variant="ghost" onClick={() => void loadReminders()}>
            重试
          </Button>
        </div>
      ) : null}

      <div className="studio-form memory-add-form">
        <label>
          <span>提醒内容</span>
          <input
            type="text"
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            placeholder="例如：该站起来喝口水休息一下啦"
          />
        </label>
        <div className="memory-form-row">
          <input
            type="text"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="标题（可选，默认：Nisoo 定时提醒）"
          />
          <NisooSelect
            size="sm"
            ariaLabel="提醒频率"
            value={mode}
            onChange={(next) => setMode(next as 'delay' | 'daily')}
            options={[
              { value: 'delay', label: '倒计时一次' },
              { value: 'daily', label: '每天定时' },
            ]}
          />
          {mode === 'delay' ? (
            <NisooSelect
              size="sm"
              ariaLabel="倒计时长"
              value={String(delayMinutes)}
              onChange={(next) => setDelayMinutes(Number(next))}
              options={[
                { value: '5', label: '5 分钟后' },
                { value: '15', label: '15 分钟后' },
                { value: '30', label: '30 分钟后' },
                { value: '60', label: '1 小时后' },
              ]}
            />
          ) : (
            <input type="time" value={dailyTime} onChange={(e) => setDailyTime(e.target.value)} aria-label="每日时间" />
          )}
          <label className="memory-pin-check">
            <input type="checkbox" checked={quietRespect} onChange={(e) => setQuietRespect(e.target.checked)} />
            <span>避让夜间静默</span>
          </label>
          <Button type="button" variant="primary" icon={<Plus size={14} />} onClick={() => void createReminder()} disabled={saving}>
            {saving ? '创建中…' : '添加提醒'}
          </Button>
        </div>
      </div>

      {items.length > 3 ? (
        <label className="module-filter-bar" style={{ marginTop: 8 }}>
          <Search size={14} aria-hidden="true" />
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (!e.nativeEvent.isComposing && e.key === 'Escape' && query) {
                e.stopPropagation();
                setQuery('');
              }
            }}
            placeholder={`搜索 ${items.length} 条提醒…`}
            aria-label="搜索提醒"
          />
        </label>
      ) : null}

      <div className="memory-list">
        {showSkeleton && !items.length ? (
          <div className="nisoo-skeleton-stack">
            <UiSkeleton lines={2} />
            <UiSkeleton lines={2} />
          </div>
        ) : !filteredItems.length && !loading ? (
          items.length ? (
            <UiEmptyState
              illustration="search"
              title={`未找到「${query}」`}
              description="可试试相近关键词或清空筛选。"
            >
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                {zeroResultSuggestions.map((s) => (
                  <Button key={s.id} type="button" variant="ghost" onClick={() => setQuery(s.title || s.message)}>
                    {s.title || s.message}
                  </Button>
                ))}
                <Button type="button" variant="primary" onClick={() => setQuery('')}>
                  清空筛选
                </Button>
              </div>
            </UiEmptyState>
          ) : (
            <UiEmptyState illustration="empty" title="还没有定时提醒" description="在上方填写内容即可创建。" />
          )
        ) : (
          filteredItems.map((item) => (
            <article key={item.id} className={`memory-card ${item.status === 'pending' ? 'memory-card-pinned' : ''}`}>
              <div>
                <div className="memory-card-head">
                  <span className="studio-badge">{item.status === 'pending' ? '待触发' : '已触发'}</span>
                  {item.repeatRule ? <span className="studio-badge">{item.repeatRule === 'daily' ? '每天' : item.repeatRule}</span> : null}
                  <strong>{item.title}</strong>
                </div>
                <p>{item.message}</p>
                <small style={{ display: 'inline-flex', alignItems: 'center', gap: 4, opacity: 0.72 }}>
                  <Clock size={12} /> {formatReminderTime(item.triggerAt)}
                </small>
              </div>
              <div className="studio-card-actions">
                <Button type="button" variant="ghost" icon={<Play size={14} />} onClick={() => void triggerNow(item.id)} title="立即试触发一次" aria-label="立即触发" />
                <Button type="button" variant="ghost" icon={<Trash2 size={14} />} onClick={() => deleteItem(item)} title="删除提醒（可 ⌘Z 撤销）" aria-label="删除提醒" />
              </div>
            </article>
          ))
        )}
      </div>
      </div>
    </UiDrawer>
  );
}
