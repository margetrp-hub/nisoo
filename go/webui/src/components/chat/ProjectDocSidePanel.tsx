import {
  Bold,
  Check,
  Eye,
  FileText,
  Heading1,
  Heading2,
  Heading3,
  History,
  Italic,
  List,
  ListOrdered,
  Pencil,
  RotateCcw,
  Save,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '../../lib/api';
import { MarkdownText } from '../MarkdownText';

export type ProjectDocTarget = {
  projectId: string;
  projectName?: string;
  path: string;
  initialContent?: string;
};

type SnapshotInfo = {
  snapshotId: string;
  docPath: string;
  createdAt: string;
  sizeBytes: number;
};

/**
 * Right-side Markdown Document Viewer & Editor drawer (inspired by Muse doc split pane).
 * Clicking any MD preview card or after saving via "沉淀到项目" opens this live pane.
 */
export const ProjectDocSidePanel = memo(function ProjectDocSidePanel({
  target,
  onClose,
  onSaved,
}: {
  target: ProjectDocTarget | null;
  onClose: () => void;
  onSaved?: (projectId: string, docPath: string) => void;
}) {
  const [content, setContent] = useState('');
  const [savedContent, setSavedContent] = useState('');
  const [snapshots, setSnapshots] = useState<SnapshotInfo[]>([]);
  const [mode, setMode] = useState<'preview' | 'edit'>('preview');
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const loadDoc = useCallback(async (t: ProjectDocTarget, signal?: AbortSignal) => {
    setLoading(true);
    setError('');
    try {
      const res = await apiRequest<{ content?: string; snapshots?: SnapshotInfo[] }>(
        `/api/v1/projects/${encodeURIComponent(t.projectId)}/docs?file=${encodeURIComponent(t.path)}`,
        { signal },
      );
      if (signal?.aborted) return;
      const body = res.content ?? t.initialContent ?? '';
      setContent(body);
      setSavedContent(body);
      setSnapshots(res.snapshots || []);
    } catch (err) {
      if (!signal?.aborted) {
        if (t.initialContent) {
          setContent(t.initialContent);
          setSavedContent(t.initialContent);
        } else {
          setError(err instanceof Error ? err.message : '读取项目文档失败');
        }
      }
    } finally {
      if (!signal?.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!target) return;
    const ctrl = new AbortController();
    setMode('preview');
    setHistoryOpen(false);
    setNotice('');
    void loadDoc(target, ctrl.signal);
    return () => ctrl.abort();
  }, [loadDoc, target]);

  if (!target) return null;

  const dirty = content !== savedContent;
  const docTitle = target.path.split(/[\\/]/).pop()?.replace(/\.md$/i, '') || target.path;

  const insertFormat = (prefix: string, suffix = '') => {
    setMode('edit');
    requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (!el) return;
      const start = el.selectionStart ?? content.length;
      const end = el.selectionEnd ?? content.length;
      const selected = content.slice(start, end) || '文本';
      const next = content.slice(0, start) + prefix + selected + suffix + content.slice(end);
      setContent(next);
      requestAnimationFrame(() => {
        el.focus();
        el.setSelectionRange(start + prefix.length, start + prefix.length + selected.length);
      });
    });
  };

  const handleSave = async () => {
    setSaving(true);
    setError('');
    try {
      await apiRequest(`/api/v1/projects/${encodeURIComponent(target.projectId)}/docs`, {
        method: 'PUT',
        body: JSON.stringify({ path: target.path, content }),
      });
      setSavedContent(content);
      setNotice('已保存到项目文档并生成版本快照');
      void loadDoc(target);
      onSaved?.(target.projectId, target.path);
    } catch (err) {
      setError(err instanceof Error ? err.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const handleRollback = async (snapshotId: string) => {
    setSaving(true);
    setError('');
    try {
      await apiRequest(`/api/v1/projects/${encodeURIComponent(target.projectId)}/docs/rollback`, {
        method: 'POST',
        body: JSON.stringify({ path: target.path, snapshotId }),
      });
      setHistoryOpen(false);
      setNotice('已恢复到所选快照版本');
      await loadDoc(target);
      onSaved?.(target.projectId, target.path);
    } catch (err) {
      setError(err instanceof Error ? err.message : '回滚失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <aside className="nisoo-doc-pane" aria-label={`项目文档：${docTitle}`}>
      <header className="nisoo-doc-pane-head">
        <div className="nisoo-doc-pane-title">
          <FileText size={15} />
          <strong title={target.path}>{docTitle}</strong>
          {target.projectName ? <span className="nisoo-pill-badge">{target.projectName}</span> : null}
        </div>

        <div className="nisoo-doc-pane-ops">
          <button
            type="button"
            className="nisoo-soft-pill-sm"
            onClick={() => setMode((m) => (m === 'preview' ? 'edit' : 'preview'))}
          >
            {mode === 'preview' ? <><Pencil size={12} /> 编辑</> : <><Eye size={12} /> 预览</>}
          </button>
          {snapshots.length > 0 ? (
            <button
              type="button"
              className="nisoo-soft-pill-sm"
              aria-expanded={historyOpen}
              onClick={() => setHistoryOpen((v) => !v)}
              title="查看历史快照与回滚"
            >
              <History size={12} /> 快照（{snapshots.length}）
            </button>
          ) : null}
          {dirty ? (
            <button
              type="button"
              className="nisoo-primary-pill-sm"
              disabled={saving}
              onClick={() => void handleSave()}
            >
              {saving ? '保存中…' : <><Save size={12} /> 保存</>}
            </button>
          ) : null}
          <button type="button" className="nisoo-icon-circle-sm" onClick={onClose} aria-label="关闭文档面板">
            <X size={14} />
          </button>
        </div>
      </header>

      {mode === 'edit' ? (
        <div className="nisoo-doc-pane-subbar" role="toolbar" aria-label="文档格式工具">
          <button type="button" title="加粗" onClick={() => insertFormat('**', '**')}><Bold size={13.5} /></button>
          <button type="button" title="斜体" onClick={() => insertFormat('*', '*')}><Italic size={13.5} /></button>
          <button type="button" title="一级标题" onClick={() => insertFormat('\n# ')}><Heading1 size={13.5} /></button>
          <button type="button" title="二级标题" onClick={() => insertFormat('\n## ')}><Heading2 size={13.5} /></button>
          <button type="button" title="三级标题" onClick={() => insertFormat('\n### ')}><Heading3 size={13.5} /></button>
          <button type="button" title="无序列表" onClick={() => insertFormat('\n- ')}><List size={13.5} /></button>
          <button type="button" title="有序列表" onClick={() => insertFormat('\n1. ')}><ListOrdered size={13.5} /></button>
        </div>
      ) : null}

      {notice ? <div className="nisoo-settings-alert is-ok" style={{ margin: '8px 16px 0' }}><Check size={12} /> {notice}</div> : null}
      {error ? <div className="nisoo-settings-alert is-err" style={{ margin: '8px 16px 0' }}>{error}</div> : null}

      {historyOpen && snapshots.length > 0 ? (
        <div className="nisoo-doc-pane-snaps">
          {snapshots.slice(0, 8).map((s) => (
            <div key={s.snapshotId} className="nisoo-doc-snap-row">
              <span>{s.createdAt.replace('T', ' ').slice(0, 19)}</span>
              <button type="button" className="nisoo-soft-pill-sm" disabled={saving} onClick={() => void handleRollback(s.snapshotId)}>
                <RotateCcw size={11.5} /> 恢复此版
              </button>
            </div>
          ))}
        </div>
      ) : null}

      <div className="nisoo-doc-pane-body">
        {loading ? (
          <div className="nisoo-tp-empty">正在读取文档…</div>
        ) : mode === 'edit' ? (
          <textarea
            ref={textareaRef}
            className="nisoo-doc-pane-editor"
            value={content}
            onChange={(e) => setContent(e.target.value)}
            placeholder="在此编辑 Markdown 文档…"
          />
        ) : (
          <div className="nisoo-doc-pane-preview">
            <MarkdownText text={content || '（空文档，点击右上角「编辑」开始撰写）'} />
          </div>
        )}
      </div>
    </aside>
  );
});
