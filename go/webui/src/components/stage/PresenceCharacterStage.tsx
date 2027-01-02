import { Compass, Minus, Move, Plus, RotateCcw } from 'lucide-react';
import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
  type WheelEvent as ReactWheelEvent,
} from 'react';
import {
  AVATAR_PACK_UPDATED_EVENT,
  DEFAULT_AVATAR_PERSONA_ID,
  fetchAvatarPack,
  getOfficialPretunedRegistryMap,
  preloadAvatarPackStates,
  resolvePresenceState,
  resolveStateMediaURL,
  subscribeOfficialPretunedRegistry,
  type AvatarPackInfo,
} from './avatarPackApi';
import { NISOO_FEATURES } from '../../config/nisooConfig';
import { ChibiStateStageMedia, usePrefersReducedMotion, useStageVisibilityPaused } from './ChibiStateStageMedia';
import { InteractiveBuiltinStageRig } from './InteractiveBuiltinStageRig';
import { useSpeakingLevel } from '../chat/speakingLevelStore';
import { resolveMediaUrl } from '../../lib/api';
import {
  EXPRESSION_EMOTIONS,
  EXPRESSION_EMOTION_LABELS,
  type DayCycle,
  type ExpressionEmotion,
} from '../chat/voiceSentenceEmotion';

const Live2DStageCanvas = lazy(() =>
  import('./Live2DStageCanvas').then((m) => ({ default: m.Live2DStageCanvas })),
);
const PuppetStageCanvas = lazy(() =>
  import('./PuppetStageCanvas').then((m) => ({ default: m.PuppetStageCanvas })),
);
const ThreeDStageCanvas = lazy(() =>
  import('./ThreeDStageCanvas').then((m) => ({ default: m.ThreeDStageCanvas })),
);

const EMPTY_STATES: Record<string, string> = {};

const VoiceGroundGlow = memo(function VoiceGroundGlow({
  accent,
  isSpeaking,
  isListening,
  speakingLevel,
}: {
  accent: string;
  isSpeaking: boolean;
  isListening?: boolean;
  speakingLevel?: number;
}) {
  const liveLevel = useSpeakingLevel(Boolean(isSpeaking && speakingLevel === undefined));
  const level = speakingLevel ?? liveLevel;
  if (!isSpeaking && !isListening) return null;
  return (
    <div
      className="nisoo-voice-ground-glow"
      aria-hidden="true"
      style={{
        background: `radial-gradient(closest-side, ${accent}44, transparent 78%)`,
        transform: `scale(${isSpeaking ? 1 + Math.min(0.28, level * 0.35) : 1.06})`,
      }}
    />
  );
});

type IdleMicroAction = 'none' | 'tilt-left' | 'tilt-right' | 'cheer' | 'peek' | 'hop';

type StageBoxState = {
  offsetX: number;
  offsetY: number;
  size: number;
  roam: boolean;
};

const DEFAULT_STAGE_SIZE = 260;
const MIN_STAGE_SIZE = 140;
const MAX_STAGE_SIZE = 500;

function clamp(val: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, val));
}

function loadStageBox(
  persistKey: string,
  defaultSize: number,
  defaultRoam: boolean,
  minSize: number = MIN_STAGE_SIZE,
  maxSize: number = MAX_STAGE_SIZE,
): StageBoxState {
  try {
    if (typeof window !== 'undefined') {
      const raw = window.localStorage.getItem(persistKey);
      if (raw) {
        const parsed = JSON.parse(raw) as Partial<StageBoxState>;
        return {
          offsetX: typeof parsed.offsetX === 'number' && Number.isFinite(parsed.offsetX) ? parsed.offsetX : 0,
          offsetY: typeof parsed.offsetY === 'number' && Number.isFinite(parsed.offsetY) ? parsed.offsetY : 0,
          size:
            typeof parsed.size === 'number' && Number.isFinite(parsed.size)
              ? clamp(parsed.size, minSize, maxSize)
              : defaultSize,
          roam: typeof parsed.roam === 'boolean' ? parsed.roam : defaultRoam,
        };
      }
    }
  } catch {
    // 忽略本地存储读取异常
  }
  return { offsetX: 0, offsetY: 0, size: defaultSize, roam: defaultRoam };
}

export const PresenceCharacterStage = memo(function PresenceCharacterStage({
  personaId,
  personaName,
  moodLabel,
  moodCode,
  speakingLevel,
  isSpeaking,
  isListening,
  statusText,
  sending,
  hasPendingApproval,
  hasPendingDecision,
  activeDelegationCount,
  batchCompleted,
  fallbackVideoUrl,
  fallbackImageUrl,
  expressionItems,
  activeEmotion = 'neutral',
  dayCycle = 'day',
  compact = false,
  draggableResizable = false,
  roamEnabled = false,
  defaultSize = DEFAULT_STAGE_SIZE,
  minSize = MIN_STAGE_SIZE,
  maxSize = MAX_STAGE_SIZE,
  persistKey = 'nisoo:avatar-stage-box:v1',
  floatingHint,
  onClick,
  onDoubleClick,
  onDropFiles,
}: {
  personaId: string;
  personaName: string;
  moodLabel: string;
  moodCode?: string;
  speakingLevel?: number;
  isSpeaking: boolean;
  isListening?: boolean;
  statusText?: string;
  sending?: boolean;
  hasPendingApproval?: boolean;
  hasPendingDecision?: boolean;
  activeDelegationCount?: number;
  batchCompleted?: boolean;
  fallbackVideoUrl?: string;
  fallbackImageUrl?: string;
  expressionItems?: Record<string, string>;
  activeEmotion?: ExpressionEmotion;
  dayCycle?: DayCycle;
  compact?: boolean;
  draggableResizable?: boolean;
  roamEnabled?: boolean;
  defaultSize?: number;
  minSize?: number;
  maxSize?: number;
  persistKey?: string;
  floatingHint?: string;
  onClick?: () => void;
  onDoubleClick?: () => void;
  onDropFiles?: (files: FileList) => void;
}) {
  const [pack, setPack] = useState<AvatarPackInfo>({
    personaId,
    mode: 'builtin',
    states: {},
    live2d: { hasCubismCore: false, fileCount: 0 },
  });
  const [petReact, setPetReact] = useState(false);
  const [dropActive, setDropActive] = useState(false);
  const [live2dFailed, setLive2dFailed] = useState(false);
  const [puppetFailed, setPuppetFailed] = useState(false);
  const [threeDFailed, setThreeDFailed] = useState(false);
  const pretunedRegistryMap = useSyncExternalStore(
    subscribeOfficialPretunedRegistry,
    getOfficialPretunedRegistryMap,
    getOfficialPretunedRegistryMap,
  );

  const [stageBox, setStageBox] = useState<StageBoxState>(() =>
    loadStageBox(persistKey, defaultSize, roamEnabled, minSize, maxSize),
  );
  const [isDragging, setIsDragging] = useState(false);
  const [roamRange, setRoamRange] = useState({ x: 28, y: 12 });
  const [failedStateUrls, setFailedStateUrls] = useState<ReadonlySet<string>>(() => new Set());

  const stageRef = useRef<HTMLDivElement | null>(null);
  const isStagePaused = useStageVisibilityPaused(stageRef);
  const reducedMotion = usePrefersReducedMotion();
  const gazeTiltLayerRef = useRef<HTMLDivElement | null>(null);

  const microActionRef = useRef<IdleMicroAction>('none');
  const petReactRef = useRef(false);
  petReactRef.current = petReact;
  const didMountStageBoxRef = useRef(false);
  const prevPersistConfigRef = useRef({ persistKey, defaultSize, roamEnabled });

  const gazeCurrentRef = useRef({ x: 0, y: 0 });
  const gazeTargetRef = useRef({ x: 0, y: 0 });
  const dragTiltRef = useRef(0);
  const gazeRafRef = useRef(0);
  const petTimerRef = useRef<number | null>(null);

  const dragSessionRef = useRef<{
    pointerId: number;
    startClientX: number;
    startClientY: number;
    startOffsetX: number;
    startOffsetY: number;
    curOffsetX: number;
    curOffsetY: number;
    lastClientX: number;
    parentWidth: number;
    parentHeight: number;
    moved: boolean;
  } | null>(null);

  useEffect(() => {
    const prev = prevPersistConfigRef.current;
    if (prev.persistKey === persistKey && prev.defaultSize === defaultSize && prev.roamEnabled === roamEnabled) {
      return;
    }
    prevPersistConfigRef.current = { persistKey, defaultSize, roamEnabled };
    setStageBox(loadStageBox(persistKey, defaultSize, roamEnabled, minSize, maxSize));
  }, [persistKey, defaultSize, roamEnabled, minSize, maxSize]);

  useEffect(() => {
    if (!didMountStageBoxRef.current) {
      didMountStageBoxRef.current = true;
      return;
    }
    if (!draggableResizable || typeof window === 'undefined') return;
    try {
      window.localStorage.setItem(persistKey, JSON.stringify(stageBox));
    } catch {
      // 忽略存储写入错误
    }
  }, [draggableResizable, persistKey, stageBox]);

  useEffect(() => {
    const controller = new AbortController();
    const targetPid = personaId || DEFAULT_AVATAR_PERSONA_ID;
    void fetchAvatarPack(targetPid, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted && res) {
          setPack(res);
          setFailedStateUrls(new Set());
          setLive2dFailed(false);
          setPuppetFailed(false);
          setThreeDFailed(false);
        }
      })
      .catch(() => {});
    const onUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<AvatarPackInfo>).detail;
      if (detail && detail.personaId === targetPid) {
        setPack(detail);
        setFailedStateUrls(new Set());
        setLive2dFailed(false);
        setPuppetFailed(false);
        setThreeDFailed(false);
      }
    };
    window.addEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    return () => {
      controller.abort();
      window.removeEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    };
  }, [personaId]);

  useEffect(() => {
    if (isStagePaused) return;
    return preloadAvatarPackStates(pack);
  }, [pack, isStagePaused]);

  useEffect(() => {
    setFailedStateUrls(new Set());
  }, [fallbackVideoUrl, fallbackImageUrl]);

  useEffect(() => {
    if (!draggableResizable || !roamEnabled) return;
    const parentEl = stageRef.current?.parentElement;
    if (!parentEl || typeof ResizeObserver === 'undefined') return;
    const updateBounds = () => {
      const rx = Math.round(Math.max(16, Math.min(48, (parentEl.clientWidth - stageBox.size) * 0.16)));
      const ry = Math.round(Math.max(8, Math.min(16, (parentEl.clientHeight - stageBox.size) * 0.1)));
      setRoamRange((prev) => (prev.x === rx && prev.y === ry ? prev : { x: rx, y: ry }));
    };
    updateBounds();
    const ro = new ResizeObserver(updateBounds);
    ro.observe(parentEl);
    return () => ro.disconnect();
  }, [draggableResizable, roamEnabled, stageBox.size]);

  // 纯 HTML 3D GPU 合成层视线、微动作歪头与拖拽倾角（0 次 SVG Layout；WebGL 2.5D/3D 自身已有真实视线/转头，不叠加外层 CSS 3D 透视以免重影或裁切）
  const applyGazeTiltDom = useCallback((gx: number, gy: number) => {
    const el = gazeTiltLayerRef.current;
    if (!el) return;
    if (stageRef.current?.getAttribute('data-avatar-mode') === 'puppet' || stageRef.current?.getAttribute('data-avatar-mode') === '3d') {
      el.style.transform = '';
      return;
    }
    const mAction = microActionRef.current;
    const pReact = petReactRef.current;
    const actionTilt = pReact ? -4.5 : mAction === 'tilt-left' ? -5.5 : mAction === 'tilt-right' ? 5.5 : 0;
    const peekX = mAction === 'peek' ? 3 : 0;
    const tx = (gx * 3.5 + peekX).toFixed(2);
    const ty = (gy * 2.4).toFixed(2);
    const ry = (gx * 5.2).toFixed(2);
    const rx = (-gy * 4.0).toFixed(2);
    const rz = (gx * 2.4 + actionTilt + dragTiltRef.current).toFixed(2);
    el.style.transform = `perspective(560px) translate3d(${tx}px, ${ty}px, 0) rotateY(${ry}deg) rotateX(${rx}deg) rotate(${rz}deg)`;
  }, []);

  useEffect(() => {
    applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
  }, [petReact, applyGazeTiltDom]);

  useEffect(() => {
    if (isStagePaused || reducedMotion || typeof window === 'undefined') {
      if (gazeRafRef.current) {
        cancelAnimationFrame(gazeRafRef.current);
        gazeRafRef.current = 0;
      }
      return;
    }

    const tick = () => {
      gazeRafRef.current = 0;
      const cur = gazeCurrentRef.current;
      const tgt = gazeTargetRef.current;
      const dx = tgt.x - cur.x;
      const dy = tgt.y - cur.y;
      if (Math.abs(dx) < 0.015 && Math.abs(dy) < 0.015) {
        gazeCurrentRef.current = { x: tgt.x, y: tgt.y };
        applyGazeTiltDom(tgt.x, tgt.y);
        return;
      }
      const nx = cur.x + dx * 0.16;
      const ny = cur.y + dy * 0.16;
      gazeCurrentRef.current = { x: nx, y: ny };
      applyGazeTiltDom(nx, ny);
      gazeRafRef.current = requestAnimationFrame(tick);
    };

    const onPointerMove = (ev: PointerEvent) => {
      if (ev.pointerType === 'touch') return;
      gazeTargetRef.current = {
        x: Math.max(-1, Math.min(1, (ev.clientX / window.innerWidth) * 2 - 1)),
        y: Math.max(-1, Math.min(1, (ev.clientY / window.innerHeight) * 2 - 1)),
      };
      if (!gazeRafRef.current) {
        gazeRafRef.current = requestAnimationFrame(tick);
      }
    };

    window.addEventListener('pointermove', onPointerMove, { passive: true });
    return () => {
      window.removeEventListener('pointermove', onPointerMove);
      if (gazeRafRef.current) {
        cancelAnimationFrame(gazeRafRef.current);
        gazeRafRef.current = 0;
      }
    };
  }, [applyGazeTiltDom, isStagePaused, reducedMotion]);

  useEffect(() => {
    if (isStagePaused || reducedMotion) {
      microActionRef.current = 'none';
      applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
      return;
    }
    let alive = true;
    const actions: IdleMicroAction[] = ['tilt-left', 'tilt-right', 'peek', 'cheer', 'hop'];
    let resetTimer = 0;
    const schedule = () =>
      window.setTimeout(() => {
        if (!alive) return;
        const picked = actions[Math.floor(Math.random() * actions.length)] || 'tilt-left';
        microActionRef.current = picked;
        applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
        resetTimer = window.setTimeout(() => {
          if (!alive) return;
          microActionRef.current = 'none';
          applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
        }, 1250);
        mainTimer = schedule();
      }, 4200 + Math.floor(Math.random() * 3400));
    let mainTimer = schedule();
    return () => {
      alive = false;
      window.clearTimeout(mainTimer);
      window.clearTimeout(resetTimer);
    };
  }, [applyGazeTiltDom, isStagePaused, reducedMotion]);

  useEffect(() => {
    return () => {
      if (petTimerRef.current) window.clearTimeout(petTimerRef.current);
    };
  }, []);

  const triggerPetReaction = useCallback(() => {
    setPetReact(true);
    if (petTimerRef.current) window.clearTimeout(petTimerRef.current);
    petTimerRef.current = window.setTimeout(() => {
      setPetReact(false);
    }, 1150);
  }, []);

  const clampOffsetsToParent = useCallback((rawX: number, rawY: number, size: number) => {
    const parentEl = stageRef.current?.parentElement;
    if (!parentEl) return { x: clamp(rawX, -420, 420), y: clamp(rawY, -280, 280) };
    const limitX = Math.max(24, (parentEl.clientWidth - size) * 0.5 - 8);
    const limitY = Math.max(20, (parentEl.clientHeight - size) * 0.5 - 8);
    return {
      x: clamp(rawX, -limitX, limitX),
      y: clamp(rawY, -limitY, limitY),
    };
  }, []);

  const handleStagePointerDown = (ev: ReactPointerEvent<HTMLDivElement>) => {
    if (!draggableResizable || ev.button !== 0) return;
    if ((ev.target as HTMLElement)?.closest('[data-avatar-control="true"]')) return;
    ev.stopPropagation();
    ev.currentTarget.setPointerCapture(ev.pointerId);
    const parentEl = stageRef.current?.parentElement;
    setIsDragging(true);
    dragSessionRef.current = {
      pointerId: ev.pointerId,
      startClientX: ev.clientX,
      startClientY: ev.clientY,
      startOffsetX: stageBox.offsetX,
      startOffsetY: stageBox.offsetY,
      curOffsetX: stageBox.offsetX,
      curOffsetY: stageBox.offsetY,
      lastClientX: ev.clientX,
      parentWidth: parentEl?.clientWidth || 0,
      parentHeight: parentEl?.clientHeight || 0,
      moved: false,
    };
  };

  const handleStagePointerMove = (ev: ReactPointerEvent<HTMLDivElement>) => {
    const sess = dragSessionRef.current;
    if (!sess || sess.pointerId !== ev.pointerId) return;
    const dx = ev.clientX - sess.startClientX;
    const dy = ev.clientY - sess.startClientY;
    if (!sess.moved && Math.hypot(dx, dy) > 5) {
      sess.moved = true;
    }
    const deltaX = ev.clientX - sess.lastClientX;
    sess.lastClientX = ev.clientX;
    const rawX = sess.startOffsetX + dx;
    const rawY = sess.startOffsetY + dy;
    const limitX = sess.parentWidth > 0 ? Math.max(24, (sess.parentWidth - stageBox.size) * 0.5 - 8) : 420;
    const limitY = sess.parentHeight > 0 ? Math.max(20, (sess.parentHeight - stageBox.size) * 0.5 - 8) : 280;
    const bounded = { x: clamp(rawX, -limitX, limitX), y: clamp(rawY, -limitY, limitY) };
    sess.curOffsetX = bounded.x;
    sess.curOffsetY = bounded.y;
    if (stageRef.current) {
      stageRef.current.style.transform = `translate3d(${bounded.x.toFixed(1)}px, ${bounded.y.toFixed(1)}px, 0)`;
    }
    dragTiltRef.current = clamp(deltaX * 0.55, -7, 7);
    applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
  };

  const handleStagePointerEnd = (ev: ReactPointerEvent<HTMLDivElement>) => {
    const sess = dragSessionRef.current;
    if (!sess || sess.pointerId !== ev.pointerId) return;
    if (ev.currentTarget.hasPointerCapture(ev.pointerId)) {
      ev.currentTarget.releasePointerCapture(ev.pointerId);
    }
    const wasMoved = sess.moved;
    const finalX = sess.curOffsetX;
    const finalY = sess.curOffsetY;
    dragSessionRef.current = null;
    setIsDragging(false);
    dragTiltRef.current = 0;
    applyGazeTiltDom(gazeCurrentRef.current.x, gazeCurrentRef.current.y);
    if (wasMoved) {
      setStageBox((prev) => ({ ...prev, offsetX: finalX, offsetY: finalY }));
    } else {
      triggerPetReaction();
      onClick?.();
    }
  };

  const nudgeStageSize = useCallback(
    (delta: number) => {
      const parentEl = stageRef.current?.parentElement;
      const viewportCap = parentEl
        ? Math.max(minSize, Math.min(maxSize, Math.min(parentEl.clientWidth - 24, parentEl.clientHeight - 24)))
        : maxSize;
      setStageBox((prev) => {
        const nextSize = clamp(prev.size + delta, minSize, viewportCap);
        const bounded = clampOffsetsToParent(prev.offsetX, prev.offsetY, nextSize);
        return { ...prev, size: nextSize, offsetX: bounded.x, offsetY: bounded.y };
      });
    },
    [clampOffsetsToParent, minSize, maxSize],
  );

  const handleStageWheel = (ev: ReactWheelEvent<HTMLDivElement>) => {
    if (!draggableResizable || !ev.altKey) return;
    ev.preventDefault();
    nudgeStageSize(ev.deltaY < 0 ? 18 : -18);
  };

  const resetStageBox = () => {
    setStageBox({ offsetX: 0, offsetY: 0, size: defaultSize, roam: roamEnabled });
  };

  const presence = useMemo(
    () =>
      resolvePresenceState({
        hasPendingApproval,
        hasPendingDecision,
        activeDelegationCount,
        batchCompleted,
        isSpeaking,
        isListening,
        statusText,
        sending,
        moodLabel,
        moodCode,
      }),
    [
      hasPendingApproval,
      hasPendingDecision,
      activeDelegationCount,
      batchCompleted,
      isSpeaking,
      isListening,
      statusText,
      sending,
      moodLabel,
      moodCode,
    ],
  );

  const safeStates = pack?.states || EMPTY_STATES;
  const activeStateUrl = useMemo(
    () => resolveStateMediaURL(safeStates, presence.state, failedStateUrls),
    [safeStates, presence.state, failedStateUrls],
  );
  const officialPretunedPuppet = useMemo(() => {
    const key = (personaId || '').trim().toLowerCase();
    return key && Object.prototype.hasOwnProperty.call(pretunedRegistryMap, key)
      ? pretunedRegistryMap[key]
      : null;
  }, [personaId, pretunedRegistryMap]);
  const resolvedPuppetManifestUrl =
    pack?.mode === 'puppet' && pack.puppet?.manifestUrl
      ? pack.puppet.manifestUrl
      : (!pack || pack.mode === 'builtin') && officialPretunedPuppet
        ? officialPretunedPuppet.manifestUrl
        : '';
  const resolvedPuppetMasterUrl =
    pack?.mode === 'puppet' && pack.puppet?.masterUrl
      ? pack.puppet.masterUrl
      : (!pack || pack.mode === 'builtin') && officialPretunedPuppet
        ? officialPretunedPuppet.masterUrl
        : undefined;
  const useThreeD = NISOO_FEATURES.experimental3DStage && !threeDFailed && pack?.mode === '3d';
  const usePuppet = !useThreeD && !puppetFailed && Boolean(resolvedPuppetManifestUrl);
  const useLive2D =
    !useThreeD &&
    !usePuppet &&
    !live2dFailed &&
    pack?.mode === 'live2d' &&
    pack.live2d?.hasCubismCore &&
    Boolean(pack?.live2d?.modelJsonUrl);
  const useStates =
    !useThreeD &&
    !usePuppet &&
    (pack?.mode === 'states' ||
      (pack?.mode === 'live2d' && !useLive2D) ||
      (pack?.mode === 'puppet' && puppetFailed) ||
      (pack?.mode === '3d' && threeDFailed)) &&
    Boolean(activeStateUrl);
  const useFallbackVideo =
    !useThreeD && !usePuppet && !useLive2D && !useStates && Boolean(fallbackVideoUrl) && !failedStateUrls.has(fallbackVideoUrl || '');
  const useFallbackImage =
    !useThreeD &&
    !usePuppet &&
    !useLive2D &&
    !useStates &&
    !useFallbackVideo &&
    Boolean(fallbackImageUrl) &&
    !failedStateUrls.has(fallbackImageUrl || '');
  const hasVisualMedia = useStates || useFallbackVideo || useFallbackImage;
  const resolvedAvatarMode = useThreeD
    ? '3d'
    : usePuppet
      ? 'puppet'
      : useLive2D
        ? 'live2d'
        : pack?.mode || 'builtin';

  const handleStateMediaError = useCallback((badUrl: string) => {
    setFailedStateUrls((prev) => {
      if (prev.has(badUrl)) return prev;
      const next = new Set(prev);
      next.add(badUrl);
      return next;
    });
  }, []);

  const isRoamingActive = Boolean(draggableResizable && roamEnabled && stageBox.roam && !isDragging);

  const stageHeightPx = usePuppet ? Math.round(stageBox.size * 1.33) : stageBox.size;
  const stageStyle: CSSProperties | undefined = draggableResizable
    ? ({
        width: `${stageBox.size}px`,
        height: `${stageHeightPx}px`,
        transform: `translate3d(${stageBox.offsetX.toFixed(1)}px, ${stageBox.offsetY.toFixed(1)}px, 0)`,
        '--roam-x': `${roamRange.x}px`,
        '--roam-y': `${roamRange.y}px`,
      } as CSSProperties)
    : undefined;

  return (
    <div
      ref={stageRef}
      className={[
        'nisoo-char-stage',
        'nisoo-presence-stage',
        `is-time-${dayCycle}`,
        compact ? 'is-compact' : '',
        draggableResizable ? 'is-floating-frame' : '',
        isRoamingActive ? 'is-roaming' : '',
        hasVisualMedia ? 'has-state-media' : 'is-borderless-character',
        isDragging ? 'is-dragging' : '',
        dropActive ? 'is-drop-hover' : '',
      ]
        .filter(Boolean)
        .join(' ')}
      data-presence={presence.state}
      data-avatar-mode={resolvedAvatarMode}
      style={stageStyle}
      title={floatingHint || (draggableResizable ? '按住拖动位置 · 悬停顶部微控栏调整大小 · 点击互动' : undefined)}
      onPointerDown={handleStagePointerDown}
      onPointerMove={handleStagePointerMove}
      onPointerUp={handleStagePointerEnd}
      onPointerCancel={handleStagePointerEnd}
      onWheel={handleStageWheel}
      onClick={!draggableResizable ? () => { triggerPetReaction(); onClick?.(); } : undefined}
      onDoubleClick={onDoubleClick}
      onDragOver={(e) => {
        if (!onDropFiles) return;
        e.preventDefault();
        if (!dropActive) setDropActive(true);
      }}
      onDragLeave={() => setDropActive(false)}
      onDrop={(e) => {
        if (!onDropFiles) return;
        e.preventDefault();
        setDropActive(false);
        if (e.dataTransfer?.files?.length) {
          onDropFiles(e.dataTransfer.files);
        }
      }}
    >
      <VoiceGroundGlow
        accent={presence.accent}
        isSpeaking={isSpeaking}
        isListening={isListening}
        speakingLevel={speakingLevel}
      />

      {draggableResizable ? (
        <div className="nisoo-avatar-float-controls" data-avatar-control="true">
          <span className="nisoo-avatar-drag-chip" title="按住角色即可自由拖动">
            <Move size={11} />
            <span>{Math.round(stageBox.size)}px</span>
          </span>
          <button
            type="button"
            className="nisoo-avatar-mini-btn"
            onClick={(e) => {
              e.stopPropagation();
              nudgeStageSize(-24);
            }}
            title="缩小形象"
            aria-label="缩小形象"
          >
            <Minus size={11} />
          </button>
          <button
            type="button"
            className="nisoo-avatar-mini-btn"
            onClick={(e) => {
              e.stopPropagation();
              nudgeStageSize(24);
            }}
            title="放大形象"
            aria-label="放大形象"
          >
            <Plus size={11} />
          </button>
          {roamEnabled ? (
            <button
              type="button"
              className={`nisoo-avatar-mini-btn${stageBox.roam ? ' is-active' : ''}`}
              onClick={(e) => {
                e.stopPropagation();
                setStageBox((prev) => ({ ...prev, roam: !prev.roam }));
              }}
              title={stageBox.roam ? '暂停自由漫游' : '开启自由漫游'}
              aria-label={stageBox.roam ? '暂停自由漫游' : '开启自由漫游'}
            >
              <Compass size={11} />
            </button>
          ) : null}
          <button
            type="button"
            className="nisoo-avatar-mini-btn"
            onClick={(e) => {
              e.stopPropagation();
              resetStageBox();
            }}
            title="恢复默认位置与大小"
            aria-label="恢复默认位置与大小"
          >
            <RotateCcw size={11} />
          </button>
        </div>
      ) : null}

      <div className="nisoo-char-roam-layer">
        <div className="nisoo-char-breathe-layer">
          <div ref={gazeTiltLayerRef} className="nisoo-char-gaze-layer">
            <div className="nisoo-char-viewport">
              {useThreeD ? (
                <Suspense fallback={<div className="nisoo-stage-loading">唤醒 3D 形象…</div>}>
                  <ThreeDStageCanvas
                    personaId={personaId}
                    personaName={personaName}
                    modelUrl={pack.model3d?.modelUrl}
                    format={pack.model3d?.format}
                    presenceState={presence.state}
                    speakingLevel={speakingLevel}
                    isSpeaking={isSpeaking}
                    petReact={petReact}
                    compact={compact}
                    paused={isStagePaused}
                    interactiveRotate={!draggableResizable}
                    onError={setThreeDFailed}
                    ariaLabel={`${personaName || '伙伴'} 3D 交互形象（${presence.label}）`}
                  />
                </Suspense>
              ) : usePuppet && resolvedPuppetManifestUrl ? (
                <Suspense fallback={<div className="nisoo-stage-loading">唤醒 2.5D 动效…</div>}>
                  <PuppetStageCanvas
                    manifestUrl={resolvedPuppetManifestUrl}
                    masterUrlFallback={resolvedPuppetMasterUrl}
                    presenceState={presence.state}
                    speakingLevel={speakingLevel}
                    isSpeaking={isSpeaking}
                    compact={compact}
                    paused={isStagePaused}
                    onLoadFailure={setPuppetFailed}
                    ariaLabel={`${personaName || '伙伴'} 2.5D 动效形象（${presence.label}）`}
                  />
                </Suspense>
              ) : useLive2D && pack.live2d?.modelJsonUrl ? (
                <Suspense fallback={<div className="nisoo-stage-loading">唤醒 Live2D…</div>}>
                  <Live2DStageCanvas
                    modelJsonUrl={pack.live2d.modelJsonUrl}
                    cubismCoreUrl={pack.live2d.cubismCoreUrl}
                    hasCubismCore={Boolean(pack.live2d.hasCubismCore)}
                    presenceState={presence.state}
                    speakingLevel={speakingLevel}
                    isSpeaking={isSpeaking}
                    compact={compact}
                    paused={isStagePaused}
                    onLoadFailure={setLive2dFailed}
                  />
                </Suspense>
              ) : expressionItems && EXPRESSION_EMOTIONS.some((e) => Boolean(expressionItems[e])) ? (
                <div className="nisoo-expression-stack" aria-label={`${personaName || '伙伴'} 表情舞台（${EXPRESSION_EMOTION_LABELS[activeEmotion]}）`}>
                  {EXPRESSION_EMOTIONS.filter((e) => Boolean(expressionItems[e])).map((emo) => {
                    const targetEmo = expressionItems[activeEmotion] ? activeEmotion : (expressionItems.neutral ? 'neutral' : emo);
                    return (
                      <img
                        key={emo}
                        src={resolveMediaUrl(expressionItems[emo])}
                        alt={`${personaName || '伙伴'} ${EXPRESSION_EMOTION_LABELS[emo]}`}
                        className={`nisoo-expression-layer${emo === targetEmo ? ' is-shown' : ''}`}
                      />
                    );
                  })}
                </div>
              ) : useStates ? (
                <ChibiStateStageMedia
                  url={activeStateUrl}
                  paused={isStagePaused}
                  alt={`${personaName || '伙伴'} 动态形象（${presence.label}）`}
                  onMediaError={handleStateMediaError}
                />
              ) : useFallbackVideo && fallbackVideoUrl ? (
                <ChibiStateStageMedia
                  url={fallbackVideoUrl}
                  forceVideo
                  paused={isStagePaused}
                  alt={`${personaName || '伙伴'} 角色动态形象`}
                  onMediaError={handleStateMediaError}
                />
              ) : useFallbackImage && fallbackImageUrl ? (
                <ChibiStateStageMedia
                  url={fallbackImageUrl}
                  paused={isStagePaused}
                  alt={`${personaName || '伙伴'} 角色形象`}
                  onMediaError={handleStateMediaError}
                />
              ) : (
                <InteractiveBuiltinStageRig
                  personaId={personaId}
                  personaName={personaName}
                  stateLabel={presence.label}
                  accent={presence.accent}
                  speakingLevel={speakingLevel}
                  isSpeaking={isSpeaking}
                  petReact={petReact}
                  compact={compact}
                  paused={isStagePaused}
                />
              )}
            </div>
          </div>
        </div>
      </div>

      {dropActive ? (
        <div className="nisoo-drop-callout">松手交给 {personaName || '伙伴'} 处理文件</div>
      ) : null}
    </div>
  );
});
