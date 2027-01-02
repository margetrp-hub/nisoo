import { UiVoiceWaveBar } from '@ai-design-system/react';
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Home, MoreHorizontal, PhoneOff, Sparkles } from 'lucide-react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import type { AvatarPackInfo, PresenceMeta } from '../stage/avatarPackApi';
import { NisooLivingAvatar } from './NisooLivingAvatar';
import { useSpeakingLevel } from './speakingLevelStore';

export type FloatingTurnAnchor = {
  id: string;
  label: string;
  isPending?: boolean;
};

const CALL_WAVE_WEIGHTS = [0.28, 0.56, 0.88, 0.64, 1, 0.72, 0.9, 0.48, 0.66, 0.34] as const;

const InlineFloatingVoiceWave = memo(function InlineFloatingVoiceWave({
  active,
  label,
  onHangup,
}: {
  active: boolean;
  label: string;
  onHangup: () => void;
}) {
  const speakingLevel = useSpeakingLevel(true);
  const levels = useMemo(() => {
    const scale = 0.3 + Math.min(1, Math.max(0, speakingLevel)) * 0.9;
    return CALL_WAVE_WEIGHTS.map((w) => Math.min(1, Math.max(0.14, w * scale)));
  }, [speakingLevel]);

  return (
    <div className="nisoo-float-call-box" role="status" aria-label="语音通话控制">
      <UiVoiceWaveBar
        active={active}
        levels={levels}
        label={label}
        className="nisoo-float-call-wave"
      />
      <button
        type="button"
        className="nisoo-float-hangup-btn"
        onClick={onHangup}
        aria-label="挂断语音通话"
      >
        <PhoneOff size={12} aria-hidden="true" />
        <span>挂断通话</span>
      </button>
    </div>
  );
});

export type FloatingCompanionCardProps = {
  collapsed: boolean;
  onToggleCollapsed: () => void;
  personaName: string;
  imageUrl?: string;
  videoUrl?: string;
  states?: AvatarPackInfo['states'];
  hasLive2D?: boolean;
  live2dInfo?: AvatarPackInfo['live2d'];
  presence: PresenceMeta;
  speechHint: string;
  vadHint?: string;
  pendingCount?: number;
  connected?: boolean;
  sending?: boolean;
  isSpeaking?: boolean;
  isListening?: boolean;
  callMode?: boolean;
  messageCount?: number;
  turnAnchors?: FloatingTurnAnchor[];
  onToggleCall: () => void;
  onOpenHomestead: () => void;
  onTogglePresence: () => void;
  onOpenPersonaDetails: () => void;
  onOpenBoard?: () => void;
  onJumpAnchor?: (anchorId: string) => void;
  onJumpTop?: () => void;
  onJumpBottom?: () => void;
};

/**
 * Floating upper-right companion presence widget docked inside the unified
 * chat canvas: smart speech bubble (approval whisper / live voice hint),
 * living avatar with live dot, inline voice call wavebox, quiet
 * `通话 · 家园 · 沉浸` links, collapse toggle, and real turn-anchor navigation.
 */
export const FloatingCompanionCard = memo(function FloatingCompanionCard({
  collapsed,
  onToggleCollapsed,
  personaName,
  imageUrl,
  videoUrl,
  states,
  hasLive2D = false,
  live2dInfo,
  presence,
  speechHint,
  vadHint = '',
  pendingCount = 0,
  connected = true,
  sending = false,
  isSpeaking = false,
  isListening = false,
  callMode = false,
  messageCount = 0,
  turnAnchors = [],
  onToggleCall,
  onOpenHomestead,
  onTogglePresence,
  onOpenPersonaDetails,
  onOpenBoard,
  onJumpAnchor,
  onJumpTop,
  onJumpBottom,
}: FloatingCompanionCardProps) {
  const [activeAnchorIdx, setActiveAnchorIdx] = useState<number>(-1);
  const [moreMenuOpen, setMoreMenuOpen] = useState(false);
  const moreMenuRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!moreMenuOpen) return;
    const onDown = (ev: PointerEvent) => {
      if (moreMenuRef.current && !moreMenuRef.current.contains(ev.target as Node)) {
        setMoreMenuOpen(false);
      }
    };
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setMoreMenuOpen(false);
    };
    window.addEventListener('pointerdown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('pointerdown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [moreMenuOpen]);

  const visibleAnchors = useMemo(() => {
    if (turnAnchors.length > 0) return turnAnchors.slice(-5);
    return [];
  }, [turnAnchors]);

  const effectiveActiveIdx =
    activeAnchorIdx >= 0 && activeAnchorIdx < visibleAnchors.length
      ? activeAnchorIdx
      : Math.max(0, visibleAnchors.length - 1);

  const statusText = !connected
    ? '离线重连中'
    : callMode
      ? '语音通话中'
      : isSpeaking
        ? '正在回复你'
        : sending
          ? '正在并行处理'
          : pendingCount > 0
            ? `有 ${pendingCount} 项待确认`
            : '在线 · 陪着你';

  const isApprovalWhisper = pendingCount > 0 && !callMode && !sending;
  const resolvedSpeech = callMode
    ? vadHint || (isSpeaking ? '正在组织回复并合成声线…' : '全双工通话中，直接说就行。')
    : isApprovalWhisper
      ? `有 ${pendingCount} 件事等你点头，点我看看板。`
      : speechHint;

  const stepAnchor = (delta: -1 | 1) => {
    if (visibleAnchors.length === 0) {
      if (delta < 0) onJumpTop?.();
      else onJumpBottom?.();
      return;
    }
    const nextIdx = Math.min(visibleAnchors.length - 1, Math.max(0, effectiveActiveIdx + delta));
    setActiveAnchorIdx(nextIdx);
    const target = visibleAnchors[nextIdx];
    if (target) onJumpAnchor?.(target.id);
  };

  if (collapsed) {
    return (
      <div className="nisoo-float-companion is-collapsed" aria-label={`${personaName} 陪伴挂件`}>
        <button
          type="button"
          className={`nisoo-float-collapsed-pill${callMode ? ' is-call-live' : ''}`}
          onClick={onToggleCollapsed}
          title={`展开 ${personaName} 陪伴形象`}
          aria-label={`展开 ${personaName} 陪伴形象`}
        >
          <ChevronLeft size={13} aria-hidden="true" />
          <span className="nisoo-float-mini-av">
            {imageUrl ? (
              <img src={imageUrl} alt="" />
            ) : (
              <span>{Array.from((personaName || '伙').trim())[0] || '伙'}</span>
            )}
          </span>
          {pendingCount > 0 ? (
            <span className="nisoo-float-mini-badge tabular-nums">{pendingCount > 9 ? '9+' : pendingCount}</span>
          ) : (
            <span className="nisoo-float-online-dot" aria-hidden="true" />
          )}
        </button>
      </div>
    );
  }

  return (
    <aside className={`nisoo-float-companion${callMode ? ' is-call-live' : ''}`} aria-label={`${personaName} 陪伴形象`}>
      <div className="nisoo-float-bubble-row">
        {isApprovalWhisper && onOpenBoard ? (
          <button
            type="button"
            className="nisoo-float-speech is-whisper-btn"
            onClick={onOpenBoard}
            title="点击打开右侧待确认看板"
          >
            <i className="nisoo-dot is-amber" aria-hidden="true" />
            <span>{resolvedSpeech}</span>
          </button>
        ) : (
          <div className="nisoo-float-speech" title={resolvedSpeech}>
            {resolvedSpeech}
          </div>
        )}
        <button
          type="button"
          className="nisoo-float-collapse-btn"
          onClick={onToggleCollapsed}
          title="收起形象挂件"
          aria-label="收起形象挂件"
        >
          <ChevronRight size={13} />
        </button>
      </div>

      <button
        type="button"
        className="nisoo-float-avatar-btn"
        onClick={onOpenPersonaDetails}
        title={`查看 ${personaName} 资料与形象`}
        aria-label={`查看 ${personaName} 资料`}
      >
        <span className="nisoo-float-avatar-box">
          <NisooLivingAvatar
            personaName={personaName}
            imageUrl={imageUrl || ''}
            videoUrl={videoUrl || ''}
            states={states}
            hasLive2D={hasLive2D}
            live2dInfo={live2dInfo}
            presenceState={presence.state}
            isSpeaking={isSpeaking}
            isListening={isListening}
            cardMode="avatar"
          />
        </span>
        <span
          className={`nisoo-float-status-dot${!connected ? ' is-offline' : callMode || sending || pendingCount > 0 ? ' is-busy' : ''}`}
          aria-hidden="true"
        />
      </button>

      <div className="nisoo-float-meta">
        <strong>{personaName}</strong>
        <span className={`nisoo-float-status-text${isApprovalWhisper ? ' is-warn' : ''}`}>{statusText}</span>
      </div>

      {callMode ? (
        <InlineFloatingVoiceWave
          active={Boolean(isListening || isSpeaking || sending)}
          label={isListening ? '聆听中' : isSpeaking ? '回应中' : '已接通'}
          onHangup={onToggleCall}
        />
      ) : null}

      <div ref={moreMenuRef} className="nisoo-float-actions" role="group" aria-label="陪伴快捷动作">
        <button
          type="button"
          className={callMode ? 'is-live' : undefined}
          onClick={onToggleCall}
        >
          {callMode ? '挂断' : '通话'}
        </button>
        <button
          type="button"
          className="nisoo-float-more-btn"
          aria-haspopup="menu"
          aria-expanded={moreMenuOpen}
          aria-label="更多陪伴模式"
          title="家园与沉浸模式"
          onClick={() => setMoreMenuOpen((v) => !v)}
        >
          <MoreHorizontal size={13} />
        </button>
        {moreMenuOpen ? (
          <div className="nisoo-float-more-menu" role="menu" aria-label="更多陪伴模式">
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setMoreMenuOpen(false);
                onOpenHomestead();
              }}
            >
              <Home size={12.5} aria-hidden="true" />
              <span>家园</span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setMoreMenuOpen(false);
                onTogglePresence();
              }}
            >
              <Sparkles size={12.5} aria-hidden="true" />
              <span>沉浸</span>
            </button>
          </div>
        ) : null}
      </div>

      <div className="nisoo-float-anchors" aria-label="对话进度锚点">
        <button
          type="button"
          onClick={() => stepAnchor(-1)}
          title={visibleAnchors.length > 0 ? '上一轮对话' : '回到顶部'}
          aria-label="上一轮或顶部"
        >
          <ChevronUp size={12} />
        </button>
        {visibleAnchors.length > 0 ? (
          visibleAnchors.map((anchor, idx) => {
            const isActive = idx === effectiveActiveIdx;
            return (
              <button
                key={anchor.id}
                type="button"
                className={`nisoo-float-anchor-btn${isActive ? ' is-active' : ''}${anchor.isPending ? ' is-pending' : ''}`}
                onClick={() => {
                  setActiveAnchorIdx(idx);
                  onJumpAnchor?.(anchor.id);
                }}
                title={anchor.label}
                aria-label={anchor.label}
                data-tip={anchor.label}
              >
                <span className={`nisoo-float-dot${isActive ? ' is-active' : ''}${anchor.isPending ? ' is-pending' : ''}`} />
              </button>
            );
          })
        ) : (
          <>
            <span className="nisoo-float-dot" />
            <span className={`nisoo-float-dot${messageCount >= 0 ? ' is-active' : ''}`} />
            <span className="nisoo-float-dot" />
          </>
        )}
        <button
          type="button"
          onClick={() => stepAnchor(1)}
          title={visibleAnchors.length > 0 ? '下一轮对话' : '跳到最新消息'}
          aria-label="下一轮或最新"
        >
          <ChevronDown size={12} />
        </button>
      </div>
    </aside>
  );
});
