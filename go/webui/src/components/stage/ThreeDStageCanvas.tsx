import * as THREE from 'three';
import { GLTFLoader, type GLTF } from 'three/examples/jsm/loaders/GLTFLoader.js';
import { RoomEnvironment } from 'three/examples/jsm/environments/RoomEnvironment.js';
import { memo, useEffect, useRef, useState } from 'react';
import { createResident } from '../homestead/roomResident';
import { speakingLevelStore } from '../chat/speakingLevelStore';
import { usePrefersReducedMotion, useStageVisibilityPaused } from './ChibiStateStageMedia';
import type { PresenceStateCode } from './avatarPackApi';

type MorphChannel = {
  influences: number[];
  index: number;
};

const MOUTH_MORPH_RE = /^(aa|a|fcl_mth_a|mouthopen|mouth_open|viseme_aa|jawopen|vrc\.v_aa|あ)$/i;
const BLINK_MORPH_RE = /^(blink|fcl_eye_close|eyesclosed|blink_l|blink_r|vrc\.blink|まばたき)$/i;

const TEXTURE_KEYS = [
  'map',
  'alphaMap',
  'aoMap',
  'bumpMap',
  'displacementMap',
  'emissiveMap',
  'envMap',
  'lightMap',
  'metalnessMap',
  'normalMap',
  'roughnessMap',
] as const;

function disposeMaterial(mat: THREE.Material): void {
  const rec = mat as unknown as Record<string, unknown>;
  for (const key of TEXTURE_KEYS) {
    const tex = rec[key];
    if (tex && typeof (tex as THREE.Texture).dispose === 'function') {
      (tex as THREE.Texture).dispose();
    }
  }
  mat.dispose();
}

function disposeObject3D(root: THREE.Object3D): void {
  root.traverse((obj) => {
    const mesh = obj as THREE.Mesh;
    if (mesh.geometry && typeof mesh.geometry.dispose === 'function') {
      mesh.geometry.dispose();
    }
    if (mesh.material) {
      if (Array.isArray(mesh.material)) {
        for (const m of mesh.material) disposeMaterial(m);
      } else {
        disposeMaterial(mesh.material);
      }
    }
  });
}

function collectMorphChannels(root: THREE.Object3D): {
  mouth: MorphChannel[];
  blink: MorphChannel[];
} {
  const mouth: MorphChannel[] = [];
  const blink: MorphChannel[] = [];
  root.traverse((obj) => {
    const mesh = obj as THREE.Mesh;
    const dict = mesh.morphTargetDictionary;
    const influences = mesh.morphTargetInfluences;
    if (!dict || !influences) return;
    for (const [name, idx] of Object.entries(dict)) {
      if (MOUTH_MORPH_RE.test(name)) {
        mouth.push({ influences, index: idx });
      } else if (BLINK_MORPH_RE.test(name)) {
        blink.push({ influences, index: idx });
      }
    }
  });
  return { mouth, blink };
}

export type ThreeDStageCanvasProps = {
  personaId: string;
  personaName?: string;
  modelUrl?: string;
  format?: string;
  presenceState?: PresenceStateCode;
  speakingLevel?: number;
  isSpeaking: boolean;
  petReact?: boolean;
  compact?: boolean;
  paused?: boolean;
  interactiveRotate?: boolean;
  ariaLabel?: string;
  onError?: (failed: boolean) => void;
};

/**
 * Lazy-loaded Three.js 3D interactive stage engine (`mode: "3d"`).
 * - Built-in mode (no custom `modelUrl`): renders the upgraded 22-character procedural 3D figure.
 * - Custom mode (`.glb` / `.vrm` `modelUrl`): loads via Three.js `GLTFLoader` with Box3 auto-framing,
 *   drag orbit rotation, breathing, and VRM/GLTF morph-target lip-sync & blinking.
 */
export const ThreeDStageCanvas = memo(function ThreeDStageCanvas({
  personaId,
  personaName,
  modelUrl,
  format,
  presenceState = 'idle',
  speakingLevel,
  isSpeaking,
  petReact = false,
  compact = false,
  paused = false,
  interactiveRotate = true,
  ariaLabel,
  onError,
}: ThreeDStageCanvasProps) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const visibilityPaused = useStageVisibilityPaused(hostRef, paused);
  const reducedMotion = usePrefersReducedMotion();
  const [loadingCustom, setLoadingCustom] = useState(Boolean(modelUrl));

  const stateRef = useRef({
    speakingLevel,
    isSpeaking,
    petReact,
    presenceState,
    paused: visibilityPaused,
    reducedMotion,
    interactiveRotate,
  });
  stateRef.current = {
    speakingLevel,
    isSpeaking,
    petReact,
    presenceState,
    paused: visibilityPaused,
    reducedMotion,
    interactiveRotate,
  };

  const onErrorRef = useRef(onError);
  onErrorRef.current = onError;
  const resumeLoopRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!visibilityPaused) {
      resumeLoopRef.current?.();
    }
  }, [visibilityPaused, reducedMotion]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return undefined;

    let disposed = false;
    let rafId = 0;
    const abortController = new AbortController();

    let renderer: THREE.WebGLRenderer;
    try {
      renderer = new THREE.WebGLRenderer({
        alpha: true,
        antialias: !compact,
        powerPreference: 'high-performance',
      });
    } catch {
      onErrorRef.current?.(true);
      return undefined;
    }

    renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
    renderer.outputColorSpace = THREE.SRGBColorSpace;
    renderer.toneMapping = THREE.ACESFilmicToneMapping;
    renderer.toneMappingExposure = 1.08;
    renderer.setClearColor(0x000000, 0);

    const canvas = renderer.domElement;
    canvas.className = 'nisoo-3d-stage-canvas';
    canvas.style.width = '100%';
    canvas.style.height = '100%';
    canvas.style.display = 'block';
    host.appendChild(canvas);

    const scene = new THREE.Scene();
    const pmrem = new THREE.PMREMGenerator(renderer);
    const envRoom = new RoomEnvironment();
    const envTarget = pmrem.fromScene(envRoom, 0.04);
    envRoom.dispose();
    scene.environment = envTarget.texture;
    scene.environmentIntensity = 0.65;
    const camera = new THREE.PerspectiveCamera(34, 1, 0.1, 40);
    camera.position.set(0, 1.06, 3.65);
    camera.lookAt(0, 0.92, 0);

    // Warm 3-point studio lighting
    const hemi = new THREE.HemisphereLight(0xf3f7ff, 0xffe4d0, 1.28);
    const keyLight = new THREE.DirectionalLight(0xfff6ea, 1.72);
    keyLight.position.set(2.4, 3.8, 3.2);
    const rimLight = new THREE.DirectionalLight(0xd8ecff, 0.92);
    rimLight.position.set(-2.6, 2.2, -2.8);
    scene.add(hemi, keyLight, rimLight);

    const stagePivot = new THREE.Group();
    scene.add(stagePivot);

    let builtinResident: ReturnType<typeof createResident> | null = null;
    let customModelRoot: THREE.Object3D | null = null;
    let customMixer: THREE.AnimationMixer | null = null;
    let customMouthMorphs: MorphChannel[] = [];
    let customBlinkMorphs: MorphChannel[] = [];

    if (!modelUrl) {
      setLoadingCustom(false);
      builtinResident = createResident(personaId || 'aqi');
      stagePivot.add(builtinResident.root);
      onErrorRef.current?.(false);
    } else {
      setLoadingCustom(true);
      void (async () => {
        try {
          const resp = await fetch(modelUrl, {
            credentials: 'include',
            signal: abortController.signal,
          });
          if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
          const buffer = await resp.arrayBuffer();
          if (disposed || abortController.signal.aborted) return;

          const loader = new GLTFLoader();
          const gltf: GLTF = await loader.parseAsync(buffer, '');
          if (disposed || abortController.signal.aborted) {
            disposeObject3D(gltf.scene);
            return;
          }

          const model = gltf.scene;
          const isVrm0 = Boolean(
            (gltf.parser?.json as { extensions?: { VRM?: unknown } } | undefined)?.extensions?.VRM,
          );
          if (format === 'vrm' && isVrm0) {
            model.rotation.y = Math.PI;
          }
          model.updateMatrixWorld(true);

          const box = new THREE.Box3().setFromObject(model);
          const size = box.getSize(new THREE.Vector3());
          const center = box.getCenter(new THREE.Vector3());
          const maxDim = Math.max(size.x, size.y, size.z, 0.001);
          const scale = 1.66 / maxDim;

          const wrapper = new THREE.Group();
          model.scale.setScalar(scale);
          model.position.set(-center.x * scale, -box.min.y * scale + 0.05, -center.z * scale);
          wrapper.add(model);

          const channels = collectMorphChannels(model);
          customMouthMorphs = channels.mouth;
          customBlinkMorphs = channels.blink;
          customModelRoot = wrapper;
          stagePivot.add(wrapper);

          if (gltf.animations && gltf.animations.length > 0) {
            customMixer = new THREE.AnimationMixer(model);
            customMixer.clipAction(gltf.animations[0]).play();
          }

          setLoadingCustom(false);
          onErrorRef.current?.(false);
          resumeLoopRef.current?.();
        } catch (err) {
          if (disposed || abortController.signal.aborted) return;
          if ((err as Error)?.name === 'AbortError') return;
          setLoadingCustom(false);
          onErrorRef.current?.(true);
        }
      })();
    }

    const resize = () => {
      const w = Math.max(1, Math.round(host.clientWidth || 260));
      const h = Math.max(1, Math.round(host.clientHeight || 260));
      camera.aspect = w / h;
      camera.updateProjectionMatrix();
      renderer.setSize(w, h, false);
    };
    resize();
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(resize) : null;
    ro?.observe(host);

    // Interactive horizontal drag rotation & subtle pointer gaze
    let dragYaw = 0;
    let targetDragYaw = 0;
    let gazeX = 0;
    let gazeY = 0;
    let smoothGazeX = 0;
    let smoothGazeY = 0;
    let pointerDownId: number | null = null;
    let lastDragX = 0;

    const onPointerDown = (ev: PointerEvent) => {
      if (!stateRef.current.interactiveRotate || ev.button !== 0) return;
      pointerDownId = ev.pointerId;
      lastDragX = ev.clientX;
      try {
        canvas.setPointerCapture(ev.pointerId);
      } catch {
        // Ignore capture failure on detached nodes
      }
    };

    const onPointerMove = (ev: PointerEvent) => {
      if (pointerDownId === ev.pointerId) {
        const dx = ev.clientX - lastDragX;
        lastDragX = ev.clientX;
        targetDragYaw += dx * 0.012;
        if (stateRef.current.reducedMotion && !rafId && !stateRef.current.paused) {
          resumeLoopRef.current?.();
        }
        return;
      }
      if (ev.pointerType === 'touch') return;
      const rect = host.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0) {
        gazeX = Math.max(-1, Math.min(1, ((ev.clientX - rect.left) / rect.width) * 2 - 1));
        gazeY = Math.max(-1, Math.min(1, ((ev.clientY - rect.top) / rect.height) * 2 - 1));
      }
    };

    const onPointerEnd = (ev: PointerEvent) => {
      if (pointerDownId !== ev.pointerId) return;
      pointerDownId = null;
      try {
        canvas.releasePointerCapture(ev.pointerId);
      } catch {
        // Ignore release errors
      }
    };

    const onPointerLeave = () => {
      if (pointerDownId === null) {
        gazeX = 0;
        gazeY = 0;
      }
    };

    canvas.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('pointermove', onPointerMove, { passive: true });
    window.addEventListener('pointerup', onPointerEnd);
    window.addEventListener('pointercancel', onPointerEnd);
    canvas.addEventListener('pointerleave', onPointerLeave);

    let lastTime = performance.now();
    let nextBlinkAt = lastTime + 2600 + Math.random() * 2400;
    let blinkEndAt = 0;
    let smoothMouth = 0;
    let smoothJump = 0;

    const tick = (now: number) => {
      if (disposed) return;
      rafId = 0;
      const st = stateRef.current;
      const dt = Math.min(0.05, Math.max(0.001, (now - lastTime) / 1000));
      lastTime = now;

      if (st.paused) {
        return;
      }

      const t = st.reducedMotion ? 0 : now / 1000;
      dragYaw += (targetDragYaw - dragYaw) * 0.16;
      smoothGazeX += (gazeX - smoothGazeX) * 0.12;
      smoothGazeY += (gazeY - smoothGazeY) * 0.12;

      const rawLevel = st.speakingLevel ?? speakingLevelStore.get();
      const synthSpeech = st.isSpeaking && rawLevel < 0.08 ? 0.24 + 0.26 * Math.abs(Math.sin(t * 9.2)) : rawLevel;
      const targetMouth = st.isSpeaking ? Math.min(1, Math.max(0.06, synthSpeech * 1.35)) : st.petReact ? 0.32 : 0;
      smoothMouth += (targetMouth - smoothMouth) * 0.28;

      const targetJump = st.reducedMotion
        ? 0
        : st.petReact
          ? 0.85
          : st.isSpeaking
            ? Math.min(0.55, smoothMouth * 0.55)
            : st.presenceState === 'happy'
              ? 0.22 * Math.max(0, Math.sin(t * 4.2))
              : 0;
      smoothJump += (targetJump - smoothJump) * 0.16;

      let blinking = false;
      if (!st.reducedMotion) {
        if (now >= nextBlinkAt) {
          blinkEndAt = now + 140;
          nextBlinkAt = now + 2800 + Math.random() * 2600;
        }
        blinking = now < blinkEndAt;
      }

      if (builtinResident) {
        builtinResident.pose(
          dragYaw + smoothGazeX * 0.34,
          Math.max(-0.25, Math.min(0.35, -smoothGazeY * 0.22)),
          t,
          smoothJump,
          blinking,
        );
      } else if (customModelRoot) {
        customModelRoot.rotation.y = dragYaw + smoothGazeX * 0.26;
        customModelRoot.rotation.x = smoothGazeY * 0.08;
        customModelRoot.position.y = st.reducedMotion ? 0 : Math.sin(t * 2.1) * 0.018 + smoothJump * 0.07;
        for (const ch of customMouthMorphs) {
          ch.influences[ch.index] = smoothMouth;
        }
        const blinkVal = blinking ? 1 : 0;
        for (const ch of customBlinkMorphs) {
          ch.influences[ch.index] = blinkVal;
        }
        if (customMixer && !st.reducedMotion) {
          customMixer.update(dt);
        }
      }

      renderer.render(scene, camera);

      if (!st.reducedMotion) {
        rafId = window.requestAnimationFrame(tick);
      }
    };

    const startLoop = () => {
      if (disposed || rafId || stateRef.current.paused) return;
      lastTime = performance.now();
      rafId = window.requestAnimationFrame(tick);
    };
    resumeLoopRef.current = startLoop;

    startLoop();

    return () => {
      disposed = true;
      resumeLoopRef.current = null;
      abortController.abort();
      if (rafId) window.cancelAnimationFrame(rafId);
      ro?.disconnect();
      canvas.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', onPointerEnd);
      window.removeEventListener('pointercancel', onPointerEnd);
      canvas.removeEventListener('pointerleave', onPointerLeave);
      if (customMixer) {
        customMixer.stopAllAction();
      }
      if (customModelRoot) {
        stagePivot.remove(customModelRoot);
        disposeObject3D(customModelRoot);
      }
      if (builtinResident) {
        stagePivot.remove(builtinResident.root);
        builtinResident.dispose();
      }
      scene.environment = null;
      envTarget.dispose();
      pmrem.dispose();
      renderer.dispose();
      renderer.forceContextLoss();
      if (canvas.parentElement === host) {
        host.removeChild(canvas);
      }
    };
  }, [personaId, modelUrl, format, compact]);

  return (
    <div
      ref={hostRef}
      className="nisoo-3d-stage-host"
      role="img"
      aria-label={ariaLabel || `${personaName || personaId || '伙伴'} 3D 交互形象`}
    >
      {loadingCustom ? <div className="nisoo-stage-loading">加载 3D 模型…</div> : null}
    </div>
  );
});
