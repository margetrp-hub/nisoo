import { createDelayedLoading } from '@ai-design-system/effects';
import { UiPopconfirm, UiSkeleton, useToast } from '@ai-design-system/react';
import { Trash2, X } from 'lucide-react';
import { useEffect, useState } from 'react';
import { ApiError, apiRequest } from '../lib/api';

export type MemoryDetailTarget = {
  id: string;
  personaId: string;
  scopeKind: string;
  scopeReference: string;
  summary?: string;
  kind?: string;
  updatedAt?: string;
};

type ManagedMemoryRecord = {
  id: string;
  personaId: string;
  scopeKind: string;
  scopeReference: string;
  untrustedContent?: string;
  content?: string;
  kind: string;
  source?: string;
  confidence?: number;
  importance?: number;
  updatedAt: string;
  createdAt?: string;
};

export function MemoryDetailDialog({
  target,
  onClose,
  onMutated,
}: {
  target: MemoryDetailTarget | null;
  onClose: () => void;
  onMutated?: () => void;
}) {
  const toast = useToast();
  const [record, setRecord] = useState<ManagedMemoryRecord | null>(null);
  const [content, setContent] = useState('');
  const [kind, setKind] = useState('fact');
  const [loading, setLoading] = useState(false);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading);
    return () => delayed.destroy();
  }, [loading]);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape' && !ev.isComposing) onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [target, onClose]);

  useEffect(() => {
    if (!target) {
      setRecord(null);
      return;
    }
    const ctrl = new AbortController();
    setLoading(true);
    setError('');
    const qs = new URLSearchParams({
      personaId: target.personaId,
      scopeKind: target.scopeKind || 'user',
      scopeReference: target.scopeReference || 'companion-owner',
    });
    void apiRequest<ManagedMemoryRecord>(`/api/v1/memories/${encodeURIComponent(target.id)}?${qs.toString()}`, {
      signal: ctrl.signal,
    })
      .then((res) => {
        if (ctrl.signal.aborted) return;
        setRecord(res);
        setContent(res.untrustedContent || res.content || target.summary || '');
        setKind(res.kind || target.kind || 'fact');
      })
      .catch((err) => {
        if (ctrl.signal.aborted) return;
        setError(err instanceof Error ? err.message : '读取记忆详情失败');
        setContent(target.summary || '');
        setKind(target.kind || 'fact');
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });
    return () => ctrl.abort();
  }, [target]);

  if (!target) return null;

  async function handleSave() {
    if (!target || saving || !content.trim()) return;
    setSaving(true);
    setError('');
    try {
      const qs = new URLSearchParams();
      if (record?.updatedAt) qs.set('version', record.updatedAt);
      const updated = await apiRequest<ManagedMemoryRecord>(
        `/api/v1/memories/${encodeURIComponent(target.id)}${qs.toString() ? `?${qs.toString()}` : ''}`,
        {
          method: 'PUT',
          body: JSON.stringify({
            personaId: target.personaId,
            scopeKind: target.scopeKind || 'user',
            scopeReference: target.scopeReference || 'companion-owner',
            content: content.trim(),
            kind,
          }),
        },
      );
      setRecord(updated);
      toast.notify({ tone: 'success', title: '已保存记忆修改', duration: 2600 });
      onMutated?.();
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setError('该条记忆已被另一端修改，请关闭重新打开后再核对保存。');
      } else {
        setError(err instanceof Error ? err.message : '保存失败');
      }
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete() {
    if (!target || saving) return;
    setSaving(true);
    setError('');
    try {
      const qs = new URLSearchParams({
        personaId: target.personaId,
        scopeKind: target.scopeKind || 'user',
        scopeReference: target.scopeReference || 'companion-owner',
      });
      if (record?.updatedAt) qs.set('version', record.updatedAt);
      await apiRequest(`/api/v1/memories/${encodeURIComponent(target.id)}?${qs.toString()}`, {
        method: 'DELETE',
      });
      toast.notify({ title: '已彻底删除该条记忆', duration: 3000 });
      onMutated?.();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '删除失败');
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="nisoo-modal-backdrop" role="presentation" onClick={onClose}>
      <div
        className="nisoo-modal-panel"
        role="dialog"
        aria-modal="true"
        aria-label="单条记忆详情"
        onClick={(e) => e.stopPropagation()}
      >
        <header className="nisoo-modal-head">
          <h3>单条记忆详情与溯源</h3>
          <button type="button" className="muse-icon-circle-sm" aria-label="关闭记忆详情" onClick={onClose}>
            <X size={16} />
          </button>
        </header>
        {showSkeleton ? <UiSkeleton lines={3} /> : null}
        {error ? <p className="nisoo-receipt-err" role="alert">{error}</p> : null}
        <div className="nisoo-modal-meta">
          <span>编号：{target.id}</span>
          <span>角色：{target.personaId}</span>
          <span>来源：{record?.source || '自动/手动确认'}</span>
          {record?.updatedAt ? <span>更新：{new Date(record.updatedAt).toLocaleString('zh-CN')}</span> : null}
        </div>
        <label className="nisoo-field">
          <span>分类</span>
          <select value={kind} onChange={(e) => setKind(e.target.value)} disabled={saving}>
            <option value="fact">事实</option>
            <option value="preference">偏好</option>
            <option value="rule">长期约定</option>
            <option value="episode">经历</option>
          </select>
        </label>
        <label className="nisoo-field">
          <span>记忆内容</span>
          <textarea
            rows={4}
            value={content}
            onChange={(e) => setContent(e.target.value)}
            disabled={saving}
          />
        </label>
        <footer className="nisoo-modal-actions">
          <UiPopconfirm
            tone="danger"
            title="彻底删除这条记忆？"
            description="删除后写入防复活墓碑，不再召回且不可恢复。"
            confirmLabel="彻底删除"
            cancelLabel="取消"
            disabled={saving}
            onConfirm={() => void handleDelete()}
            trigger={
              <button type="button" className="muse-goal-btn-ghost is-danger" disabled={saving}>
                <Trash2 size={14} /> 彻底删除
              </button>
            }
          />
          <div className="nisoo-modal-actions-right">
            <button type="button" className="muse-goal-btn-ghost" disabled={saving} onClick={onClose}>
              取消
            </button>
            <button type="button" className="muse-goal-btn-primary" disabled={saving || !content.trim()} onClick={() => void handleSave()}>
              保存修改
            </button>
          </div>
        </footer>
      </div>
    </div>
  );
}
