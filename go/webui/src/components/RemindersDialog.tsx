import { Bell, Clock, LoaderCircle, Play, Plus, Trash2 } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { apiRequest } from '../lib/api';
import { Button, InfoDialog } from './ui';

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
  const [items, setItems] = useState<CompanionReminderItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const [title, setTitle] = useState('');
  const [message, setMessage] = useState('');
  const [mode, setMode] = useState<'delay' | 'daily'>('delay');
  const [delayMinutes, setDelayMinutes] = useState(15);
  const [dailyTime, setDailyTime] = useState('22:30');
  const [quietRespect, setQuietRespect] = useState(true);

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
          title: title.trim() || '阿栖定时提醒',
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
      await loadReminders();
    } catch (err) {
      setError(err instanceof Error ? err.message : '触发失败');
    }
  };

  const deleteItem = async (id: string) => {
    setError('');
    try {
      await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadReminders();
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除失败');
    }
  };

  return (
    <InfoDialog open={open} onOpenChange={onOpenChange} title="定时提醒与主动关怀" description="到点自动经实时消息与桌面通知提醒，支持每日重复与夜间静默顺延。">
      {notice ? <p className="studio-notice">{notice}</p> : null}
      {error ? <p className="assistant-chat-error" role="alert">{error}</p> : null}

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
            placeholder="标题（可选，默认：阿栖定时提醒）"
          />
          <select value={mode} onChange={(e) => setMode(e.target.value as 'delay' | 'daily')} aria-label="提醒频率">
            <option value="delay">倒计时一次</option>
            <option value="daily">每天定时</option>
          </select>
          {mode === 'delay' ? (
            <select value={delayMinutes} onChange={(e) => setDelayMinutes(Number(e.target.value))} aria-label="倒计时长">
              <option value={5}>5 分钟后</option>
              <option value={15}>15 分钟后</option>
              <option value={30}>30 分钟后</option>
              <option value={60}>1 小时后</option>
            </select>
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

      <div className="memory-list">
        {loading ? (
          <p className="memory-empty"><LoaderCircle size={15} className="spin" /> 正在读取提醒列表…</p>
        ) : !items.length ? (
          <p className="memory-empty"><Bell size={18} /> 还没有安排定时提醒，上面填一句马上创建。</p>
        ) : (
          items.map((item) => (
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
                <Button type="button" variant="ghost" icon={<Trash2 size={14} />} onClick={() => void deleteItem(item.id)} title="删除提醒" aria-label="删除提醒" />
              </div>
            </article>
          ))
        )}
      </div>
    </InfoDialog>
  );
}
