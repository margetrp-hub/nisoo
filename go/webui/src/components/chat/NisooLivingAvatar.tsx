import { lazy, memo, Suspense, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  resolveStateMediaURL,
  type AvatarPackInfo,
  type PresenceStateCode,
} from '../stage/avatarPackApi';
import {
  ChibiStateStageMedia,
  usePrefersReducedMotion,
  useStageVisibilityPaused,
} from '../stage/ChibiStateStageMedia';
import { useSpeakingLevel } from './speakingLevelStore';

const Live2DStageCanvas = lazy(() =>
  import('../stage/Live2DStageCanvas').then((m) => ({ default: m.Live2DStageCanvas })),
);

const LivingAvatarHalo = memo(function LivingAvatarHalo({
  isSpeaking,
  isListening,
  speakingLevelProp,
}: {
  isSpeaking: boolean;
  isListening?: boolean;
  speakingLevelProp?: number;
}) {
  const storeLevel = useSpeakingLevel(isSpeaking && speakingLevelProp === undefined);
  const level = speakingLevelProp ?? storeLevel;
  const haloScale = isSpeaking ? 1 + Math.min(0.16, level * 0.2) : isListening ? 1.06 : 1;
  return (
    <span
      className="nisoo-living-halo"
      aria-hidden="true"
      style={{ transform: `scale(${haloScale})` }}
    />
  );
});

const SoftPlushCompanion = memo(function SoftPlushCompanion({
  personaName,
  stateCode,
  speakingLevel: speakingLevelProp,
  isSpeaking,
  blink,
}: {
  personaName: string;
  stateCode: PresenceStateCode;
  speakingLevel?: number;
  isSpeaking: boolean;
  blink: boolean;
}) {
  const storeLevel = useSpeakingLevel(isSpeaking && speakingLevelProp === undefined);
  const speakingLevel = speakingLevelProp ?? storeLevel;
  const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '');
  const isWorking = stateCode === 'working' || stateCode === 'thinking';
  const isHappy = stateCode === 'happy';
  const isSleeping = stateCode === 'sleeping';
  const mouthOpen = isSpeaking ? Math.max(0.18, Math.min(1, speakingLevel * 1.3)) : 0;
  const defaultTilt = isWorking ? 2.5 : 0;

  return (
    <svg
      viewBox="0 0 220 220"
      className={`nisoo-plush-svg${isWorking ? ' is-working' : ''}${isSpeaking ? ' is-speaking' : ''}`}
      role="img"
      aria-label={`${personaName || '伙伴'} 灵动伴侣（${stateCode}）`}
    >
      <defs>
        <radialGradient id={`fur-${uid}`} cx="44%" cy="34%" r="68%">
          <stop offset="0%" stopColor="#fdf8f2" />
          <stop offset="56%" stopColor="#eadfd4" />
          <stop offset="100%" stopColor="#d4c4b4" />
        </radialGradient>
        <radialGradient id={`face-${uid}`} cx="50%" cy="40%" r="58%">
          <stop offset="0%" stopColor="#fffaf5" />
          <stop offset="100%" stopColor="#f5e9de" />
        </radialGradient>
        <linearGradient id={`laptop-${uid}`} x1="0%" y1="0%" x2="100%" y2="100%">
          <stop offset="0%" stopColor="#e4e4e7" />
          <stop offset="100%" stopColor="#a1a1aa" />
        </linearGradient>
        <radialGradient id={`bg-${uid}`} cx="50%" cy="45%" r="52%">
          <stop offset="0%" stopColor="#ffffff" />
          <stop offset="72%" stopColor="#f5f4f2" />
          <stop offset="100%" stopColor="#ecebe8" />
        </radialGradient>
      </defs>

      <circle cx="110" cy="110" r="108" fill={`url(#bg-${uid})`} />

      <g className="nisoo-plush-body-static">
        <path
          d="M58 205 C60 142 74 126 110 126 C146 126 160 142 162 205 Z"
          fill={`url(#fur-${uid})`}
        />

        <g transform={`rotate(${defaultTilt} 110 100)`}>
          <ellipse cx="110" cy="96" rx="52" ry="50" fill={`url(#fur-${uid})`} />

          {isWorking ? (
            <g className="nisoo-plush-headphones">
              <path
                d="M58 92 C58 45 162 45 162 92"
                fill="none"
                stroke="#8e8e93"
                strokeWidth="7"
                strokeLinecap="round"
              />
              <rect x="49" y="76" width="14" height="32" rx="7" fill="#a1a1aa" stroke="#71717a" strokeWidth="1.2" />
              <rect x="157" y="76" width="14" height="32" rx="7" fill="#a1a1aa" stroke="#71717a" strokeWidth="1.2" />
            </g>
          ) : null}

          <ellipse cx="110" cy="98" rx="34" ry="27" fill={`url(#face-${uid})`} />

          <ellipse cx="86" cy="103" rx="6.5" ry="3.4" fill="#fca5a5" opacity={isHappy ? 0.65 : 0.42} />
          <ellipse cx="134" cy="103" rx="6.5" ry="3.4" fill="#fca5a5" opacity={isHappy ? 0.65 : 0.42} />

          {isSleeping || blink ? (
            <g stroke="#27272a" strokeWidth="2.4" strokeLinecap="round" fill="none">
              <path d="M90 94 Q95 98 100 94" />
              <path d="M120 94 Q125 98 130 94" />
            </g>
          ) : isHappy ? (
            <g stroke="#27272a" strokeWidth="2.5" strokeLinecap="round" fill="none">
              <path d="M89 96 Q95 89 101 96" />
              <path d="M119 96 Q125 89 131 96" />
            </g>
          ) : (
            <g>
              <circle cx={95} cy={94} r="4.1" fill="#18181b" />
              <circle cx={93.7} cy={92.5} r="1.3" fill="#ffffff" />
              <circle cx={125} cy={94} r="4.1" fill="#18181b" />
              <circle cx={123.7} cy={92.5} r="1.3" fill="#ffffff" />
            </g>
          )}

          {mouthOpen > 0.08 ? (
            <ellipse
              cx="110"
              cy="106"
              rx={3.8 + mouthOpen * 2.2}
              ry={1.8 + mouthOpen * 4.2}
              fill="#e11d48"
            />
          ) : isHappy ? (
            <path d="M103 105 Q110 112 117 105" fill="none" stroke="#27272a" strokeWidth="2.2" strokeLinecap="round" />
          ) : (
            <path d="M105 105 Q110 109 115 105" fill="none" stroke="#27272a" strokeWidth="2" strokeLinecap="round" />
          )}
        </g>

        {isWorking ? (
          <g className="nisoo-plush-workstation">
            <ellipse cx="83" cy="176" rx="14" ry="9" fill={`url(#fur-${uid})`} className="nisoo-paw-left" />
            <ellipse cx="137" cy="176" rx="14" ry="9" fill={`url(#fur-${uid})`} className="nisoo-paw-right" />
            <g transform="translate(88 136)">
              <rect x="0" y="0" width="66" height="44" rx="5" fill={`url(#laptop-${uid})`} stroke="#71717a" strokeWidth="1.2" />
              <circle cx="33" cy="22" r="3" fill="#ffffff" opacity="0.65" />
              <path d="M-12 45 L72 45 L76 49 L-16 49 Z" fill="#a1a1aa" />
            </g>
          </g>
        ) : null}

        {isSleeping ? (
          <text x="158" y="64" fill="#71717a" fontSize="13" fontWeight="600">Zzz</text>
        ) : null}
      </g>
    </svg>
  );
});

export const NisooLivingAvatar = memo(function NisooLivingAvatar({
  personaName,
  imageUrl,
  videoUrl,
  states,
  hasLive2D,
  live2dInfo,
  presenceState,
  speakingLevel,
  isSpeaking,
  isListening,
  cardMode = 'avatar',
}: {
  personaName: string;
  imageUrl: string;
  videoUrl: string;
  states?: Record<string, string>;
  hasLive2D?: boolean;
  live2dInfo?: AvatarPackInfo['live2d'];
  presenceState: PresenceStateCode;
  speakingLevel?: number;
  isSpeaking: boolean;
  isListening?: boolean;
  cardMode?: 'avatar' | 'portrait';
}) {
  const [blink, setBlink] = useState(false);
  const [failedUrls, setFailedUrls] = useState<ReadonlySet<string>>(() => new Set());
  const [imageFailed, setImageFailed] = useState(false);
  const avatarRootRef = useRef<HTMLDivElement | null>(null);
  const gazeLayerRef = useRef<HTMLDivElement | null>(null);
  const currentGazeRef = useRef({ x: 0, y: 0 });
  const targetGazeRef = useRef({ x: 0, y: 0 });
  const rafRef = useRef(0);
  const isPaused = useStageVisibilityPaused(avatarRootRef);
  const reducedMotion = usePrefersReducedMotion();

  const isWorking = presenceState === 'working' || presenceState === 'thinking';
  const hasActiveLive2D = Boolean(hasLive2D && live2dInfo?.modelJsonUrl);

  const activeMediaUrl = useMemo(() => {
    if (videoUrl && !failedUrls.has(videoUrl)) return videoUrl;
    if (states) {
      return resolveStateMediaURL(states, presenceState, failedUrls);
    }
    return '';
  }, [videoUrl, states, presenceState, failedUrls]);

  const usesPlush = !hasActiveLive2D && !activeMediaUrl && !(imageUrl && !imageFailed);

  useEffect(() => {
    setFailedUrls(new Set());
  }, [videoUrl, states]);

  useEffect(() => {
    setImageFailed(false);
  }, [imageUrl]);

  useEffect(() => {
    if (isPaused || !usesPlush) {
      setBlink(false);
      return;
    }
    let alive = true;
    let resetTimer = 0;
    const schedule = () =>
      window.setTimeout(() => {
        if (!alive) return;
        setBlink(true);
        resetTimer = window.setTimeout(() => {
          if (alive) setBlink(false);
        }, 125);
        timer = schedule();
      }, 2600 + Math.floor(Math.random() * 2400));
    let timer = schedule();
    return () => {
      alive = false;
      window.clearTimeout(timer);
      window.clearTimeout(resetTimer);
    };
  }, [isPaused, usesPlush]);

  // 按需启动、收敛即停的纯 HTML GPU 合成层视线视差（0 SVG Layout，后台自动停止；Live2D 启用时避免重复全局指针监听）
  useEffect(() => {
    if (isPaused || reducedMotion || hasActiveLive2D || typeof window === 'undefined') {
      if (rafRef.current) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = 0;
      }
      if (hasActiveLive2D && gazeLayerRef.current) {
        gazeLayerRef.current.style.transform = '';
      }
      return;
    }

    const applyGazeDom = (gx: number, gy: number) => {
      if (!gazeLayerRef.current) return;
      gazeLayerRef.current.style.transform = `translate3d(${(gx * 2.8).toFixed(2)}px, ${(gy * 2.1).toFixed(2)}px, 0) rotate(${(gx * 2.2).toFixed(2)}deg)`;
    };

    const tick = () => {
      rafRef.current = 0;
      const cur = currentGazeRef.current;
      const tgt = targetGazeRef.current;
      const dx = tgt.x - cur.x;
      const dy = tgt.y - cur.y;
      if (Math.abs(dx) < 0.015 && Math.abs(dy) < 0.015) {
        currentGazeRef.current = { x: tgt.x, y: tgt.y };
        applyGazeDom(tgt.x, tgt.y);
        return;
      }
      const nx = cur.x + dx * 0.16;
      const ny = cur.y + dy * 0.16;
      currentGazeRef.current = { x: nx, y: ny };
      applyGazeDom(nx, ny);
      rafRef.current = requestAnimationFrame(tick);
    };

    const onMove = (ev: PointerEvent) => {
      if (ev.pointerType === 'touch') return;
      targetGazeRef.current = {
        x: Math.max(-1, Math.min(1, (ev.clientX / window.innerWidth) * 2 - 1)),
        y: Math.max(-1, Math.min(1, (ev.clientY / window.innerHeight) * 2 - 1)),
      };
      if (!rafRef.current) {
        rafRef.current = requestAnimationFrame(tick);
      }
    };

    window.addEventListener('pointermove', onMove, { passive: true });
    return () => {
      window.removeEventListener('pointermove', onMove);
      if (rafRef.current) {
        cancelAnimationFrame(rafRef.current);
        rafRef.current = 0;
      }
    };
  }, [hasActiveLive2D, isPaused, reducedMotion]);

  const handleMediaError = useCallback((badUrl: string) => {
    setFailedUrls((prev) => {
      if (prev.has(badUrl)) return prev;
      const next = new Set(prev);
      next.add(badUrl);
      return next;
    });
  }, []);

  return (
    <div
      ref={avatarRootRef}
      className={`nisoo-living-avatar${isWorking ? ' is-working' : ''}${isSpeaking ? ' is-speaking' : ''}${isListening ? ' is-listening' : ''}`}
      data-presence={presenceState}
    >
      {(isSpeaking || isListening || isWorking) ? (
        <LivingAvatarHalo
          isSpeaking={isSpeaking}
          isListening={isListening}
          speakingLevelProp={speakingLevel}
        />
      ) : null}

      <div className="nisoo-living-viewport">
        <div ref={gazeLayerRef} className="nisoo-living-gaze-layer">
          {hasLive2D && live2dInfo?.modelJsonUrl ? (
            <Suspense fallback={<div className="nisoo-avatar-fallback">{(personaName || '二').slice(0, 1)}</div>}>
              <Live2DStageCanvas
                modelJsonUrl={live2dInfo.modelJsonUrl}
                cubismCoreUrl={live2dInfo.cubismCoreUrl}
                hasCubismCore={live2dInfo.hasCubismCore}
                presenceState={presenceState}
                speakingLevel={speakingLevel}
                isSpeaking={isSpeaking}
                compact={cardMode === 'avatar'}
                paused={isPaused}
              />
            </Suspense>
          ) : activeMediaUrl ? (
            <ChibiStateStageMedia
              url={activeMediaUrl}
              paused={isPaused}
              mediaClassName="nisoo-state-media nisoo-avatar-media is-animated"
              alt={`${personaName} 动态形象`}
              onMediaError={handleMediaError}
            />
          ) : imageUrl && !imageFailed ? (
            <img
              src={imageUrl}
              alt={`${personaName} 角色形象卡`}
              className="nisoo-avatar-media is-live-portrait"
              draggable={false}
              decoding="async"
              onError={() => setImageFailed(true)}
            />
          ) : (
            <SoftPlushCompanion
              personaName={personaName}
              stateCode={presenceState}
              speakingLevel={speakingLevel}
              isSpeaking={isSpeaking}
              blink={blink}
            />
          )}
        </div>
      </div>
    </div>
  );
});
