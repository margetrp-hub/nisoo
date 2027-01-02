import { MessageCircle, Volume2, VolumeX, X } from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type CSSProperties } from 'react';
import { isVideoMediaURL, markStartupPlayedInSession } from './avatarPackApi';
import { useStageVisibilityPaused } from './ChibiStateStageMedia';

export { hasStartupPlayedInSession, markStartupPlayedInSession } from './avatarPackApi';

function resolveTimeGreeting(): string {
  const hour = new Date().getHours();
  if (hour < 6) return '夜深了，随时在线';
  if (hour < 11) return '早安，今天也元气满满地开始吧';
  if (hour < 14) return '午安，记得留一点休息时间';
  if (hour < 18) return '下午好，随时可以聊聊';
  return '晚上好，欢迎回到属于你的桌面角落';
}

export function StartupSplashOverlay({
  open,
  personaName,
  startupUrl,
  muted,
  maxSec,
  accentColor,
  onDone,
}: {
  open: boolean;
  personaName: string;
  startupUrl?: string;
  muted: boolean;
  maxSec: number;
  accentColor?: string;
  onDone: () => void;
}) {
  const [closing, setClosing] = useState(false);
  const [localMuted, setLocalMuted] = useState(muted);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const remainingMsRef = useRef(0);
  const finishingRef = useRef(false);
  const finishTimerRef = useRef<number | null>(null);
  const isPaused = useStageVisibilityPaused(rootRef, !open, open);

  useEffect(() => {
    setLocalMuted(muted);
  }, [muted, open]);

  useEffect(() => {
    return () => {
      if (finishTimerRef.current !== null) {
        window.clearTimeout(finishTimerRef.current);
        finishTimerRef.current = null;
      }
    };
  }, []);

  const finish = useCallback(() => {
    if (finishingRef.current) return;
    finishingRef.current = true;
    setClosing(true);
    markStartupPlayedInSession();
    if (finishTimerRef.current !== null) {
      window.clearTimeout(finishTimerRef.current);
    }
    finishTimerRef.current = window.setTimeout(() => {
      finishTimerRef.current = null;
      finishingRef.current = false;
      setClosing(false);
      onDone();
    }, 240);
  }, [onDone]);

  useEffect(() => {
    if (!open) {
      finishingRef.current = false;
      return;
    }
    finishingRef.current = false;
    setClosing(false);
    const hasCustomMedia = Boolean(startupUrl);
    remainingMsRef.current = hasCustomMedia ? Math.max(2000, Math.min(15000, (maxSec || 5) * 1000)) : 1900;
  }, [open, startupUrl, maxSec]);

  useEffect(() => {
    if (!open || isPaused) return;
    const startedAt = Date.now();
    const waitMs = Math.max(200, remainingMsRef.current);
    const timer = window.setTimeout(finish, waitMs);
    return () => {
      window.clearTimeout(timer);
      remainingMsRef.current = Math.max(0, remainingMsRef.current - (Date.now() - startedAt));
    };
  }, [open, isPaused, finish]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (typeof document !== 'undefined' && document.querySelector('dialog[open]')) {
        return;
      }
      if (e.key === 'Escape' || e.key === ' ' || e.key === 'Enter') {
        e.preventDefault();
        finish();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open, finish]);

  useEffect(() => {
    const el = videoRef.current;
    if (!el) return;
    if (!open || isPaused) {
      if (!el.paused) el.pause();
    } else if (el.paused) {
      void el.play().catch(() => {});
    }
  }, [open, isPaused, startupUrl]);

  if (!open) return null;

  const isVideo = Boolean(startupUrl && isVideoMediaURL(startupUrl));
  const greeting = resolveTimeGreeting();

  return (
    <div
      ref={rootRef}
      className={`nisoo-startup-splash${closing ? ' is-closing' : ''}${startupUrl ? ' has-media' : ' is-builtin'}`}
      role="dialog"
      aria-modal="true"
      aria-label="启动唤醒动画"
      style={accentColor ? ({ '--splash-accent': accentColor } as CSSProperties) : undefined}
    >
      {startupUrl ? (
        isVideo ? (
          <video
            ref={videoRef}
            src={startupUrl}
            className="nisoo-startup-media"
            autoPlay={!isPaused}
            playsInline
            muted={localMuted}
            onEnded={finish}
            onError={finish}
          />
        ) : (
          <img src={startupUrl} alt={`${personaName} 开场动画`} className="nisoo-startup-media" />
        )
      ) : (
        <>
          <div className="nisoo-startup-aurora" aria-hidden="true" />
          <div className="nisoo-startup-core">
            <div className="nisoo-startup-ring r1" />
            <div className="nisoo-startup-ring r2" />
            <div className="nisoo-startup-emblem">
              <MessageCircle size={24} />
            </div>
            <h2>{personaName || 'Nisoo'} · 正在唤醒</h2>
            <p>{greeting}</p>
          </div>
        </>
      )}

      <div className="nisoo-startup-hud">
        {startupUrl ? (
          <div className="nisoo-startup-caption">
            <strong>{personaName || 'Nisoo'}</strong>
            <span>{greeting}</span>
          </div>
        ) : (
          <span />
        )}
        <div className="nisoo-startup-actions">
          {isVideo ? (
            <button
              type="button"
              className="nisoo-startup-pill"
              onClick={() => setLocalMuted((v) => !v)}
              title={localMuted ? '开启开场声音' : '静音'}
            >
              {localMuted ? <VolumeX size={14} /> : <Volume2 size={14} />}
              <span>{localMuted ? '已静音' : '有声'}</span>
            </button>
          ) : null}
          <button type="button" className="nisoo-startup-pill is-skip" onClick={finish}>
            <span>跳过开场</span>
            <X size={13} />
          </button>
        </div>
      </div>
    </div>
  );
}
