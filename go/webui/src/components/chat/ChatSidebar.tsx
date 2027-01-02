import { createScrollRestoration } from '@ai-design-system/effects';
import { UiEmptyState } from '@ai-design-system/react';
import {
  Check,
  PanelLeftClose,
  Pencil,
  Pin,
  Plus,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { memo, useEffect, useRef, useState } from 'react';
import type { CompanionSession } from './types';

export const ChatSidebar = memo(function ChatSidebar({
  sessions,
  activeSessionId,
  sessionQuery,
  sending,
  desktopMode = false,
  onCollapse,
  onQueryChange,
  onCreateNewSession,
  onOpenSession,
  onTogglePin,
  onRenameSession,
  onDeleteSession,
}: {
  sessions: CompanionSession[];
  activeSessionId: string;
  sessionQuery: string;
  sending: boolean;
  desktopMode?: boolean;
  onCollapse?: () => void;
  onQueryChange: (q: string) => void;
  onCreateNewSession: () => Promise<string | void> | void;
  onOpenSession: (id: string) => Promise<void> | void;
  onTogglePin: (sess: CompanionSession) => Promise<void> | void;
  onRenameSession?: (id: string, title: string) => Promise<boolean | void> | void;
  onDeleteSession: (id: string) => Promise<void> | void;
}) {
  const [confirmDeleteId, setConfirmDeleteId] = useState('');
  const [editingId, setEditingId] = useState('');
  const [editingTitle, setEditingTitle] = useState('');
  const listScrollRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const el = listScrollRef.current;
    if (!el) return;
    const restorer = createScrollRestoration({ storageKey: 'nisoo:chat-sidebar-scroll:v1' });
    restorer.restore('sessions', el);
    return () => {
      restorer.save('sessions', el);
    };
  }, [sessions.length]);
  useEffect(() => {
    if (!confirmDeleteId) return;
    const timer = window.setTimeout(() => setConfirmDeleteId(''), 3200);
    return () => window.clearTimeout(timer);
  }, [confirmDeleteId]);

  const commitRename = async (sessId: string) => {
    const trimmed = editingTitle.trim();
    setEditingId('');
    if (trimmed && onRenameSession) {
      await onRenameSession(sessId, trimmed);
    }
  };

  const trimmedQuery = sessionQuery.trim();

  return (
    <aside className="assistant-session-sidebar nisoo-sidechat-panel" aria-label="历史对话">
      <header className={`sidechat-head${desktopMode ? ' is-desktop-drag' : ''}`}>
        <label className="sidechat-search">
          <Search size={14} aria-hidden="true" />
          <input
            type="search"
            value={sessionQuery}
            onChange={(e) => onQueryChange(e.target.value)}
            onKeyDown={(e) => {
              if (!e.nativeEvent.isComposing && e.key === 'Escape' && sessionQuery) {
                e.stopPropagation();
                onQueryChange('');
              }
            }}
            placeholder="搜索历史对话"
            aria-label="搜索历史对话"
          />
        </label>

        <button type="button" className="sidechat-more-btn" onClick={onCollapse} title="收起历史对话" aria-label="收起历史对话">
          <PanelLeftClose size={16} />
        </button>
      </header>

      <div className="sidechat-body">
        {!sessions.length ? (
          <div className="sidechat-empty">
            <UiEmptyState
              illustration={trimmedQuery ? 'search' : 'empty'}
              title={trimmedQuery ? `未找到「${trimmedQuery}」` : '发起新对话'}
              description={trimmedQuery ? '换个关键词试试，或清空筛选。' : '按主题整理对话，随时切换专注上下文。'}
            >
              <div style={{ display: 'flex', gap: 8, justifyContent: 'center', flexWrap: 'wrap' }}>
                {trimmedQuery ? (
                  <button
                    type="button"
                    className="sidechat-new-pill"
                    onClick={() => onQueryChange('')}
                  >
                    清空筛选
                  </button>
                ) : null}
                <button
                  type="button"
                  className="sidechat-new-pill"
                  onClick={() => void onCreateNewSession()}
                  disabled={sending}
                >
                  新对话
                </button>
              </div>
            </UiEmptyState>
          </div>
        ) : (
          <>
            <div className="sidechat-list-bar">
              <span>对话 ({sessions.length})</span>
              <button
                type="button"
                className="sidechat-mini-new"
                onClick={() => void onCreateNewSession()}
                disabled={sending}
              >
                <Plus size={12} />
                <span>新对话</span>
              </button>
            </div>
            <div className="session-list-scroll sidechat-list-scroll" ref={listScrollRef}>
              {sessions.map((sess) => {
                const isEditing = editingId === sess.id;
                const isConfirmingDelete = confirmDeleteId === sess.id;
                return (
                  <div key={sess.id} className={`assistant-session-item ${sess.id === activeSessionId ? 'is-active' : ''}`}>
                    {isEditing ? (
                      <form
                        className="session-item-rename"
                        onSubmit={(e) => {
                          e.preventDefault();
                          void commitRename(sess.id);
                        }}
                      >
                        <input
                          type="text"
                          value={editingTitle}
                          autoFocus
                          maxLength={60}
                          aria-label="编辑对话标题"
                          onChange={(e) => setEditingTitle(e.target.value)}
                          onBlur={() => void commitRename(sess.id)}
                          onKeyDown={(e) => {
                            if (!e.nativeEvent.isComposing && e.key === 'Escape') {
                              e.preventDefault();
                              setEditingId('');
                            }
                          }}
                        />
                        <button type="submit" title="保存标题" aria-label="保存标题"><Check size={12} /></button>
                        <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => setEditingId('')} title="取消" aria-label="取消重命名"><X size={12} /></button>
                      </form>
                    ) : (
                      <>
                        <button
                          type="button"
                          className="session-item-main"
                          onClick={() => void onOpenSession(sess.id)}
                          onDoubleClick={() => {
                            if (!onRenameSession) return;
                            setEditingId(sess.id);
                            setEditingTitle(sess.title || '新对话');
                          }}
                        >
                          <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                            {sess.pinned ? <Pin size={11} /> : null}
                            <span>{sess.title || '新对话'}</span>
                          </strong>
                          <small>{sess.lastMessagePreview || `${sess.messageCount} 条消息`}</small>
                        </button>
                        <div className={`session-item-ops${isConfirmingDelete ? ' is-confirming' : ''}`}>
                          {!isConfirmingDelete ? (
                            <>
                              {onRenameSession ? (
                                <button
                                  type="button"
                                  onClick={() => {
                                    setEditingId(sess.id);
                                    setEditingTitle(sess.title || '新对话');
                                  }}
                                  title="重命名对话"
                                  aria-label="重命名对话"
                                >
                                  <Pencil size={12} />
                                </button>
                              ) : null}
                              <button type="button" onClick={() => void onTogglePin(sess)} title={sess.pinned ? '取消置顶' : '置顶'} aria-label={sess.pinned ? '取消置顶' : '置顶'}>
                                <Pin size={12} />
                              </button>
                              <button
                                type="button"
                                onClick={() => setConfirmDeleteId(sess.id)}
                                title="删除对话"
                                aria-label="删除对话"
                              >
                                <Trash2 size={12} />
                              </button>
                            </>
                          ) : (
                            <button
                              type="button"
                              className="session-delete-confirm-pill"
                              onClick={() => {
                                setConfirmDeleteId('');
                                void onDeleteSession(sess.id);
                              }}
                              title="再次点击确认永久删除"
                            >
                              确认删
                            </button>
                          )}
                        </div>
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          </>
        )}
      </div>
    </aside>
  );
});
