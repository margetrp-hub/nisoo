import {
  forwardRef,
  memo,
  useCallback,
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import { speakingLevelStore } from '../chat/speakingLevelStore';
import type { PresenceStateCode } from './avatarPackApi';
import { usePrefersReducedMotion, useStageVisibilityPaused } from './ChibiStateStageMedia';
import {
  computeRestPoseDiff,
  createPuppetRenderer,
  DEFAULT_PUPPET_POSE,
  normalizePuppetManifest,
  presenceStateToPuppetTarget,
  PuppetPhysicsController,
  resolvePuppetAssetUrl,
  type PuppetManifestV1,
  type PuppetPoseParams,
  type PuppetRenderAssets,
  type PuppetRendererHandle,
  type RestPoseDiffReport,
} from './puppetEngine';

export interface PuppetStageCanvasHandle {
  runRestPoseDiff: () => RestPoseDiffReport | null;
}

type PinKey = 'head' | 'eyeL' | 'eyeR' | 'mouth' | 'neck' | 'waist';

const PIN_ITEMS: ReadonlyArray<{ key: PinKey; label: string }> = [
  { key: 'head', label: '头部' },
  { key: 'eyeL', label: '左眼' },
  { key: 'eyeR', label: '右眼' },
  { key: 'mouth', label: '嘴部' },
  { key: 'neck', label: '脖颈' },
  { key: 'waist', label: '腰部' },
];

function loadImageElement(src: string, signal?: AbortSignal): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    if (!src) {
      reject(new Error('empty image url'));
      return;
    }
    if (signal?.aborted) {
      reject(new DOMException('Aborted', 'AbortError'));
      return;
    }
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.decoding = 'async';
    const onAbort = () => {
      img.onload = null;
      img.onerror = null;
      img.src = '';
      reject(new DOMException('Aborted', 'AbortError'));
    };
    signal?.addEventListener('abort', onAbort, { once: true });
    img.onload = () => {
      signal?.removeEventListener('abort', onAbort);
      resolve(img);
    };
    img.onerror = () => {
      signal?.removeEventListener('abort', onAbort);
      reject(new Error(`failed to load puppet asset: ${src}`));
    };
    img.src = src;
  });
}

function getContainBox(cw: number, ch: number, iw: number, ih: number) {
  const safeCw = Math.max(1, cw);
  const safeCh = Math.max(1, ch);
  const safeIw = Math.max(1, iw);
  const safeIh = Math.max(1, ih);
  const scale = Math.min(safeCw / safeIw, safeCh / safeIh);
  const w = safeIw * scale;
  const h = safeIh * scale;
  return { x: (safeCw - w) * 0.5, y: (safeCh - h) * 0.5, w, h };
}

function readPinCoords(manifest: PuppetManifestV1, key: PinKey): [number, number] {
  switch (key) {
    case 'head':
      return manifest.pivots.head;
    case 'neck':
      return manifest.pivots.neck;
    case 'waist':
      return manifest.pivots.waist;
    case 'eyeL':
      return manifest.eyes.l;
    case 'eyeR':
      return manifest.eyes.r;
    case 'mouth':
      return [manifest.mouth.x, manifest.mouth.y];
  }
}

function writePinCoords(manifest: PuppetManifestV1, key: PinKey, nx: number, ny: number): PuppetManifestV1 {
  const cx = Math.max(0.04, Math.min(0.96, Number(nx.toFixed(4))));
  const cy = Math.max(0.04, Math.min(0.96, Number(ny.toFixed(4))));
  switch (key) {
    case 'head':
      return { ...manifest, pivots: { ...manifest.pivots, head: [cx, cy] } };
    case 'neck':
      return { ...manifest, pivots: { ...manifest.pivots, neck: [cx, cy] } };
    case 'waist':
      return { ...manifest, pivots: { ...manifest.pivots, waist: [cx, cy] } };
    case 'eyeL':
      return { ...manifest, eyes: { ...manifest.eyes, l: [cx, cy] } };
    case 'eyeR':
      return { ...manifest, eyes: { ...manifest.eyes, r: [cx, cy] } };
    case 'mouth':
      return { ...manifest, mouth: { ...manifest.mouth, x: cx, y: cy } };
  }
}

export const PuppetStageCanvas = memo(
  forwardRef<
    PuppetStageCanvasHandle,
    {
      manifestUrl?: string;
      masterUrlFallback?: string;
      manifest?: PuppetManifestV1 | null;
      masterImage?: HTMLImageElement | null;
      partImages?: Map<string, HTMLImageElement>;
      presenceState?: PresenceStateCode;
      isSpeaking?: boolean;
      speakingLevel?: number;
      poseOverride?: Partial<PuppetPoseParams>;
      simulateSpeech?: boolean;
      mouseFollow?: boolean;
      showPins?: boolean;
      onUpdateManifest?: (next: PuppetManifestV1) => void;
      onBackendChange?: (backend: 'webgl2' | 'canvas2d') => void;
      onLoadFailure?: (failed: boolean) => void;
      compact?: boolean;
      paused?: boolean;
      className?: string;
      ariaLabel?: string;
    }
  >(function PuppetStageCanvas(
    {
      manifestUrl,
      masterUrlFallback,
      manifest: controlledManifest,
      masterImage: controlledMaster,
      partImages: controlledParts,
      presenceState = 'idle',
      isSpeaking = false,
      speakingLevel,
      poseOverride,
      simulateSpeech = false,
      mouseFollow = true,
      showPins = false,
      onUpdateManifest,
      onBackendChange,
      onLoadFailure,
      compact = false,
      paused = false,
      className = '',
      ariaLabel = '2.5D 动效角色舞台',
    },
    ref,
  ) {
    const hostRef = useRef<HTMLDivElement | null>(null);
    const canvasRef = useRef<HTMLCanvasElement | null>(null);
    const rendererRef = useRef<PuppetRendererHandle | null>(null);
    const physicsRef = useRef<PuppetPhysicsController>(new PuppetPhysicsController());

    const [remoteManifest, setRemoteManifest] = useState<PuppetManifestV1 | null>(null);
    const [remoteAssets, setRemoteAssets] = useState<PuppetRenderAssets>({ master: null, parts: new Map() });
    const [hostSize, setHostSize] = useState({ w: 300, h: 400 });
    const [draggingPin, setDraggingPin] = useState<PinKey | null>(null);

    const activeManifest = controlledManifest ?? remoteManifest;
    const activeAssetsRef = useRef<PuppetRenderAssets>({ master: null, parts: new Map() });
    activeAssetsRef.current = controlledManifest
      ? { master: controlledMaster ?? null, parts: controlledParts ?? new Map() }
      : remoteAssets;

    const manifestRef = useRef<PuppetManifestV1 | null>(activeManifest);
    manifestRef.current = activeManifest;
    const presenceRef = useRef<PresenceStateCode>(presenceState);
    presenceRef.current = presenceState;
    const isSpeakingRef = useRef(isSpeaking);
    isSpeakingRef.current = isSpeaking;
    const speakingPropRef = useRef(speakingLevel);
    speakingPropRef.current = speakingLevel;
    const storeSpeakingRef = useRef(0);
    const poseOverrideRef = useRef(poseOverride);
    poseOverrideRef.current = poseOverride;
    const simulateSpeechRef = useRef(simulateSpeech);
    simulateSpeechRef.current = simulateSpeech;
    const mouseFollowRef = useRef(mouseFollow);
    mouseFollowRef.current = mouseFollow;
    const pointerTargetRef = useRef({ x: 0, y: 0 });
    const onLoadFailureRef = useRef(onLoadFailure);
    onLoadFailureRef.current = onLoadFailure;
    const onBackendChangeRef = useRef(onBackendChange);
    onBackendChangeRef.current = onBackendChange;

    const visibilityPaused = useStageVisibilityPaused(hostRef, paused);
    const reducedMotion = usePrefersReducedMotion();
    const reducedMotionRef = useRef(reducedMotion);
    reducedMotionRef.current = reducedMotion;

    useImperativeHandle(
      ref,
      () => ({
        runRestPoseDiff: () => {
          if (!manifestRef.current) return null;
          return computeRestPoseDiff(manifestRef.current, activeAssetsRef.current);
        },
      }),
      [],
    );

    // Zero-re-render subscription to real-time TTS/voice audio amplitude
    useEffect(() => {
      if (!isSpeaking || speakingLevel !== undefined) {
        storeSpeakingRef.current = 0;
        return;
      }
      storeSpeakingRef.current = speakingLevelStore.get();
      return speakingLevelStore.subscribe(() => {
        storeSpeakingRef.current = speakingLevelStore.get();
      });
    }, [isSpeaking, speakingLevel]);

    // Remote manifest + image loader (used in live /chat stage)
    useEffect(() => {
      if (controlledManifest || !manifestUrl) return;
      const controller = new AbortController();
      let active = true;

      void (async () => {
        try {
          const resp = await fetch(manifestUrl, {
            credentials: 'include',
            signal: controller.signal,
          });
          if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
          const json = (await resp.json()) as unknown;
          if (!active || controller.signal.aborted) return;
          const parsed = normalizePuppetManifest(json);

          const masterSrc = parsed.master
            ? resolvePuppetAssetUrl(parsed.master, manifestUrl)
            : masterUrlFallback || '';

          const nextParts = new Map<string, HTMLImageElement>();
          const [masterResult] = await Promise.all([
            masterSrc ? loadImageElement(masterSrc, controller.signal).catch(() => null) : Promise.resolve(null),
            ...parsed.parts.map(async (part) => {
              const partUrl = resolvePuppetAssetUrl(part.src, manifestUrl);
              try {
                const img = await loadImageElement(partUrl, controller.signal);
                if (active && !controller.signal.aborted) {
                  nextParts.set(part.id, img);
                }
              } catch {
                // Skip optional failed part cleanly
              }
            }),
          ]);

          if (!active || controller.signal.aborted) return;
          if (!masterResult && nextParts.size === 0) {
            onLoadFailureRef.current?.(true);
            return;
          }
          setRemoteManifest(parsed);
          setRemoteAssets({ master: masterResult, parts: nextParts });
          onLoadFailureRef.current?.(false);
        } catch (err) {
          if (!active || (err instanceof DOMException && err.name === 'AbortError')) return;
          onLoadFailureRef.current?.(true);
        }
      })();

      return () => {
        active = false;
        controller.abort();
      };
    }, [controlledManifest, manifestUrl, masterUrlFallback]);

    // Track canvas size cleanly with DPR <= 2
    useEffect(() => {
      const host = hostRef.current;
      const canvas = canvasRef.current;
      if (!host || !canvas) return;

      const syncSize = () => {
        const w = Math.max(120, Math.round(host.clientWidth));
        const h = Math.max(120, Math.round(host.clientHeight));
        // Supersample at >=2x on 1x displays so thin anime lineart stays razor-crisp with trilinear mipmaps.
        const dpr = Math.min(Math.max(window.devicePixelRatio || 1, 2), 3);
        const pw = Math.round(w * dpr);
        const ph = Math.round(h * dpr);
        if (canvas.width !== pw || canvas.height !== ph) {
          canvas.width = pw;
          canvas.height = ph;
        }
        setHostSize((prev) => (prev.w === w && prev.h === h ? prev : { w, h }));
      };

      syncSize();
      if (typeof ResizeObserver === 'undefined') return;
      const ro = new ResizeObserver(syncSize);
      ro.observe(host);
      return () => ro.disconnect();
    }, []);

    // Initialize WebGL2 / Canvas2D renderer with guaranteed GPU teardown
    useEffect(() => {
      const canvas = canvasRef.current;
      if (!canvas) return;
      const renderer = createPuppetRenderer(canvas, false);
      rendererRef.current = renderer;
      onBackendChangeRef.current?.(renderer.backend);
      return () => {
        renderer.dispose();
        rendererRef.current = null;
      };
    }, []);

    // Pointer tracking for smooth mouse gaze/head follow
    useEffect(() => {
      if (visibilityPaused || !mouseFollow || typeof window === 'undefined') {
        pointerTargetRef.current = { x: 0, y: 0 };
        return;
      }
      const onPointerMove = (ev: PointerEvent) => {
        if (ev.pointerType === 'touch') return;
        const rect = hostRef.current?.getBoundingClientRect();
        if (rect && rect.width > 0 && rect.height > 0) {
          const cx = rect.left + rect.width * 0.5;
          const cy = rect.top + rect.height * 0.42;
          const nx = Math.max(-1, Math.min(1, (ev.clientX - cx) / Math.max(240, rect.width * 1.1)));
          const ny = Math.max(-1, Math.min(1, (ev.clientY - cy) / Math.max(240, rect.height * 1.1)));
          pointerTargetRef.current = { x: nx, y: ny };
        }
      };
      const onBlur = () => {
        pointerTargetRef.current = { x: 0, y: 0 };
      };
      window.addEventListener('pointermove', onPointerMove, { passive: true });
      window.addEventListener('blur', onBlur);
      return () => {
        window.removeEventListener('pointermove', onPointerMove);
        window.removeEventListener('blur', onBlur);
      };
    }, [visibilityPaused, mouseFollow]);

    // 60fps demand-aware animation loop (stops completely when visibilityPaused)
    useEffect(() => {
      if (visibilityPaused) return;
      let rafId = 0;
      let lastTs = performance.now();
      const startTs = lastTs;

      const tick = (now: number) => {
        rafId = window.requestAnimationFrame(tick);
        const dt = (now - lastTs) / 1000;
        lastTs = now;
        const timeSec = (now - startTs) / 1000;

        const renderer = rendererRef.current;
        const manifest = manifestRef.current;
        const assets = activeAssetsRef.current;
        if (!renderer || !manifest || (!assets.master && assets.parts.size === 0)) return;

        const statePose = presenceStateToPuppetTarget(presenceRef.current, timeSec);
        const override = poseOverrideRef.current;
        const ptr = mouseFollowRef.current ? pointerTargetRef.current : { x: 0, y: 0 };

        // Lip-sync amplitude from prop, store, or speech simulator
        const rawLevel =
          speakingPropRef.current !== undefined
            ? speakingPropRef.current
            : isSpeakingRef.current
              ? storeSpeakingRef.current
              : 0;
        const simulatedMouth = simulateSpeechRef.current
          ? Math.max(0, 0.34 + Math.sin(timeSec * 13.5) * 0.24 + Math.sin(timeSec * 23.2) * 0.14)
          : 0;
        const liveMouth = isSpeakingRef.current ? Math.min(1, Math.max(0.18, rawLevel * 1.65)) : 0;

        const target: PuppetPoseParams = {
          ...DEFAULT_PUPPET_POSE,
          ...statePose,
          yaw: Math.max(-1, Math.min(1, (override?.yaw ?? statePose.yaw ?? 0) + ptr.x * 0.55)),
          pitch: Math.max(-1, Math.min(1, (override?.pitch ?? statePose.pitch ?? 0) + ptr.y * 0.45)),
          roll: Math.max(-1, Math.min(1, (override?.roll ?? statePose.roll ?? 0) + ptr.x * 0.18)),
          gazeX: Math.max(-1, Math.min(1, (override?.gazeX ?? statePose.gazeX ?? 0) + ptr.x * 0.72)),
          gazeY: Math.max(-1, Math.min(1, (override?.gazeY ?? statePose.gazeY ?? 0) + ptr.y * 0.62)),
          blink: override?.blink ?? statePose.blink ?? 0,
          happy: override?.happy ?? statePose.happy ?? 0,
          shy: override?.shy ?? statePose.shy ?? 0,
          browY: override?.browY ?? statePose.browY ?? 0,
          mouthOpen: Math.max(override?.mouthOpen ?? 0, liveMouth, simulatedMouth),
          mouthForm: override?.mouthForm ?? statePose.mouthForm ?? 0.15,
          breathScale: override?.breathScale ?? statePose.breathScale ?? 1,
          physicsScale: override?.physicsScale ?? 1,
        };

        const frame = physicsRef.current.step(dt, target, manifest.physics, {
          reducedMotion: reducedMotionRef.current,
          autoBlink: (override?.blink ?? 0) < 0.05 && presenceRef.current !== 'sleeping',
        });

        renderer.render(manifest, assets, frame);
      };

      rafId = window.requestAnimationFrame(tick);
      return () => {
        window.cancelAnimationFrame(rafId);
      };
    }, [visibilityPaused]);

    const refImage = activeAssetsRef.current.master || activeAssetsRef.current.parts.values().next().value || null;
    const containBox = getContainBox(
      hostSize.w,
      hostSize.h,
      refImage?.naturalWidth || activeManifest?.width || 720,
      refImage?.naturalHeight || activeManifest?.height || 1080,
    );

    const updatePinFromPointer = useCallback(
      (pin: PinKey, clientX: number, clientY: number) => {
        if (!activeManifest || !onUpdateManifest || !hostRef.current) return;
        const rect = hostRef.current.getBoundingClientRect();
        const localX = clientX - rect.left;
        const localY = clientY - rect.top;
        const nx = (localX - containBox.x) / Math.max(1, containBox.w);
        const ny = (localY - containBox.y) / Math.max(1, containBox.h);
        onUpdateManifest(writePinCoords(activeManifest, pin, nx, ny));
      },
      [activeManifest, containBox.h, containBox.w, containBox.x, containBox.y, onUpdateManifest],
    );

    const handlePinDown = (pin: PinKey, ev: ReactPointerEvent<HTMLButtonElement>) => {
      ev.stopPropagation();
      ev.currentTarget.setPointerCapture(ev.pointerId);
      setDraggingPin(pin);
      updatePinFromPointer(pin, ev.clientX, ev.clientY);
    };

    const handlePinMove = (pin: PinKey, ev: ReactPointerEvent<HTMLButtonElement>) => {
      if (draggingPin !== pin) return;
      ev.stopPropagation();
      updatePinFromPointer(pin, ev.clientX, ev.clientY);
    };

    const handlePinUp = (pin: PinKey, ev: ReactPointerEvent<HTMLButtonElement>) => {
      if (draggingPin !== pin) return;
      ev.stopPropagation();
      if (ev.currentTarget.hasPointerCapture(ev.pointerId)) {
        ev.currentTarget.releasePointerCapture(ev.pointerId);
      }
      setDraggingPin(null);
    };

    return (
      <div
        ref={hostRef}
        className={`puppet-stage-canvas-host${compact ? ' is-compact' : ''}${className ? ` ${className}` : ''}`}
        style={{ position: 'relative', width: '100%', height: '100%' }}
      >
        <canvas
          ref={canvasRef}
          className="puppet-stage-canvas"
          style={{ display: 'block', width: '100%', height: '100%' }}
          role="img"
          aria-label={ariaLabel}
        />
        {showPins && activeManifest && onUpdateManifest ? (
          <div className="puppet-pins-layer" aria-label="动效校准锚点">
            {PIN_ITEMS.map(({ key, label }) => {
              const [nx, ny] = readPinCoords(activeManifest, key);
              const px = containBox.x + nx * containBox.w;
              const py = containBox.y + ny * containBox.h;
              return (
                <button
                  key={key}
                  type="button"
                  className="puppet-pin-handle"
                  style={{ left: `${px}px`, top: `${py}px` }}
                  aria-label={`拖动校准${label}锚点`}
                  onPointerDown={(ev) => handlePinDown(key, ev)}
                  onPointerMove={(ev) => handlePinMove(key, ev)}
                  onPointerUp={(ev) => handlePinUp(key, ev)}
                  onPointerCancel={(ev) => handlePinUp(key, ev)}
                >
                  <span className="puppet-pin-dot" aria-hidden="true" />
                  <span>{label}</span>
                </button>
              );
            })}
          </div>
        ) : null}
      </div>
    );
  }),
);
