import {
  Bell,
  FolderOpen,
  Home,
  MessageCircle,
  MessageSquarePlus,
  Pin,
  Search,
  SlidersHorizontal,
  Trash2,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type { CompanionSession, MuseWorkspaceTab } from './types';

function useModalDialogSync(
  dialogRef: React.RefObject<HTMLDialogElement | null>,
  open: boolean,
  onClose: () => void,
) {
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (open) {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [dialogRef, open]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    const handleClose = () => {
      onCloseRef.current();
    };
    const handleCancel = (ev: Event) => {
      ev.preventDefault();
      if (dialog.open) dialog.close();
      onCloseRef.current();
    };
    dialog.addEventListener('close', handleClose);
    dialog.addEventListener('cancel', handleCancel);

    // 兜底不支持 closedby="any" 的旧浏览器：按压与抬起均落在内容框外时关闭
    let pressedOutside = false;
    const isOutside = (ev: PointerEvent) => {
      const sheet = dialog.firstElementChild;
      if (!sheet) return false;
      const r = sheet.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onPointerDown = (ev: PointerEvent) => {
      pressedOutside = isOutside(ev);
    };
    const onPointerUp = (ev: PointerEvent) => {
      if (pressedOutside && isOutside(ev) && dialog.open) {
        dialog.close();
      }
      pressedOutside = false;
    };

    dialog.addEventListener('pointerdown', onPointerDown);
    dialog.addEventListener('pointerup', onPointerUp);

    return () => {
      dialog.removeEventListener('close', handleClose);
      dialog.removeEventListener('cancel', handleCancel);
      dialog.removeEventListener('pointerdown', onPointerDown);
      dialog.removeEventListener('pointerup', onPointerUp);
    };
  }, [dialogRef]);
}

export const MuseNavDrawerDialog = memo(function MuseNavDrawerDialog({
  open,
  onOpenChange,
  sessions,
  activeSessionId,
  sessionQuery,
  workspaceTab,
  sending = false,
  onQueryChange,
  onCreateNewSession,
  onOpenSession,
  onTogglePin,
  onDeleteSession,
  onSelectWorkspaceTab,
  onPersonas,
  onOpenPreferences,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  sessions: CompanionSession[];
  activeSessionId: string;
  sessionQuery: string;
  workspaceTab: MuseWorkspaceTab;
  sending?: boolean;
  onQueryChange: (q: string) => void;
  onCreateNewSession: () => Promise<string | void> | void;
  onOpenSession: (id: string) => Promise<void> | void;
  onTogglePin: (sess: CompanionSession) => Promise<void> | void;
  onDeleteSession: (id: string) => Promise<void> | void;
  onSelectWorkspaceTab: (tab: MuseWorkspaceTab) => void;
  onPersonas: () => void;
  onOpenPreferences: () => void;
}) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState('');
  const handleClose = useCallback(() => onOpenChange(false), [onOpenChange]);
  useModalDialogSync(dialogRef, open, handleClose);

  useEffect(() => {
    if (!confirmDeleteId) return;
    const timer = window.setTimeout(() => setConfirmDeleteId(''), 3200);
    return () => window.clearTimeout(timer);
  }, [confirmDeleteId]);

  return (
    <dialog
      ref={dialogRef}
      className="nisoo-modal-drawer"
      id="nisoo-mobile-nav-dialog"
      aria-label="对话与功能导航"
    >
      {open ? (
      <div className="nisoo-modal-drawer-sheet">
        <div className="nisoo-drawer-head">
          <strong>会话与导航</strong>
          <button
            type="button"
            className="nisoo-icon-circle-sm"
            onClick={() => onOpenChange(false)}
            aria-label="关闭导航抽屉"
            autoFocus
          >
            <X size={16} />
          </button>
        </div>

        <button
          type="button"
          className="nisoo-new-chat-pill"
          disabled={sending}
          onClick={() => {
            onSelectWorkspaceTab('chat');
            void onCreateNewSession();
            onOpenChange(false);
          }}
        >
          <MessageSquarePlus size={15} />
          <span>开启新对话</span>
        </button>

        <div className="nisoo-drawer-quick-nav">
          <button
            type="button"
            className={workspaceTab === 'chat' ? 'is-active' : ''}
            onClick={() => {
              onSelectWorkspaceTab('chat');
              onOpenChange(false);
            }}
          >
            <MessageCircle size={14} /> 对话
          </button>
          <button
            type="button"
            className={workspaceTab === 'space' ? 'is-active' : ''}
            onClick={() => {
              onSelectWorkspaceTab('space');
              onOpenChange(false);
            }}
          >
            <FolderOpen size={14} /> 资料与文件
          </button>
          <button
            type="button"
            className={workspaceTab === 'homestead' ? 'is-active' : ''}
            onClick={() => {
              onSelectWorkspaceTab('homestead');
              onOpenChange(false);
            }}
          >
            <Home size={14} /> 家园
          </button>
          <button
            type="button"
            className={workspaceTab === 'goals' ? 'is-active' : ''}
            onClick={() => {
              onSelectWorkspaceTab('goals');
              onOpenChange(false);
            }}
          >
            <Bell size={14} /> 目标
          </button>
        </div>

        <label className="nisoo-drawer-search">
          <Search size={14} aria-hidden="true" />
          <input
            type="search"
            value={sessionQuery}
            onChange={(e) => onQueryChange(e.target.value)}
            placeholder="搜索历史对话…"
            aria-label="搜索历史对话"
          />
        </label>

        <div className="nisoo-drawer-sessions">
          {!sessions.length ? (
            <p className="nisoo-muted-hint">还没有历史对话，开始聊第一句吧。</p>
          ) : (
            sessions.map((sess) => (
              <div
                key={sess.id}
                className={`nisoo-session-row${sess.id === activeSessionId ? ' is-active' : ''}`}
              >
                <button
                  type="button"
                  className="nisoo-session-row-main"
                  onClick={() => {
                    onSelectWorkspaceTab('chat');
                    void onOpenSession(sess.id);
                    onOpenChange(false);
                  }}
                >
                  <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}>
                    {sess.pinned ? <Pin size={11} /> : null}
                    <span>{sess.title || '新对话'}</span>
                  </strong>
                  <small>{sess.lastMessagePreview || `${sess.messageCount} 条消息`}</small>
                </button>
                <div className="nisoo-session-row-ops">
                  <button
                    type="button"
                    onClick={() => void onTogglePin(sess)}
                    title={sess.pinned ? '取消置顶' : '置顶'}
                    aria-label={sess.pinned ? '取消置顶' : '置顶'}
                  >
                    <Pin size={12} />
                  </button>
                  {confirmDeleteId === sess.id ? (
                    <button
                      type="button"
                      className="session-delete-confirm-pill"
                      onClick={() => {
                        setConfirmDeleteId('');
                        void onDeleteSession(sess.id);
                      }}
                    >
                      确认删
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setConfirmDeleteId(sess.id)}
                      title="删除对话"
                      aria-label="删除对话"
                    >
                      <Trash2 size={12} />
                    </button>
                  )}
                </div>
              </div>
            ))
          )}
        </div>

        <div className="nisoo-drawer-footer">
          <button
            type="button"
            className="nisoo-soft-btn"
            style={{ width: '100%' }}
            onClick={() => {
              onOpenChange(false);
              onOpenPreferences();
            }}
          >
            <SlidersHorizontal size={14} /> 设置
          </button>
        </div>
      </div>
      ) : null}
    </dialog>
  );
});

export const MuseBottomSheetDialog = memo(function MuseBottomSheetDialog({
  open,
  onOpenChange,
  ariaLabel = '角色形象卡与任务详情',
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  ariaLabel?: string;
  children: ReactNode;
}) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const surfaceRef = useRef<HTMLDivElement | null>(null);
  const touchStartYRef = useRef<number | null>(null);
  const dragOffsetRef = useRef(0);

  const resetDragSurface = useCallback(() => {
    dragOffsetRef.current = 0;
    const surface = surfaceRef.current;
    if (surface) {
      surface.style.transform = '';
      surface.style.transition = '';
    }
  }, []);

  const handleClose = useCallback(() => {
    resetDragSurface();
    onOpenChange(false);
  }, [onOpenChange, resetDragSurface]);

  useModalDialogSync(dialogRef, open, handleClose);

  const handleTouchStart = (ev: React.TouchEvent<HTMLDivElement>) => {
    touchStartYRef.current = ev.touches[0]?.clientY ?? null;
    resetDragSurface();
  };

  const handleTouchMove = (ev: React.TouchEvent<HTMLDivElement>) => {
    if (touchStartYRef.current === null) return;
    const delta = (ev.touches[0]?.clientY ?? touchStartYRef.current) - touchStartYRef.current;
    if (delta > 0) {
      const clamped = Math.min(delta, 240);
      dragOffsetRef.current = clamped;
      const surface = surfaceRef.current;
      if (surface) {
        surface.style.transition = 'none';
        surface.style.transform = `translateY(${clamped}px)`;
      }
    }
  };

  const handleTouchEnd = () => {
    const offset = dragOffsetRef.current;
    touchStartYRef.current = null;
    resetDragSurface();
    if (offset > 72) {
      onOpenChange(false);
    }
  };

  return (
    <dialog
      ref={dialogRef}
      className="nisoo-bottom-sheet"
      aria-label={ariaLabel}
    >
      <div
        ref={surfaceRef}
        className="nisoo-bottom-sheet-surface"
      >
        <div
          className="nisoo-sheet-grabber-bar"
          onTouchStart={handleTouchStart}
          onTouchMove={handleTouchMove}
          onTouchEnd={handleTouchEnd}
          onTouchCancel={handleTouchEnd}
        >
          <span className="nisoo-sheet-grabber" />
        </div>
        <div className="nisoo-bottom-sheet-scroll">
          {open ? children : null}
        </div>
      </div>
    </dialog>
  );
});
