import { Check, Maximize2, Minus, Send, ShieldAlert, X, XCircle } from 'lucide-react';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { apiRequest } from '../lib/api';
import {
  closeDesktopWindow,
  showDesktopPetMenu,
  type PetDisplayMode,
  setDesktopPetDisplayMode,
} from '../lib/desktopBridge';
import type { BridgeApprovalNotice } from './chat/useCompanionEvents';
import './pet-mode.css';

const DEFAULT_PET_AVATAR = '/avatars/default-poster.jpg';

export function PetModeOverlay({
  personaName,
  moodLabel,
  displayMode = 'medallion',
  isSpeaking,
  isListening,
  statusText,
  fallbackVideoUrl,
  fallbackImageUrl,
  latestBubble,
  pendingApproval,
  sending,
  onDisplayModeChange,
  onDismissBubble,
  onApproveDismiss,
  onSendQuickMessage,
  onDropFiles,
  onExpandWorkspace,
}: {
  personaId: string;
  personaName: string;
  moodLabel: string;
  moodCode?: string;
  displayMode?: Exclude<PetDisplayMode, 'off'>;
  speakingLevel: number;
  isSpeaking: boolean;
  isListening?: boolean;
  statusText?: string;
  fallbackVideoUrl?: string;
  fallbackImageUrl?: string;
  foregroundSenseEnabled: boolean;
  latestBubble: { title: string; text: string } | null;
  pendingApproval: BridgeApprovalNotice | null;
  sending: boolean;
  onDisplayModeChange?: (mode: Exclude<PetDisplayMode, 'off'>) => void;
  onDismissBubble: () => void;
  onApproveDismiss: () => void;
  onSendQuickMessage: (text: string) => Promise<void> | void;
  onDropFiles?: (files: FileList) => void;
  onExpandWorkspace: () => void;
}) {
  const [quickInput, setQuickInput] = useState('');
  const [approving, setApproving] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [videoFailed, setVideoFailed] = useState(false);
  const [imgFailed, setImgFailed] = useState(false);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useLayoutEffect(() => {
    document.documentElement.classList.add('nisoo-pet-transparent');
    return () => {
      document.documentElement.classList.remove('nisoo-pet-transparent');
    };
  }, []);

  useEffect(() => {
    setVideoFailed(false);
    setImgFailed(false);
  }, [fallbackVideoUrl, fallbackImageUrl]);

  const switchMode = (next: Exclude<PetDisplayMode, 'off'>) => {
    onDisplayModeChange?.(next);
    void setDesktopPetDisplayMode(next);
  };

  const expandFullApp = () => {
    void setDesktopPetDisplayMode('off');
    onExpandWorkspace();
  };

  const handleApproval = async (allow: boolean) => {
    if (!pendingApproval?.jobId) {
      onApproveDismiss();
      return;
    }
    setApproving(true);
    try {
      await apiRequest('/api/v1/workbench/bridge-approve', {
        method: 'POST',
        body: JSON.stringify({
          jobId: pendingApproval.jobId,
          allow,
          note: allow ? '桌宠悬浮窗就地批准' : '桌宠悬浮窗驳回',
        }),
      });
      onApproveDismiss();
    } finally {
      setApproving(false);
    }
  };

  const avatarSrc = !imgFailed && fallbackImageUrl ? fallbackImageUrl : DEFAULT_PET_AVATAR;
  const showVideo = Boolean(fallbackVideoUrl && !videoFailed);
  const hasUnread = Boolean(latestBubble || pendingApproval);
  const busy = sending || isSpeaking || isListening;

  const renderAvatarMedia = () =>
    showVideo ? (
      <video
        src={fallbackVideoUrl}
        poster={avatarSrc}
        autoPlay
        loop
        muted
        playsInline
        onError={() => setVideoFailed(true)}
      />
    ) : (
      <img
        src={avatarSrc}
        alt={`${personaName} 桌宠形象`}
        draggable={false}
        onError={() => setImgFailed(true)}
      />
    );

  return (
    <div
      className={`nisoo-pet-root is-${displayMode}${dragOver ? ' is-drag-over' : ''}`}
      onContextMenu={(e) => {
        if (e.target instanceof HTMLInputElement) return;
        e.preventDefault();
        void showDesktopPetMenu();
      }}
      onDragOver={(e) => {
        e.preventDefault();
        if (!dragOver) setDragOver(true);
      }}
      onDragLeave={() => setDragOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragOver(false);
        if (e.dataTransfer.files?.length) {
          onDropFiles?.(e.dataTransfer.files);
          expandFullApp();
        }
      }}
    >
      {displayMode === 'head' ? (
        <div className="nisoo-pet-head-wrap">
          <div
            role="button"
            tabIndex={0}
            className={`nisoo-pet-head-orb${hasUnread ? ' has-unread' : ''}`}
            title={`${personaName}（单击展开桌宠圆章 · 双击打开主窗口 · 按住拖动）`}
            aria-label={`${personaName} 极简小头悬浮球`}
            onClick={() => switchMode(hasUnread ? 'expanded' : 'medallion')}
            onDoubleClick={(e) => {
              e.stopPropagation();
              expandFullApp();
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                switchMode('medallion');
              }
            }}
          >
            <div className="nisoo-pet-head-inner">{renderAvatarMedia()}</div>
            <span
              className={`nisoo-pet-head-dot${busy ? ' is-busy' : ''}`}
              aria-hidden="true"
            />
          </div>
        </div>
      ) : (
        <>
          <div className="nisoo-pet-medallion-wrap">
            <span
              className={`nisoo-pet-top-dot${busy ? ' is-speaking' : ''}`}
              title={statusText || moodLabel || '陪着你'}
              aria-hidden="true"
            />

            <div className="nisoo-pet-hover-ops">
              <button
                type="button"
                className="nisoo-pet-corner-btn"
                onClick={expandFullApp}
                title="展开 Nisoo 完整窗口"
                aria-label="展开完整窗口"
              >
                <Maximize2 size={12} />
              </button>
              <button
                type="button"
                className="nisoo-pet-corner-btn is-close"
                onClick={() => void closeDesktopWindow()}
                title="关闭窗口"
                aria-label="关闭桌宠"
              >
                <X size={12} />
              </button>
            </div>

            <div
              className="nisoo-pet-circle"
              onDoubleClick={expandFullApp}
              title={`双击展开完整窗口 · 拖放图片或文件给${personaName} · 按住拖动位置`}
            >
              {renderAvatarMedia()}
            </div>

            <div className="nisoo-pet-pill" role="toolbar" aria-label="桌宠快捷控制">
              <button
                type="button"
                className="nisoo-pet-pill-main"
                onClick={() => {
                  const next = displayMode === 'expanded' ? 'medallion' : 'expanded';
                  switchMode(next);
                  if (next === 'expanded') {
                    window.setTimeout(() => inputRef.current?.focus(), 60);
                  }
                }}
                title={displayMode === 'expanded' ? '收起快聊输入框' : `和${personaName}快速说一句`}
              >
                <span className="nisoo-pet-spark" aria-hidden="true">✦</span>
                <span>{personaName || '未选择角色'}</span>
              </button>
              <span className="nisoo-pet-pill-divider" aria-hidden="true" />
              <button
                type="button"
                className="nisoo-pet-pill-fold"
                onClick={() => switchMode('head')}
                title="收拢为极简小头悬浮球"
                aria-label="收拢为小头悬浮球"
              >
                <Minus size={13} strokeWidth={2.2} />
              </button>
            </div>
          </div>

          {displayMode === 'expanded' ? (
            <div className="nisoo-pet-drawer">
              {pendingApproval ? (
                <div className="nisoo-pet-bubble-card">
                  <strong style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
                    <ShieldAlert size={12} />
                    <span>{pendingApproval.title}</span>
                  </strong>
                  <p>{pendingApproval.text}</p>
                  <div className="nisoo-pet-approve-row">
                    <button type="button" disabled={approving} onClick={() => void handleApproval(true)}>
                      <Check size={11} /> 批准
                    </button>
                    <button type="button" disabled={approving} onClick={() => void handleApproval(false)}>
                      <XCircle size={11} /> 驳回
                    </button>
                  </div>
                </div>
              ) : latestBubble ? (
                <div className="nisoo-pet-bubble-card" onClick={onDismissBubble} title="点击收起气泡">
                  <strong>{latestBubble.title}</strong>
                  <p>{latestBubble.text}</p>
                </div>
              ) : null}

              <form
                className="nisoo-pet-quick-form"
                onSubmit={(e) => {
                  e.preventDefault();
                  const trimmed = quickInput.trim();
                  if (!trimmed || sending) return;
                  setQuickInput('');
                  void onSendQuickMessage(trimmed);
                }}
              >
                <input
                  ref={inputRef}
                  type="text"
                  value={quickInput}
                  onChange={(e) => setQuickInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                    if (e.key === 'Escape') {
                      switchMode('medallion');
                    }
                  }}
                  placeholder={sending ? '思考中…' : `跟${personaName}说一句…`}
                  disabled={sending}
                />
                <button type="submit" disabled={sending || !quickInput.trim()} aria-label="发送">
                  <Send size={13} />
                </button>
              </form>
            </div>
          ) : null}
        </>
      )}
    </div>
  );
}
