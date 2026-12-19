import { memo, useEffect, useRef, useState } from 'react';
import { speakingLevelStore } from '../chat/speakingLevelStore';
import type { PresenceStateCode } from './avatarPackApi';
import { usePrefersReducedMotion, useStageVisibilityPaused } from './ChibiStateStageMedia';

interface CubismMocInstance {
  _ptr?: number;
}

interface CubismModelInstance {
  parameters: {
    ids: string[];
    values: Float32Array;
    minimumValues: Float32Array;
    maximumValues: Float32Array;
    defaultValues: Float32Array;
  };
  drawables: {
    count: number;
    renderOrders: Int32Array;
    opacities: Float32Array;
    textureIndices: Int32Array;
    dynamicFlags: Uint8Array;
    vertexPositions: Float32Array[];
    vertexUvs: Float32Array[];
    indices: Uint16Array[];
  };
  canvasinfo: {
    CanvasWidth: number;
    CanvasHeight: number;
    PixelsPerUnit: number;
    CanvasOriginX: number;
    CanvasOriginY: number;
  };
  update: () => void;
  release?: () => void;
}

interface CubismCoreGlobal {
  Moc: {
    fromArrayBuffer: (buf: ArrayBuffer) => CubismMocInstance | null;
  };
  Model: {
    fromMoc: (moc: CubismMocInstance) => CubismModelInstance | null;
  };
}

let cubismScriptPromise: Promise<boolean> | null = null;

function ensureCubismCoreLoaded(coreUrl?: string): Promise<boolean> {
  if (typeof window === 'undefined') return Promise.resolve(false);
  const w = window as unknown as { Live2DCubismCore?: CubismCoreGlobal };
  if (w.Live2DCubismCore) return Promise.resolve(true);
  if (!coreUrl) return Promise.resolve(false);
  if (cubismScriptPromise) return cubismScriptPromise;
  cubismScriptPromise = new Promise((resolve) => {
    const script = document.createElement('script');
    script.src = coreUrl;
    script.async = true;
    script.onload = () => resolve(Boolean((window as unknown as { Live2DCubismCore?: CubismCoreGlobal }).Live2DCubismCore));
    script.onerror = () => {
      cubismScriptPromise = null;
      resolve(false);
    };
    document.head.appendChild(script);
  });
  return cubismScriptPromise;
}

type Model3JSON = {
  FileReferences?: {
    Moc?: string;
    Textures?: string[];
  };
  Groups?: Array<{
    Name?: string;
    Ids?: string[];
  }>;
};

function resolveRelativeAssetURL(baseModelURL: string, rel: string): string {
  try {
    const u = new URL(baseModelURL, window.location.origin);
    const idx = u.pathname.lastIndexOf('/');
    const dir = idx >= 0 ? u.pathname.slice(0, idx + 1) : '/';
    const cleanRel = rel.replace(/^\/+/, '');
    return `${u.origin}${dir}${cleanRel}${u.search}`;
  } catch {
    return rel;
  }
}

export const Live2DStageCanvas = memo(function Live2DStageCanvas({
  modelJsonUrl,
  cubismCoreUrl,
  hasCubismCore,
  presenceState,
  speakingLevel,
  isSpeaking,
  compact = false,
  paused = false,
  onReady,
  onLoadFailure,
}: {
  modelJsonUrl?: string;
  cubismCoreUrl?: string;
  hasCubismCore?: boolean;
  presenceState: PresenceStateCode;
  speakingLevel?: number;
  isSpeaking: boolean;
  compact?: boolean;
  paused?: boolean;
  onReady?: (ready: boolean) => void;
  onLoadFailure?: (failed: boolean) => void;
}) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const pointerTarget = useRef({ x: 0, y: 0 });
  const livePropsRef = useRef({ presenceState, speakingLevel, isSpeaking });
  livePropsRef.current = { presenceState, speakingLevel, isSpeaking };
  const onReadyRef = useRef(onReady);
  onReadyRef.current = onReady;
  const onLoadFailureRef = useRef(onLoadFailure);
  onLoadFailureRef.current = onLoadFailure;
  const reducedMotion = usePrefersReducedMotion();
  const reducedMotionRef = useRef(reducedMotion);
  reducedMotionRef.current = reducedMotion;
  const isPaused = useStageVisibilityPaused(containerRef, paused);
  const pausedRef = useRef(isPaused);
  pausedRef.current = isPaused;
  const resumeWebglRef = useRef<(() => void) | null>(null);

  const [engineMode, setEngineMode] = useState<'loading' | 'webgl' | 'error'>('loading');
  useEffect(() => onLoadFailureRef.current?.(engineMode === 'error'), [engineMode]);
  const [errorMsg, setErrorMsg] = useState('');

  useEffect(() => {
    if (!isPaused) {
      resumeWebglRef.current?.();
    }
  }, [isPaused, reducedMotion, presenceState, isSpeaking]);

  useEffect(() => {
    if (isPaused) return;
    const onMove = (ev: PointerEvent) => {
      if (typeof window === 'undefined' || ev.pointerType === 'touch') return;
      const nx = Math.max(-1, Math.min(1, (ev.clientX / window.innerWidth) * 2 - 1));
      const ny = Math.max(-1, Math.min(1, (ev.clientY / window.innerHeight) * 2 - 1));
      pointerTarget.current = { x: nx, y: ny };
      resumeWebglRef.current?.();
    };
    window.addEventListener('pointermove', onMove, { passive: true });
    return () => window.removeEventListener('pointermove', onMove);
  }, [isPaused]);

  useEffect(() => {
    onReadyRef.current?.(false);
    let cancelled = false;
    let rafId = 0;
    let contextLost = false;
    const controller = new AbortController();
    const loadingImages: HTMLImageElement[] = [];
    const glCleanupTasks: Array<() => void> = [];
    let modelInstance: CubismModelInstance | null = null;
    let canvasForEvents: HTMLCanvasElement | null = null;
    let onContextLost: ((ev: Event) => void) | null = null;
    let onContextRestored: (() => void) | null = null;

    const runGlCleanup = () => {
      for (let i = glCleanupTasks.length - 1; i >= 0; i--) {
        try {
          glCleanupTasks[i]();
        } catch {
          // ignore cleanup errors on lost context
        }
      }
      glCleanupTasks.length = 0;
    };

    async function boot() {
      if (!modelJsonUrl) {
        setEngineMode('error');
        setErrorMsg('尚未检测到 .model3.json 文件');
        return;
      }
      setEngineMode('loading');
      setErrorMsg('');

      let modelMeta: Model3JSON;
      try {
        const resp = await fetch(modelJsonUrl, { credentials: 'include', signal: controller.signal });
        if (!resp.ok) throw new Error(`加载 model3.json 失败 (${resp.status})`);
        modelMeta = (await resp.json()) as Model3JSON;
      } catch (err) {
        if (!cancelled) {
          setEngineMode('error');
          setErrorMsg(err instanceof Error ? err.message : '读取 Live2D 配置失败');
        }
        return;
      }

      const textures = modelMeta.FileReferences?.Textures || [];
      if (!textures.length) {
        if (!cancelled) setEngineMode('error');
        return;
      }
      const mocRel = modelMeta.FileReferences?.Moc || '';
      const canTryCubism = Boolean(mocRel && hasCubismCore && cubismCoreUrl);
      const coreReady = canTryCubism ? await ensureCubismCoreLoaded(cubismCoreUrl) : false;
      if (cancelled) return;

      const w = window as unknown as { Live2DCubismCore?: CubismCoreGlobal };
      if (!coreReady || !w.Live2DCubismCore) {
        setEngineMode('error');
        return;
      }

      try {
        const mocURL = resolveRelativeAssetURL(modelJsonUrl, mocRel);
        const mocResp = await fetch(mocURL, { credentials: 'include', signal: controller.signal });
        if (!mocResp.ok) throw new Error(`读取 moc3 失败 (${mocResp.status})`);
        const mocBuf = await mocResp.arrayBuffer();
        if (cancelled) return;

        const moc = w.Live2DCubismCore.Moc.fromArrayBuffer(mocBuf);
        if (!moc) throw new Error('解析 .moc3 模型失败');
        const model = w.Live2DCubismCore.Model.fromMoc(moc);
        if (!model) throw new Error('初始化 Live2D 模型实例失败');
        modelInstance = model;

        const canvas = canvasRef.current;
        if (!canvas) {
          setEngineMode('error');
          return;
        }
        const gl = canvas.getContext('webgl', { alpha: true, premultipliedAlpha: true, antialias: true });
        if (!gl) {
          setEngineMode('error');
          return;
        }

        canvasForEvents = canvas;
        onContextLost = (ev: Event) => {
          ev.preventDefault();
          contextLost = true;
          if (rafId) {
            cancelAnimationFrame(rafId);
            rafId = 0;
          }
        };
        onContextRestored = () => {
          contextLost = false;
          resumeWebglRef.current?.();
        };
        canvas.addEventListener('webglcontextlost', onContextLost);
        canvas.addEventListener('webglcontextrestored', onContextRestored);

        const vsSrc = `
          attribute vec2 aPos;
          attribute vec2 aUv;
          uniform vec2 uScale;
          uniform vec2 uOffset;
          varying vec2 vUv;
          void main() {
            vUv = vec2(aUv.x, 1.0 - aUv.y);
            gl_Position = vec4(aPos * uScale + uOffset, 0.0, 1.0);
          }
        `;
        const fsSrc = `
          precision mediump float;
          uniform sampler2D uTex;
          uniform float uOpacity;
          varying vec2 vUv;
          void main() {
            vec4 c = texture2D(uTex, vUv);
            gl_FragColor = vec4(c.rgb * c.a, c.a) * uOpacity;
          }
        `;

        const compileShader = (type: number, src: string) => {
          const sh = gl.createShader(type);
          if (!sh) throw new Error('shader alloc failed');
          glCleanupTasks.push(() => gl.deleteShader(sh));
          gl.shaderSource(sh, src);
          gl.compileShader(sh);
          if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
            throw new Error(gl.getShaderInfoLog(sh) || 'shader compile error');
          }
          return sh;
        };

        const vs = compileShader(gl.VERTEX_SHADER, vsSrc);
        const fs = compileShader(gl.FRAGMENT_SHADER, fsSrc);
        const prog = gl.createProgram()!;
        glCleanupTasks.push(() => gl.deleteProgram(prog));
        gl.attachShader(prog, vs);
        gl.attachShader(prog, fs);
        gl.linkProgram(prog);
        if (!gl.getProgramParameter(prog, gl.LINK_STATUS)) {
          throw new Error(gl.getProgramInfoLog(prog) || 'program link error');
        }

        // Cache uniform & attribute locations once after linkProgram.
        const uScaleLoc = gl.getUniformLocation(prog, 'uScale');
        const uOffsetLoc = gl.getUniformLocation(prog, 'uOffset');
        const uOpacityLoc = gl.getUniformLocation(prog, 'uOpacity');
        const uTexLoc = gl.getUniformLocation(prog, 'uTex');
        const aPos = gl.getAttribLocation(prog, 'aPos');
        const aUv = gl.getAttribLocation(prog, 'aUv');

        // Load all textures in parallel with cancellation support.
        const loadedImages = await Promise.all(
          textures.map(
            (texRel) =>
              new Promise<HTMLImageElement>((resolve, reject) => {
                const el = new Image();
                loadingImages.push(el);
                el.crossOrigin = 'anonymous';
                el.onload = () => resolve(el);
                el.onerror = () => reject(new Error(`加载纹理失败: ${texRel}`));
                el.src = resolveRelativeAssetURL(modelJsonUrl, texRel);
              }),
          ),
        );
        if (cancelled) return;

        const glTextures: WebGLTexture[] = [];
        for (const img of loadedImages) {
          const tex = gl.createTexture()!;
          glTextures.push(tex);
          glCleanupTasks.push(() => gl.deleteTexture(tex));
          gl.bindTexture(gl.TEXTURE_2D, tex);
          gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, 0);
          gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, img);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.LINEAR);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.LINEAR);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_S, gl.CLAMP_TO_EDGE);
          gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_WRAP_T, gl.CLAMP_TO_EDGE);
        }

        // Pre-upload static per-drawable UV & Index buffers once at boot; only vertex positions are dynamic.
        const drawableCount = model.drawables.count;
        const posBuf = gl.createBuffer()!;
        glCleanupTasks.push(() => gl.deleteBuffer(posBuf));

        const drawableUvBufs: Array<WebGLBuffer | null> = new Array(drawableCount).fill(null);
        const drawableIdxBufs: Array<WebGLBuffer | null> = new Array(drawableCount).fill(null);
        const drawableIdxCounts = new Int32Array(drawableCount);

        for (let i = 0; i < drawableCount; i++) {
          const uvs = model.drawables.vertexUvs[i];
          const indices = model.drawables.indices[i];
          if (!uvs || !indices || !indices.length) continue;

          const uBuf = gl.createBuffer()!;
          glCleanupTasks.push(() => gl.deleteBuffer(uBuf));
          gl.bindBuffer(gl.ARRAY_BUFFER, uBuf);
          gl.bufferData(gl.ARRAY_BUFFER, uvs, gl.STATIC_DRAW);
          drawableUvBufs[i] = uBuf;

          const iBuf = gl.createBuffer()!;
          glCleanupTasks.push(() => gl.deleteBuffer(iBuf));
          gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, iBuf);
          gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, indices, gl.STATIC_DRAW);
          drawableIdxBufs[i] = iBuf;
          drawableIdxCounts[i] = indices.length;
        }

        // Preallocate reusable render-order list & snapshot to skip per-frame allocation/sort.
        const orderList: number[] = Array.from({ length: drawableCount }, (_, idx) => idx);
        const lastRenderOrders = new Int32Array(drawableCount);
        let orderDirty = true;

        const lipSyncIds =
          modelMeta.Groups?.find((g) => g.Name === 'LipSync')?.Ids || ['ParamMouthOpenY'];
        const eyeBlinkIds =
          modelMeta.Groups?.find((g) => g.Name === 'EyeBlink')?.Ids || ['ParamEyeLOpen', 'ParamEyeROpen'];

        const paramMap = new Map<string, number>();
        model.parameters.ids.forEach((id, idx) => paramMap.set(id, idx));

        const setParam = (id: string, val: number) => {
          const idx = paramMap.get(id);
          if (idx === undefined) return;
          const min = model.parameters.minimumValues[idx];
          const max = model.parameters.maximumValues[idx];
          model.parameters.values[idx] = Math.max(min, Math.min(max, val));
        };

        const ppu = model.canvasinfo?.PixelsPerUnit || 1000;
        const cw = (model.canvasinfo?.CanvasWidth || 2000) / ppu;
        const ch = (model.canvasinfo?.CanvasHeight || 2000) / ppu;
        const fitScale = 1.9 / Math.max(cw, ch, 1);

        const size = compact ? 220 : 340;
        let cachedDpr = Math.min(window.devicePixelRatio || 1, 2);
        const syncCanvasSize = () => {
          const targetPx = Math.round(size * cachedDpr);
          if (canvas.width !== targetPx || canvas.height !== targetPx) {
            canvas.width = targetPx;
            canvas.height = targetPx;
          }
        };
        syncCanvasSize();

        let curX = 0;
        let curY = 0;
        let curMouth = 0;
        let lastTime = performance.now();
        let lastDrawAt = 0;
        let nextBlinkAt = lastTime + 2400;
        let blinkPhase = 0;
        let firstFrame = true;

        const drawFrame = (now: number) => {
          rafId = 0;
          if (cancelled || contextLost) return;
          if (pausedRef.current) return;

          const { presenceState: state, speakingLevel: propLevel, isSpeaking: speaking } = livePropsRef.current;
          const level = propLevel ?? (speaking ? speakingLevelStore.get() : 0);
          const reduced = reducedMotionRef.current;

          const gazeTargetX = state === 'sleeping' ? 0 : pointerTarget.current.x;
          const gazeTargetY = state === 'sleeping' ? -0.35 : pointerTarget.current.y;
          const pointerSettled =
            Math.abs(gazeTargetX - curX) < 0.002 && Math.abs(gazeTargetY - curY) < 0.002;
          const isActiveAnim = speaking || curMouth > 0.01 || blinkPhase > 0 || !pointerSettled;

          // Throttle idle breathing to ~24 FPS (42ms) to cut GPU power ~60%, ramping to 60 FPS on interaction/speech.
          if (!firstFrame && !reduced && !isActiveAnim && now - lastDrawAt < 42) {
            rafId = requestAnimationFrame(drawFrame);
            return;
          }

          const dt = Math.min(0.05, Math.max(0.001, (now - lastTime) / 1000));
          lastTime = now;
          lastDrawAt = now;

          const nextDpr = Math.min(window.devicePixelRatio || 1, 2);
          if (nextDpr !== cachedDpr) {
            cachedDpr = nextDpr;
            syncCanvasSize();
          }

          curX += (gazeTargetX - curX) * Math.min(1, dt * 8);
          curY += (gazeTargetY - curY) * Math.min(1, dt * 8);

          const mouthTarget = speaking ? Math.max(0.16, Math.min(1, level * 1.35)) : 0;
          curMouth += (mouthTarget - curMouth) * Math.min(1, dt * 18);

          if (!reduced && now >= nextBlinkAt && blinkPhase === 0) {
            blinkPhase = 1;
            nextBlinkAt = now + 2600 + Math.random() * 2800;
          }
          let eyeOpen = state === 'sleeping' ? 0.1 : 1;
          if (blinkPhase > 0) {
            blinkPhase += dt * 7;
            if (blinkPhase >= 2) {
              blinkPhase = 0;
            } else {
              eyeOpen = Math.abs(1 - blinkPhase);
            }
          }

          setParam('ParamAngleX', curX * 26);
          setParam('ParamAngleY', -curY * 22);
          setParam('ParamAngleZ', reduced ? 0 : curX * -8 + Math.sin(now * 0.0016) * 2.2);
          setParam('ParamBodyAngleX', curX * 9);
          setParam('ParamEyeBallX', curX * 0.9);
          setParam('ParamEyeBallY', -curY * 0.8);
          setParam('ParamBreath', reduced ? 0.5 : 0.5 + 0.5 * Math.sin(now * 0.0024));
          for (const id of eyeBlinkIds) setParam(id, eyeOpen);
          for (const id of lipSyncIds) setParam(id, curMouth);

          model.update();

          // Re-sort drawable order ONLY when renderOrders changed.
          const renderOrders = model.drawables.renderOrders;
          if (!orderDirty) {
            for (let i = 0; i < drawableCount; i++) {
              if (renderOrders[i] !== lastRenderOrders[i]) {
                orderDirty = true;
                break;
              }
            }
          }
          if (orderDirty) {
            lastRenderOrders.set(renderOrders);
            orderList.sort((a, b) => renderOrders[a] - renderOrders[b]);
            orderDirty = false;
          }

          gl.viewport(0, 0, canvas.width, canvas.height);
          gl.clearColor(0, 0, 0, 0);
          gl.clear(gl.COLOR_BUFFER_BIT);
          gl.enable(gl.BLEND);
          gl.blendFunc(gl.ONE, gl.ONE_MINUS_SRC_ALPHA);
          gl.useProgram(prog);
          gl.uniform2f(uScaleLoc, fitScale, fitScale);
          gl.uniform2f(uOffsetLoc, 0, -0.04);
          gl.uniform1i(uTexLoc, 0);
          gl.activeTexture(gl.TEXTURE0);
          gl.enableVertexAttribArray(aPos);
          gl.enableVertexAttribArray(aUv);

          let lastTexIdx = -1;
          let drawn = false;
          for (let k = 0; k < drawableCount; k++) {
            const idx = orderList[k];
            const opacity = model.drawables.opacities[idx];
            if (opacity <= 0.005) continue;
            const idxCount = drawableIdxCounts[idx];
            const uvBuf = drawableUvBufs[idx];
            const idxBuf = drawableIdxBufs[idx];
            const verts = model.drawables.vertexPositions[idx];
            if (!idxCount || !uvBuf || !idxBuf || !verts) continue;

            const texIdx = model.drawables.textureIndices[idx];
            if (texIdx !== lastTexIdx && texIdx >= 0 && texIdx < glTextures.length) {
              gl.bindTexture(gl.TEXTURE_2D, glTextures[texIdx]);
              lastTexIdx = texIdx;
            }

            gl.uniform1f(uOpacityLoc, opacity);

            gl.bindBuffer(gl.ARRAY_BUFFER, posBuf);
            gl.bufferData(gl.ARRAY_BUFFER, verts, gl.DYNAMIC_DRAW);
            gl.vertexAttribPointer(aPos, 2, gl.FLOAT, false, 0, 0);

            gl.bindBuffer(gl.ARRAY_BUFFER, uvBuf);
            gl.vertexAttribPointer(aUv, 2, gl.FLOAT, false, 0, 0);

            gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, idxBuf);
            gl.drawElements(gl.TRIANGLES, idxCount, gl.UNSIGNED_SHORT, 0);
            drawn = true;
          }
          if (firstFrame && drawn) {
            firstFrame = false;
            setEngineMode('webgl');
            onReadyRef.current?.(true);
          }

          // Under prefers-reduced-motion, stop continuous rAF once pose settles.
          if (reduced && pointerSettled && !speaking && curMouth <= 0.01) {
            return;
          }
          rafId = requestAnimationFrame(drawFrame);
        };

        resumeWebglRef.current = () => {
          if (cancelled || contextLost || pausedRef.current || rafId !== 0) return;
          lastTime = performance.now();
          rafId = requestAnimationFrame(drawFrame);
        };

        if (!pausedRef.current) {
          rafId = requestAnimationFrame(drawFrame);
        }
      } catch {
        runGlCleanup();
        if (!cancelled) {
          setEngineMode('error');
        }
      }
    }

    void boot();
    return () => {
      cancelled = true;
      controller.abort();
      for (const img of loadingImages) {
        img.onload = null;
        img.onerror = null;
        img.src = '';
      }
      onReadyRef.current?.(false);
      resumeWebglRef.current = null;
      if (rafId) cancelAnimationFrame(rafId);
      if (canvasForEvents && onContextLost) {
        canvasForEvents.removeEventListener('webglcontextlost', onContextLost);
      }
      if (canvasForEvents && onContextRestored) {
        canvasForEvents.removeEventListener('webglcontextrestored', onContextRestored);
      }
      runGlCleanup();
      modelInstance?.release?.();
    };
  }, [modelJsonUrl, cubismCoreUrl, hasCubismCore, compact]);

  return (
    <div className="erdai-l2d-stage" ref={containerRef}>
      <canvas ref={canvasRef} className="erdai-l2d-canvas" hidden={engineMode !== 'webgl'} />
      {engineMode === 'error' && !onReady && (
        <span role="status">{errorMsg || 'Live2D 未能载入，请检查模型和 Cubism Core。'}</span>
      )}
    </div>
  );
});
