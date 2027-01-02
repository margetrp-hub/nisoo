/**
 * Apache-2.0 Pure-TypeScript WebGL2 / Canvas2D 2.5D Puppet Engine
 *
 * Compatible with MIT `vibe-puppet` `puppet.json` v1 layered rigs AND zero-setup
 * single-portrait 2.5D subdivided mesh rigs (`portrait-mesh`).
 * Zero external runtime dependencies; safe GPU resource teardown (`WEBGL_lose_context`).
 */

import type { PresenceStateCode } from './avatarPackApi';

export type PuppetRigMode = 'portrait-mesh' | 'layered';

export type PuppetPartRole =
  | 'back_hair'
  | 'body'
  | 'face_base'
  | 'eye_white'
  | 'iris'
  | 'lash'
  | 'eyes_closed'
  | 'eyes_happy'
  | 'brow'
  | 'mouth'
  | 'front_hair'
  | 'accessory'
  | 'custom';

export type PuppetViseme = 'X' | 'A' | 'E' | 'I' | 'O' | 'U';

export interface PuppetPivots {
  head: [number, number];
  neck: [number, number];
  waist: [number, number];
  faceRadius: number;
}

export interface PuppetEyesSpec {
  l: [number, number];
  r: [number, number];
  size: number;
}

export interface PuppetMouthSpec {
  x: number;
  y: number;
  w: number;
}

export interface PuppetPhysicsConfig {
  hairStiffness: number;
  hairDamping: number;
  breathAmp: number;
  breathHz: number;
  windAmp: number;
}

export interface PuppetPartSpec {
  id: string;
  label?: string;
  src: string;
  role: PuppetPartRole;
  z: number;
  depth: number;
  viseme?: PuppetViseme;
  visible?: boolean;
  pivot?: [number, number];
  spring?: number;
  clipTo?: string;
}

export interface PuppetManifestV1 {
  version: 1;
  name: string;
  rigMode: PuppetRigMode;
  width: number;
  height: number;
  master?: string;
  pivots: PuppetPivots;
  eyes: PuppetEyesSpec;
  mouth: PuppetMouthSpec;
  physics: PuppetPhysicsConfig;
  parts: PuppetPartSpec[];
}

export interface PuppetPoseParams {
  yaw: number;       // -1..1
  pitch: number;     // -1..1
  roll: number;      // -1..1
  gazeX: number;     // -1..1
  gazeY: number;     // -1..1
  blink: number;     // 0..1
  happy: number;     // 0..1
  shy: number;       // 0..1
  browY: number;     // -1..1
  mouthOpen: number; // 0..1
  mouthForm: number; // -1..1 (-1 = O/pout, 0 = neutral, +1 = smile)
  breathScale: number;  // 0..2
  physicsScale: number; // 0..2
}

export type PuppetExpressionId = 'idle' | 'happy' | 'shy' | 'thinking' | 'wink' | 'talking';

export interface PuppetExpressionPreset {
  id: PuppetExpressionId;
  label: string;
  pose: Partial<PuppetPoseParams>;
  simulateSpeech?: boolean;
}

export const DEFAULT_PUPPET_POSE: PuppetPoseParams = {
  yaw: 0,
  pitch: 0,
  roll: 0,
  gazeX: 0,
  gazeY: 0,
  blink: 0,
  happy: 0,
  shy: 0,
  browY: 0,
  mouthOpen: 0,
  mouthForm: 0.15,
  breathScale: 1,
  physicsScale: 1,
};

export const PUPPET_EXPRESSION_PRESETS: readonly PuppetExpressionPreset[] = [
  {
    id: 'idle',
    label: '待机',
    pose: { yaw: 0, pitch: 0, roll: 0, happy: 0, shy: 0, blink: 0, browY: 0, mouthOpen: 0, mouthForm: 0.15 },
  },
  {
    id: 'happy',
    label: '开心',
    pose: { yaw: 0.1, pitch: -0.14, roll: 0.18, happy: 0.9, shy: 0.2, blink: 0, browY: 0.45, mouthOpen: 0.34, mouthForm: 0.92 },
  },
  {
    id: 'shy',
    label: '害羞',
    pose: { yaw: -0.22, pitch: 0.18, roll: -0.24, gazeX: 0.38, gazeY: -0.1, happy: 0.35, shy: 0.95, browY: -0.2, mouthOpen: 0.08, mouthForm: 0.45 },
  },
  {
    id: 'thinking',
    label: '思考',
    pose: { yaw: 0.28, pitch: -0.18, roll: -0.16, gazeX: 0.46, gazeY: -0.45, happy: 0, shy: 0, browY: 0.3, mouthOpen: 0.05, mouthForm: -0.35 },
  },
  {
    id: 'wink',
    label: '眨眼',
    pose: { yaw: -0.12, pitch: -0.08, roll: 0.25, happy: 0.75, shy: 0.35, blink: 1, browY: 0.28, mouthOpen: 0.18, mouthForm: 0.75 },
  },
  {
    id: 'talking',
    label: '模拟说话',
    pose: { yaw: 0.06, pitch: -0.04, roll: 0.08, happy: 0.35, shy: 0.1, blink: 0, browY: 0.18, mouthOpen: 0.55, mouthForm: 0.35 },
    simulateSpeech: true,
  },
];

export function resolvePuppetAssetUrl(rawSrc: string, manifestUrl?: string): string {
  if (!rawSrc) return '';
  if (/^(?:data:|blob:)/i.test(rawSrc)) return rawSrc;
  if (!manifestUrl || typeof window === 'undefined') return rawSrc;
  try {
    const base = new URL(manifestUrl, window.location.origin);
    const resolved = new URL(rawSrc, base);
    if (resolved.origin === base.origin) {
      for (const key of ['v', 'mediaToken'] as const) {
        const val = base.searchParams.get(key);
        if (val && !resolved.searchParams.has(key)) {
          resolved.searchParams.set(key, val);
        }
      }
    }
    return resolved.toString();
  } catch {
    return rawSrc;
  }
}

export function createDefaultPortraitManifest(
  name = '自定义动效形象',
  width = 720,
  height = 1080,
): PuppetManifestV1 {
  return {
    version: 1,
    name,
    rigMode: 'portrait-mesh',
    width: Math.max(128, Math.round(width || 720)),
    height: Math.max(128, Math.round(height || 1080)),
    master: 'master.webp',
    pivots: {
      head: [0.5, 0.29],
      neck: [0.5, 0.47],
      waist: [0.5, 0.80],
      faceRadius: 0.17,
    },
    eyes: {
      l: [0.43, 0.305],
      r: [0.57, 0.305],
      size: 0.044,
    },
    mouth: {
      x: 0.5,
      y: 0.388,
      w: 0.068,
    },
    physics: {
      hairStiffness: 165,
      hairDamping: 15,
      breathAmp: 0.012,
      breathHz: 0.28,
      windAmp: 0.0045,
    },
    parts: [],
  };
}

function clamp(v: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, v));
}

function smoothstep(edge0: number, edge1: number, x: number): number {
  if (edge0 === edge1) return x < edge0 ? 0 : 1;
  const t = clamp((x - edge0) / (edge1 - edge0), 0, 1);
  return t * t * (3 - 2 * t);
}

function readPair(raw: unknown, fallback: [number, number]): [number, number] {
  if (Array.isArray(raw) && raw.length >= 2) {
    const a = Number(raw[0]);
    const b = Number(raw[1]);
    if (Number.isFinite(a) && Number.isFinite(b)) {
      return [clamp(a, 0.02, 0.98), clamp(b, 0.02, 0.98)];
    }
  }
  return [...fallback];
}

export function inferPartSpecFromFilename(filename: string, src: string): PuppetPartSpec {
  const stem = filename.replace(/^.*[/\\]/, '').replace(/\.[^.]+$/, '').toLowerCase();
  if (stem.includes('back_hair') || stem.includes('backhair') || stem.includes('后发')) {
    return { id: 'back_hair', label: '后发', src, role: 'back_hair', z: 10, depth: -0.35, spring: 0.85, visible: true };
  }
  if (stem.includes('body') || stem.includes('torso') || stem.includes('身体')) {
    return { id: 'body', label: '身体', src, role: 'body', z: 20, depth: 0.0, spring: 0.08, visible: true };
  }
  if (stem.includes('face') || stem.includes('head') || stem.includes('脸')) {
    return { id: 'face_base', label: '面部', src, role: 'face_base', z: 30, depth: 0.35, spring: 0, visible: true };
  }
  if (stem.includes('eye_white') || stem.includes('sclera') || stem.includes('眼白')) {
    return { id: 'eye_whites', label: '眼白', src, role: 'eye_white', z: 40, depth: 0.52, spring: 0, visible: true };
  }
  if (stem.includes('iris') || stem.includes('pupil') || stem.includes('瞳孔') || stem.includes('虹膜')) {
    return { id: 'irises', label: '虹膜', src, role: 'iris', z: 45, depth: 0.62, spring: 0, clipTo: 'eye_whites', visible: true };
  }
  if (stem.includes('eyes_closed') || stem.includes('blink') || stem.includes('闭眼')) {
    return { id: 'eyes_closed', label: '闭眼', src, role: 'eyes_closed', z: 52, depth: 0.58, spring: 0, visible: true };
  }
  if (stem.includes('eyes_happy') || stem.includes('smile_eye') || stem.includes('笑眼')) {
    return { id: 'eyes_happy', label: '笑眼', src, role: 'eyes_happy', z: 53, depth: 0.58, spring: 0, visible: true };
  }
  if (stem.includes('lash') || stem.includes('eyelid') || stem.includes('睫毛')) {
    return { id: 'lashes', label: '睫毛', src, role: 'lash', z: 50, depth: 0.58, spring: 0, visible: true };
  }
  if (stem.includes('brow') || stem.includes('眉')) {
    return { id: 'brows', label: '眉毛', src, role: 'brow', z: 56, depth: 0.62, spring: 0, visible: true };
  }
  const mouthMatch = stem.match(/mouth[_-]?([xaeiuo])$/i);
  if (mouthMatch || stem.includes('mouth') || stem.includes('嘴')) {
    const v = (mouthMatch?.[1]?.toUpperCase() || 'X') as PuppetViseme;
    return {
      id: `mouth_${v}`,
      label: `嘴型 ${v}`,
      src,
      role: 'mouth',
      viseme: v,
      z: 60,
      depth: 0.64,
      spring: 0,
      visible: true,
    };
  }
  if (stem.includes('front_hair') || stem.includes('bang') || stem.includes('刘海') || stem.includes('前发')) {
    return { id: 'front_hair', label: '前发/刘海', src, role: 'front_hair', z: 75, depth: 0.9, spring: 0.95, visible: true };
  }
  if (stem.includes('acc') || stem.includes('glass') || stem.includes('hat') || stem.includes('配饰')) {
    return { id: stem || 'accessory', label: '配饰', src, role: 'accessory', z: 85, depth: 1.0, spring: 0.35, visible: true };
  }
  return {
    id: stem || `layer_${Math.random().toString(36).slice(2, 6)}`,
    label: stem || '图层',
    src,
    role: 'custom',
    z: 65,
    depth: 0.4,
    spring: 0.2,
    visible: true,
  };
}

export function normalizePuppetManifest(raw: unknown): PuppetManifestV1 {
  const base = createDefaultPortraitManifest();
  if (!raw || typeof raw !== 'object') return base;
  const obj = raw as Record<string, unknown>;
  const pivotsRaw = (obj.pivots && typeof obj.pivots === 'object' ? obj.pivots : {}) as Record<string, unknown>;
  const eyesRaw = (obj.eyes && typeof obj.eyes === 'object' ? obj.eyes : {}) as Record<string, unknown>;
  const mouthRaw = (obj.mouth && typeof obj.mouth === 'object' ? obj.mouth : {}) as Record<string, unknown>;
  const physRaw = (obj.physics && typeof obj.physics === 'object' ? obj.physics : {}) as Record<string, unknown>;

  const parts: PuppetPartSpec[] = Array.isArray(obj.parts)
    ? obj.parts
        .filter((p): p is Record<string, unknown> => Boolean(p && typeof p === 'object'))
        .map((p, idx) => {
          const src = typeof p.src === 'string' ? p.src : typeof p.file === 'string' ? p.file : '';
          const inferred = inferPartSpecFromFilename(typeof p.id === 'string' ? p.id : src, src);
          return {
            id: typeof p.id === 'string' && p.id.trim() ? p.id.trim() : inferred.id || `part_${idx}`,
            label: typeof p.label === 'string' && p.label.trim() ? p.label.trim() : inferred.label,
            src,
            role: (typeof p.role === 'string' ? p.role : inferred.role) as PuppetPartRole,
            z: Number.isFinite(Number(p.z)) ? Number(p.z) : inferred.z,
            depth: Number.isFinite(Number(p.depth)) ? clamp(Number(p.depth), -1.5, 2.0) : inferred.depth,
            viseme: (typeof p.viseme === 'string' ? p.viseme.toUpperCase() : inferred.viseme) as PuppetViseme | undefined,
            visible: p.visible === false ? false : true,
            pivot: Array.isArray(p.pivot) ? readPair(p.pivot, base.pivots.head) : undefined,
            spring: Number.isFinite(Number(p.spring)) ? clamp(Number(p.spring), 0, 1.5) : inferred.spring,
            clipTo: typeof p.clipTo === 'string' ? p.clipTo : inferred.clipTo,
          };
        })
        .filter((p) => Boolean(p.src))
    : [];

  const rigMode: PuppetRigMode =
    obj.rigMode === 'layered' || (obj.rigMode !== 'portrait-mesh' && parts.length > 0)
      ? 'layered'
      : 'portrait-mesh';

  return {
    version: 1,
    name: typeof obj.name === 'string' && obj.name.trim() ? obj.name.trim() : base.name,
    rigMode,
    width: Number.isFinite(Number(obj.width)) ? clamp(Math.round(Number(obj.width)), 128, 4096) : base.width,
    height: Number.isFinite(Number(obj.height)) ? clamp(Math.round(Number(obj.height)), 128, 4096) : base.height,
    master: typeof obj.master === 'string' && obj.master.trim() ? obj.master.trim() : base.master,
    pivots: {
      head: readPair(pivotsRaw.head, base.pivots.head),
      neck: readPair(pivotsRaw.neck, base.pivots.neck),
      waist: readPair(pivotsRaw.waist, base.pivots.waist),
      faceRadius: Number.isFinite(Number(pivotsRaw.faceRadius))
        ? clamp(Number(pivotsRaw.faceRadius), 0.06, 0.42)
        : base.pivots.faceRadius,
    },
    eyes: {
      l: readPair(eyesRaw.l, base.eyes.l),
      r: readPair(eyesRaw.r, base.eyes.r),
      size: Number.isFinite(Number(eyesRaw.size)) ? clamp(Number(eyesRaw.size), 0.015, 0.14) : base.eyes.size,
    },
    mouth: {
      x: Number.isFinite(Number(mouthRaw.x)) ? clamp(Number(mouthRaw.x), 0.1, 0.9) : base.mouth.x,
      y: Number.isFinite(Number(mouthRaw.y)) ? clamp(Number(mouthRaw.y), 0.1, 0.9) : base.mouth.y,
      w: Number.isFinite(Number(mouthRaw.w)) ? clamp(Number(mouthRaw.w), 0.02, 0.25) : base.mouth.w,
    },
    physics: {
      hairStiffness: Number.isFinite(Number(physRaw.hairStiffness))
        ? clamp(Number(physRaw.hairStiffness), 30, 420)
        : base.physics.hairStiffness,
      hairDamping: Number.isFinite(Number(physRaw.hairDamping))
        ? clamp(Number(physRaw.hairDamping), 4, 50)
        : base.physics.hairDamping,
      breathAmp: Number.isFinite(Number(physRaw.breathAmp))
        ? clamp(Number(physRaw.breathAmp), 0, 0.05)
        : base.physics.breathAmp,
      breathHz: Number.isFinite(Number(physRaw.breathHz))
        ? clamp(Number(physRaw.breathHz), 0.08, 1.2)
        : base.physics.breathHz,
      windAmp: Number.isFinite(Number(physRaw.windAmp))
        ? clamp(Number(physRaw.windAmp), 0, 0.03)
        : base.physics.windAmp,
    },
    parts,
  };
}

export function presenceStateToPuppetTarget(state: PresenceStateCode, timeSec: number): Partial<PuppetPoseParams> {
  const sway = Math.sin(timeSec * 0.85) * 0.08;
  const nod = Math.sin(timeSec * 0.62 + 0.8) * 0.05;
  switch (state) {
    case 'talking':
      return { yaw: sway * 1.4, pitch: nod - 0.04, roll: Math.sin(timeSec * 1.4) * 0.1, happy: 0.35, browY: 0.14 };
    case 'listening':
      return { yaw: 0.12 + sway * 0.5, pitch: -0.06, roll: 0.18, happy: 0.2, browY: 0.15 };
    case 'thinking':
      return { yaw: 0.26, pitch: -0.18, roll: -0.14, gazeX: 0.42, gazeY: -0.35, browY: 0.26, mouthForm: -0.2 };
    case 'working':
      return { yaw: -0.12 + sway * 0.4, pitch: 0.14, roll: -0.06, gazeY: 0.32, browY: -0.05 };
    case 'approval':
      return { yaw: 0, pitch: -0.08, roll: 0.12, browY: 0.38, happy: 0.1 };
    case 'happy':
      return { yaw: sway * 1.6, pitch: -0.1, roll: 0.16, happy: 0.85, shy: 0.22, browY: 0.38, mouthForm: 0.85 };
    case 'sleeping':
      return { yaw: -0.08, pitch: 0.22, roll: -0.22, blink: 0.96, happy: 0.1, browY: -0.2, breathScale: 1.35 };
    case 'idle':
    default:
      return { yaw: sway, pitch: nod, roll: sway * 0.55, happy: 0.12, browY: 0.04 };
  }
}

export interface PuppetRuntimeFrame {
  pose: PuppetPoseParams;
  breathOffset: number;
  hairLagX: number;
  hairLagY: number;
  blinkAmount: number;
}

export class PuppetPhysicsController {
  private current: PuppetPoseParams = { ...DEFAULT_PUPPET_POSE };
  private hairX = 0;
  private hairY = 0;
  private hairVx = 0;
  private hairVy = 0;
  private prevYaw = 0;
  private prevPitch = 0;
  private prevRoll = 0;
  private elapsed = 0;
  private nextBlinkAt = 2.6;
  private blinkTimer = -1;

  reset(): void {
    this.current = { ...DEFAULT_PUPPET_POSE };
    this.hairX = 0;
    this.hairY = 0;
    this.hairVx = 0;
    this.hairVy = 0;
    this.prevYaw = 0;
    this.prevPitch = 0;
    this.prevRoll = 0;
    this.elapsed = 0;
    this.nextBlinkAt = 2.8;
    this.blinkTimer = -1;
  }

  step(
    dtRaw: number,
    target: PuppetPoseParams,
    physics: PuppetPhysicsConfig,
    options?: { reducedMotion?: boolean; autoBlink?: boolean; restPose?: boolean },
  ): PuppetRuntimeFrame {
    if (options?.restPose) {
      return {
        pose: { ...DEFAULT_PUPPET_POSE, mouthForm: 0 },
        breathOffset: 0,
        hairLagX: 0,
        hairLagY: 0,
        blinkAmount: 0,
      };
    }

    const dt = clamp(dtRaw, 0.001, 0.05);
    this.elapsed += dt;

    if (options?.reducedMotion) {
      return {
        pose: {
          ...target,
          yaw: target.yaw * 0.25,
          pitch: target.pitch * 0.25,
          roll: target.roll * 0.25,
        },
        breathOffset: 0,
        hairLagX: 0,
        hairLagY: 0,
        blinkAmount: clamp(target.blink, 0, 1),
      };
    }

    // Smooth pose tracking
    const kPose = 1 - Math.exp(-dt * 12);
    const kMouth = 1 - Math.exp(-dt * 26);
    const cur = this.current;
    cur.yaw += (target.yaw - cur.yaw) * kPose;
    cur.pitch += (target.pitch - cur.pitch) * kPose;
    cur.roll += (target.roll - cur.roll) * kPose;
    cur.gazeX += (target.gazeX - cur.gazeX) * kPose;
    cur.gazeY += (target.gazeY - cur.gazeY) * kPose;
    cur.happy += (target.happy - cur.happy) * kPose;
    cur.shy += (target.shy - cur.shy) * kPose;
    cur.browY += (target.browY - cur.browY) * kPose;
    cur.mouthOpen += (target.mouthOpen - cur.mouthOpen) * kMouth;
    cur.mouthForm += (target.mouthForm - cur.mouthForm) * kPose;
    cur.blink += (target.blink - cur.blink) * (1 - Math.exp(-dt * 22));
    cur.breathScale = target.breathScale;
    cur.physicsScale = target.physicsScale;

    // Procedural blink
    let autoBlinkAmt = 0;
    if (options?.autoBlink !== false) {
      if (this.blinkTimer >= 0) {
        this.blinkTimer += dt;
        const dur = 0.17;
        if (this.blinkTimer >= dur) {
          this.blinkTimer = -1;
          this.nextBlinkAt = this.elapsed + 2.6 + Math.random() * 3.1;
        } else {
          const p = this.blinkTimer / dur;
          autoBlinkAmt = p < 0.42 ? smoothstep(0, 0.42, p) : 1 - smoothstep(0.42, 1, p);
        }
      } else if (this.elapsed >= this.nextBlinkAt) {
        this.blinkTimer = 0;
      }
    }

    // 240Hz fixed-substep damped spring for secondary hair & accessory inertia
    const headVelX = (cur.yaw - this.prevYaw) / dt + (cur.roll - this.prevRoll) * 0.55 / dt;
    const headVelY = (cur.pitch - this.prevPitch) / dt;
    this.prevYaw = cur.yaw;
    this.prevPitch = cur.pitch;
    this.prevRoll = cur.roll;

    const windX =
      Math.sin(this.elapsed * 1.45) * physics.windAmp +
      Math.sin(this.elapsed * 3.1 + 1.2) * physics.windAmp * 0.35;
    const windY = Math.cos(this.elapsed * 1.15) * physics.windAmp * 0.45;
    const physMul = clamp(cur.physicsScale, 0, 2);
    const targetHairX = clamp((-headVelX * 0.012 + cur.roll * 0.022 + windX) * physMul, -0.065, 0.065);
    const targetHairY = clamp((-headVelY * 0.008 + Math.abs(cur.yaw) * 0.006 + windY) * physMul, -0.045, 0.045);

    const subSteps = Math.max(1, Math.min(12, Math.ceil(dt * 240)));
    const h = dt / subSteps;
    const stiffness = physics.hairStiffness;
    const damping = physics.hairDamping;
    for (let i = 0; i < subSteps; i += 1) {
      const ax = (targetHairX - this.hairX) * stiffness - this.hairVx * damping;
      const ay = (targetHairY - this.hairY) * stiffness - this.hairVy * damping;
      this.hairVx += ax * h;
      this.hairVy += ay * h;
      this.hairX += this.hairVx * h;
      this.hairY += this.hairVy * h;
    }

    const breathOffset =
      Math.sin(this.elapsed * Math.PI * 2 * physics.breathHz) *
      physics.breathAmp *
      clamp(cur.breathScale, 0, 2);

    return {
      pose: { ...cur },
      breathOffset,
      hairLagX: clamp(this.hairX, -0.075, 0.075),
      hairLagY: clamp(this.hairY, -0.055, 0.055),
      blinkAmount: clamp(Math.max(cur.blink, autoBlinkAmt), 0, 1),
    };
  }
}

export interface GridMeshBuffers {
  cols: number;
  rows: number;
  uvs: Float32Array;       // length = (cols+1)*(rows+1)*2
  positions: Float32Array; // deformed normalized coords 0..1, same length
  indices: Uint16Array;    // cols*rows*6
}

export function createGridMesh(cols: number, rows: number): GridMeshBuffers {
  const vxCount = (cols + 1) * (rows + 1);
  const uvs = new Float32Array(vxCount * 2);
  const positions = new Float32Array(vxCount * 2);
  const indices = new Uint16Array(cols * rows * 6);

  let vi = 0;
  for (let r = 0; r <= rows; r += 1) {
    const v = r / rows;
    for (let c = 0; c <= cols; c += 1) {
      const u = c / cols;
      uvs[vi] = u;
      uvs[vi + 1] = v;
      positions[vi] = u;
      positions[vi + 1] = v;
      vi += 2;
    }
  }

  let ii = 0;
  const stride = cols + 1;
  for (let r = 0; r < rows; r += 1) {
    for (let c = 0; c < cols; c += 1) {
      const tl = r * stride + c;
      const tr = tl + 1;
      const bl = tl + stride;
      const br = bl + 1;
      indices[ii++] = tl;
      indices[ii++] = bl;
      indices[ii++] = tr;
      indices[ii++] = tr;
      indices[ii++] = bl;
      indices[ii++] = br;
    }
  }

  return { cols, rows, uvs, positions, indices };
}

/**
 * Computes deformed 2.5D vertices for a single portrait image (`portrait-mesh` mode).
 * Strictly identity at neutral rest pose (all params 0 -> positions === uvs).
 */
export function deformPortraitMesh(
  mesh: GridMeshBuffers,
  manifest: PuppetManifestV1,
  frame: PuppetRuntimeFrame,
): void {
  const { uvs, positions } = mesh;
  const { pivots, eyes, mouth } = manifest;
  const { pose, breathOffset, hairLagX, hairLagY, blinkAmount } = frame;

  const headX = pivots.head[0];
  const headY = pivots.head[1];
  const neckX = pivots.neck[0];
  const neckY = pivots.neck[1];
  const waistX = pivots.waist[0];
  const waistY = pivots.waist[1];
  const faceR = Math.max(0.06, pivots.faceRadius);

  const yaw = pose.yaw;
  const pitch = pose.pitch;
  const rollRad = pose.roll * 0.13; // ~7.5 deg max tilt
  const bodySwayRad = pose.yaw * 0.025 + pose.roll * 0.025;
  const cosR = Math.cos(rollRad);
  const sinR = Math.sin(rollRad);
  const cosB = Math.cos(bodySwayRad);
  const sinB = Math.sin(bodySwayRad);

  const eyeSize = Math.max(0.018, eyes.size);
  const mouthW = Math.max(0.025, mouth.w);
  const mouthOpen = clamp(pose.mouthOpen, 0, 1);
  const mouthForm = clamp(pose.mouthForm, -1, 1);
  const happy = clamp(pose.happy, 0, 1);
  const browY = clamp(pose.browY, -1, 1);

  for (let i = 0; i < uvs.length; i += 2) {
    const u = uvs[i];
    const v = uvs[i + 1];

    let x = u;
    let y = v;

    // 1. Torso sway above waist + ribcage breathing
    const aboveWaist = smoothstep(Math.min(0.98, waistY + 0.16), Math.max(0.05, waistY - 0.24), v);
    if (aboveWaist > 0.0001) {
      const dxW = x - waistX;
      const dyW = y - waistY;
      const rxW = dxW * cosB - dyW * sinB + waistX;
      const ryW = dxW * sinB + dyW * cosB + waistY;
      x += (rxW - x) * aboveWaist;
      y += (ryW - y) * aboveWaist;

      // Ribcage expansion between neck and waist
      const chestCenterY = (neckY + waistY) * 0.52;
      const chestDist = Math.abs(v - chestCenterY) / Math.max(0.12, (waistY - neckY) * 0.65);
      const chestMask = Math.exp(-chestDist * chestDist * 1.4) * aboveWaist;
      y -= breathOffset * chestMask * 0.85;
      x += (u - waistX) * breathOffset * chestMask * 0.42;
    }

    // 2. Head & face 2.5D parallax around neck pivot
    const headMask = smoothstep(Math.min(0.95, neckY + 0.10), Math.max(0.02, neckY - 0.11), v);
    const dxH = u - headX;
    const dyH = v - headY;
    const distFace = Math.hypot(dxH / (faceR * 1.15), dyH / (faceR * 1.32));
    const faceVolume = Math.exp(-distFace * distFace * 1.35) * headMask;

    if (headMask > 0.0001) {
      // Rotate around neck
      const dxN = x - neckX;
      const dyN = y - neckY;
      const rxN = dxN * cosR - dyN * sinR + neckX;
      const ryN = dxN * sinR + dyN * cosR + neckY;
      x += (rxN - x) * headMask;
      y += (ryN - y) * headMask;

      // 2.5D head turn parallax (inner face shifts more than outer silhouette -> fake 3D turn!)
      const parallaxGain = 0.45 + faceVolume * 0.85;
      x += yaw * 0.028 * parallaxGain * headMask;
      y += pitch * 0.022 * parallaxGain * headMask;
      // Subtle foreshortening compression on the turning side
      x += -Math.abs(yaw) * dxH * 0.055 * headMask;
      // Breathing lifts the head gently
      y -= breathOffset * 0.65 * headMask;
    }

    // 3. Secondary hair & shoulder halo physics sway
    const hairHalo =
      clamp((1 - faceVolume * 1.15) * smoothstep(waistY + 0.05, headY - 0.1, v), 0, 1) *
      smoothstep(0.02, 0.25, Math.hypot(dxH, dyH) / faceR);
    if (hairHalo > 0.0001) {
      x += hairLagX * hairHalo * 1.1;
      y += hairLagY * hairHalo * 0.85;
    }

    // 4. Procedural eyelid blink & subtle iris gaze around left & right eyes
    const applyEyeWarp = (ex: number, ey: number) => {
      const edx = u - ex;
      const edy = v - ey;
      const ed = Math.hypot(edx / (eyeSize * 1.5), edy / (eyeSize * 1.25));
      if (ed < 1.8) {
        const em = Math.exp(-ed * ed * 2.1);
        // Blink pulls upper & lower lids together toward eye midline
        if (blinkAmount > 0.001) {
          y -= edy * blinkAmount * 0.58 * em;
        }
        // Happy squint lifts lower eyelid slightly
        if (happy > 0.01 && edy > 0) {
          y -= happy * eyeSize * 0.24 * em;
        }
        // Subtle gaze pull inside pupil core
        const pupilMask = Math.exp(-ed * ed * 4.8);
        x += pose.gazeX * eyeSize * 0.22 * pupilMask;
        y += pose.gazeY * eyeSize * 0.16 * pupilMask;
      }
      // Eyebrow lift above each eye
      const browDist = Math.hypot(edx / (eyeSize * 1.9), (v - (ey - eyeSize * 1.35)) / (eyeSize * 0.9));
      if (browDist < 1.5 && Math.abs(browY) > 0.001) {
        y -= browY * eyeSize * 0.26 * Math.exp(-browDist * browDist * 2.2);
      }
    };
    applyEyeWarp(eyes.l[0], eyes.l[1]);
    applyEyeWarp(eyes.r[0], eyes.r[1]);

    // 5. Real-time lip-sync jaw & mouth deformation
    const mdx = u - mouth.x;
    const mdy = v - mouth.y;
    const md = Math.hypot(mdx / (mouthW * 1.65), mdy / (mouthW * 1.35));
    if (md < 2.2) {
      const mm = Math.exp(-md * md * 2.0);
      if (mouthOpen > 0.001) {
        // Lower lip & chin drop smoothly; upper lip lifts slightly
        const jawDrop = mdy >= -mouthW * 0.15 ? 1 : -0.22;
        y += mouthOpen * mouthW * 0.34 * jawDrop * mm;
        // O-shape narrows mouth corners; smile widens them
        x += -mdx * mouthOpen * (0.14 - mouthForm * 0.18) * mm;
      }
      if (Math.abs(mouthForm) > 0.01) {
        // Smile lifts outer mouth corners
        const cornerWeight = smoothstep(mouthW * 0.2, mouthW * 1.05, Math.abs(mdx));
        y -= mouthForm * mouthW * 0.14 * cornerWeight * mm;
      }
    }

    positions[i] = x;
    positions[i + 1] = y;
  }
}

/**
 * Computes deformed 2.5D mesh vertices for an individual layered part (`layered` mode).
 */
export function deformLayerMesh(
  mesh: GridMeshBuffers,
  part: PuppetPartSpec,
  manifest: PuppetManifestV1,
  frame: PuppetRuntimeFrame,
): void {
  const { uvs, positions } = mesh;
  const { pivots, eyes, mouth } = manifest;
  const { pose, breathOffset, hairLagX, hairLagY, blinkAmount } = frame;

  const neckX = pivots.neck[0];
  const neckY = pivots.neck[1];
  const waistX = pivots.waist[0];
  const waistY = pivots.waist[1];
  const depth = part.depth;
  const spring = part.spring ?? 0;

  const isHeadPart =
    part.role !== 'body' && part.role !== 'custom';
  const rollRad = isHeadPart ? pose.roll * 0.14 : pose.roll * 0.03;
  const cosR = Math.cos(rollRad);
  const sinR = Math.sin(rollRad);
  const pivX = isHeadPart ? neckX : waistX;
  const pivY = isHeadPart ? neckY : waistY;

  const parallaxX = pose.yaw * 0.032 * (0.4 + depth * 0.65);
  const parallaxY = pose.pitch * 0.024 * (0.4 + depth * 0.65);
  const eyeCenterY = (eyes.l[1] + eyes.r[1]) * 0.5;

  for (let i = 0; i < uvs.length; i += 2) {
    const u = uvs[i];
    const v = uvs[i + 1];
    let x = u;
    let y = v;

    if (part.role === 'body') {
      const aboveWaist = smoothstep(Math.min(0.98, waistY + 0.14), Math.max(0.05, waistY - 0.25), v);
      y -= breathOffset * aboveWaist * 0.9;
      x += (u - waistX) * breathOffset * aboveWaist * 0.45;
      x += pose.yaw * 0.008 * aboveWaist;
    } else {
      const dx = x - pivX;
      const dy = y - pivY;
      x = dx * cosR - dy * sinR + pivX + parallaxX;
      y = dx * sinR + dy * cosR + pivY + parallaxY - breathOffset * 0.68;

      if (part.role === 'iris') {
        x += pose.gazeX * eyes.size * 0.42;
        y += pose.gazeY * eyes.size * 0.30;
      } else if (part.role === 'brow') {
        y -= pose.browY * eyes.size * 0.36;
      } else if (part.role === 'mouth' && pose.mouthOpen > 0.02) {
        y = mouth.y + (y - mouth.y) * (1 + pose.mouthOpen * 0.28);
      }
      if ((part.role === 'eye_white' || part.role === 'iris' || part.role === 'lash') && blinkAmount > 0.01) {
        y = eyeCenterY + (y - eyeCenterY) * (1 - blinkAmount * 0.82);
      }

      if (spring > 0.001) {
        // Hair strands swing more strongly toward tips (lower v)
        const tipWeight = smoothstep(pivots.head[1] - 0.18, Math.min(0.98, waistY + 0.08), v);
        x += hairLagX * spring * (0.35 + tipWeight * 0.95);
        y += hairLagY * spring * (0.25 + tipWeight * 0.75);
      }
    }

    positions[i] = x;
    positions[i + 1] = y;
  }
}

export function selectActiveViseme(mouthOpen: number, mouthForm: number, available: ReadonlySet<PuppetViseme>): PuppetViseme {
  if (mouthOpen < 0.07 && available.has('X')) return 'X';
  let desired: PuppetViseme = 'A';
  if (mouthOpen < 0.22) desired = mouthForm > 0.25 ? 'I' : 'E';
  else if (mouthOpen < 0.55) desired = mouthForm < -0.15 ? 'O' : 'A';
  else desired = mouthForm < -0.25 ? 'U' : 'A';
  if (available.has(desired)) return desired;
  for (const fallback of ['A', 'O', 'E', 'I', 'U', 'X'] as const) {
    if (available.has(fallback)) return fallback;
  }
  return 'X';
}

export interface PuppetRenderAssets {
  master?: HTMLImageElement | null;
  parts: Map<string, HTMLImageElement>;
}

export interface PuppetRendererHandle {
  readonly backend: 'webgl2' | 'canvas2d';
  render(
    manifest: PuppetManifestV1,
    assets: PuppetRenderAssets,
    frame: PuppetRuntimeFrame,
    options?: { skipOverlays?: boolean },
  ): void;
  dispose(): void;
}

const VERT_SRC = `#version 300 es
precision highp float;
in vec2 a_pos;
in vec2 a_uv;
uniform vec4 u_rect; // x, y, w, h in NDC (-1..1)
out vec2 v_uv;
void main() {
  float ndcX = u_rect.x + a_pos.x * u_rect.z;
  float ndcY = u_rect.y - a_pos.y * u_rect.w;
  gl_Position = vec4(ndcX, ndcY, 0.0, 1.0);
  v_uv = a_uv;
}
`;

const FRAG_SRC = `#version 300 es
precision highp float;
in vec2 v_uv;
uniform sampler2D u_tex;
uniform float u_alpha;
out vec4 outColor;
void main() {
  // Textures are uploaded with UNPACK_PREMULTIPLY_ALPHA_WEBGL=1 so mipmap
  // filtering and Porter-Duff blending never introduce dark edge halos.
  vec4 c = texture(u_tex, v_uv);
  outColor = c * u_alpha;
}
`;

function computeContainRect(
  canvasW: number,
  canvasH: number,
  imgW: number,
  imgH: number,
): { x: number; y: number; w: number; h: number } {
  const safeCw = Math.max(1, canvasW);
  const safeCh = Math.max(1, canvasH);
  const safeIw = Math.max(1, imgW);
  const safeIh = Math.max(1, imgH);
  const scale = Math.min(safeCw / safeIw, safeCh / safeIh);
  const drawW = safeIw * scale;
  const drawH = safeIh * scale;
  return {
    x: (safeCw - drawW) * 0.5,
    y: (safeCh - drawH) * 0.5,
    w: drawW,
    h: drawH,
  };
}

function createWebGL2Renderer(canvas: HTMLCanvasElement): PuppetRendererHandle | null {
  let gl: WebGL2RenderingContext | null = null;
  try {
    gl = canvas.getContext('webgl2', {
      alpha: true,
      antialias: true,
      premultipliedAlpha: true,
      preserveDrawingBuffer: true,
    });
  } catch {
    return null;
  }
  if (!gl) return null;

  const compile = (type: number, source: string): WebGLShader | null => {
    const sh = gl!.createShader(type);
    if (!sh) return null;
    gl!.shaderSource(sh, source);
    gl!.compileShader(sh);
    if (!gl!.getShaderParameter(sh, gl!.COMPILE_STATUS)) {
      gl!.deleteShader(sh);
      return null;
    }
    return sh;
  };

  const vs = compile(gl.VERTEX_SHADER, VERT_SRC);
  const fs = compile(gl.FRAGMENT_SHADER, FRAG_SRC);
  if (!vs || !fs) {
    if (vs) gl.deleteShader(vs);
    if (fs) gl.deleteShader(fs);
    return null;
  }

  const program = gl.createProgram();
  if (!program) {
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    return null;
  }
  gl.attachShader(program, vs);
  gl.attachShader(program, fs);
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) {
    gl.deleteProgram(program);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    return null;
  }

  const locPos = gl.getAttribLocation(program, 'a_pos');
  const locUv = gl.getAttribLocation(program, 'a_uv');
  const locRect = gl.getUniformLocation(program, 'u_rect');
  const locTex = gl.getUniformLocation(program, 'u_tex');
  const locAlpha = gl.getUniformLocation(program, 'u_alpha');

  const portraitMesh = createGridMesh(16, 20);
  const layerMesh = createGridMesh(8, 8);

  const posBuf = gl.createBuffer();
  const uvBuf = gl.createBuffer();
  const idxBuf = gl.createBuffer();
  const vao = gl.createVertexArray();
  const textures = new Map<HTMLImageElement, WebGLTexture>();
  let lastIndexMesh: GridMeshBuffers | null = null;
  const anisoExt =
    gl.getExtension('EXT_texture_filter_anisotropic') ||
    gl.getExtension('MOZ_EXT_texture_filter_anisotropic') ||
    gl.getExtension('WEBKIT_EXT_texture_filter_anisotropic');
  const maxAniso = anisoExt
    ? Math.min(4, Number(gl.getParameter(anisoExt.MAX_TEXTURE_MAX_ANISOTROPY_EXT) || 1))
    : 1;

  const getTexture = (img: HTMLImageElement): WebGLTexture | null => {
    if (!img.complete || img.naturalWidth === 0) return null;
    const existing = textures.get(img);
    if (existing) return existing;
    const tex = gl!.createTexture();
    if (!tex) return null;
    gl!.bindTexture(gl!.TEXTURE_2D, tex);
    gl!.pixelStorei(gl!.UNPACK_FLIP_Y_WEBGL, 0);
    gl!.pixelStorei(gl!.UNPACK_PREMULTIPLY_ALPHA_WEBGL, 1);
    gl!.texImage2D(gl!.TEXTURE_2D, 0, gl!.RGBA, gl!.RGBA, gl!.UNSIGNED_BYTE, img);
    gl!.texParameteri(gl!.TEXTURE_2D, gl!.TEXTURE_WRAP_S, gl!.CLAMP_TO_EDGE);
    gl!.texParameteri(gl!.TEXTURE_2D, gl!.TEXTURE_WRAP_T, gl!.CLAMP_TO_EDGE);
    gl!.generateMipmap(gl!.TEXTURE_2D);
    gl!.texParameteri(gl!.TEXTURE_2D, gl!.TEXTURE_MIN_FILTER, gl!.LINEAR_MIPMAP_LINEAR);
    gl!.texParameteri(gl!.TEXTURE_2D, gl!.TEXTURE_MAG_FILTER, gl!.LINEAR);
    if (anisoExt && maxAniso > 1) {
      gl!.texParameterf(gl!.TEXTURE_2D, anisoExt.TEXTURE_MAX_ANISOTROPY_EXT, maxAniso);
    }
    textures.set(img, tex);
    return tex;
  };

  const drawMesh = (
    mesh: GridMeshBuffers,
    img: HTMLImageElement,
    rect: { x: number; y: number; w: number; h: number },
    alpha = 1,
  ) => {
    const tex = getTexture(img);
    if (!tex) return;
    const cw = Math.max(1, canvas.width);
    const ch = Math.max(1, canvas.height);
    const ndcX = (rect.x / cw) * 2 - 1;
    const ndcY = 1 - (rect.y / ch) * 2;
    const ndcW = (rect.w / cw) * 2;
    const ndcH = (rect.h / ch) * 2;

    gl!.bindVertexArray(vao);
    gl!.useProgram(program);
    gl!.uniform4f(locRect, ndcX, ndcY, ndcW, ndcH);
    gl!.uniform1f(locAlpha, alpha);
    gl!.activeTexture(gl!.TEXTURE0);
    gl!.bindTexture(gl!.TEXTURE_2D, tex);
    gl!.uniform1i(locTex, 0);

    gl!.bindBuffer(gl!.ARRAY_BUFFER, posBuf);
    gl!.bufferData(gl!.ARRAY_BUFFER, mesh.positions, gl!.DYNAMIC_DRAW);
    gl!.enableVertexAttribArray(locPos);
    gl!.vertexAttribPointer(locPos, 2, gl!.FLOAT, false, 0, 0);

    gl!.bindBuffer(gl!.ARRAY_BUFFER, uvBuf);
    if (lastIndexMesh !== mesh) {
      gl!.bufferData(gl!.ARRAY_BUFFER, mesh.uvs, gl!.STATIC_DRAW);
    }
    gl!.enableVertexAttribArray(locUv);
    gl!.vertexAttribPointer(locUv, 2, gl!.FLOAT, false, 0, 0);

    gl!.bindBuffer(gl!.ELEMENT_ARRAY_BUFFER, idxBuf);
    if (lastIndexMesh !== mesh) {
      gl!.bufferData(gl!.ELEMENT_ARRAY_BUFFER, mesh.indices, gl!.STATIC_DRAW);
      lastIndexMesh = mesh;
    }

    gl!.drawElements(gl!.TRIANGLES, mesh.indices.length, gl!.UNSIGNED_SHORT, 0);
  };

  return {
    backend: 'webgl2',
    render(manifest, assets, frame) {
      gl!.viewport(0, 0, canvas.width, canvas.height);
      gl!.clearColor(0, 0, 0, 0);
      gl!.clear(gl!.COLOR_BUFFER_BIT);
      gl!.enable(gl!.BLEND);
      gl!.blendFunc(gl!.ONE, gl!.ONE_MINUS_SRC_ALPHA);

      const useLayered = manifest.rigMode === 'layered' && manifest.parts.length > 0 && assets.parts.size > 0;
      if (useLayered) {
        const refImg = assets.master || assets.parts.values().next().value;
        const rect = computeContainRect(
          canvas.width,
          canvas.height,
          refImg?.naturalWidth || manifest.width,
          refImg?.naturalHeight || manifest.height,
        );
        const visibleParts = manifest.parts.filter((p) => p.visible !== false).sort((a, b) => a.z - b.z);
        const availVisemes = new Set<PuppetViseme>();
        let hasClosed = false;
        let hasHappy = false;
        for (const p of visibleParts) {
          if (!assets.parts.has(p.id)) continue;
          if (p.role === 'mouth' && p.viseme) availVisemes.add(p.viseme);
          if (p.role === 'eyes_closed') hasClosed = true;
          if (p.role === 'eyes_happy') hasHappy = true;
        }
        const activeViseme = selectActiveViseme(frame.pose.mouthOpen, frame.pose.mouthForm, availVisemes);
        const showHappyEyes = hasHappy && frame.pose.happy > 0.55 && frame.blinkAmount < 0.5;
        const showClosedEyes = hasClosed && frame.blinkAmount >= 0.55;

        for (const part of visibleParts) {
          const img = assets.parts.get(part.id);
          if (!img) continue;
          if (part.role === 'mouth' && part.viseme && part.viseme !== activeViseme) continue;
          if (part.role === 'eyes_closed' && !showClosedEyes) continue;
          if (part.role === 'eyes_happy' && !showHappyEyes) continue;
          if ((part.role === 'eye_white' || part.role === 'iris' || part.role === 'lash') && (showClosedEyes || showHappyEyes)) {
            continue;
          }
          deformLayerMesh(layerMesh, part, manifest, frame);
          drawMesh(layerMesh, img, rect, 1);
        }
        return;
      }

      const master = assets.master;
      if (!master) return;
      const rect = computeContainRect(canvas.width, canvas.height, master.naturalWidth || manifest.width, master.naturalHeight || manifest.height);
      deformPortraitMesh(portraitMesh, manifest, frame);
      drawMesh(portraitMesh, master, rect, 1);
    },
    dispose() {
      for (const tex of textures.values()) {
        gl!.deleteTexture(tex);
      }
      textures.clear();
      if (posBuf) gl!.deleteBuffer(posBuf);
      if (uvBuf) gl!.deleteBuffer(uvBuf);
      if (idxBuf) gl!.deleteBuffer(idxBuf);
      if (vao) gl!.deleteVertexArray(vao);
      gl!.deleteProgram(program);
      gl!.deleteShader(vs);
      gl!.deleteShader(fs);
      gl!.getExtension('WEBGL_lose_context')?.loseContext();
    },
  };
}

function drawTexturedTriangle2D(
  ctx: CanvasRenderingContext2D,
  img: HTMLImageElement,
  sx0: number, sy0: number, sx1: number, sy1: number, sx2: number, sy2: number,
  dx0: number, dy0: number, dx1: number, dy1: number, dx2: number, dy2: number,
): void {
  const denom = sx0 * (sy1 - sy2) + sx1 * (sy2 - sy0) + sx2 * (sy0 - sy1);
  if (Math.abs(denom) < 1e-6) return;

  // Expand clip triangle slightly from centroid by 0.45px to avoid anti-alias seams
  const cx = (dx0 + dx1 + dx2) / 3;
  const cy = (dy0 + dy1 + dy2) / 3;
  const expand = (px: number, py: number): [number, number] => {
    const vx = px - cx;
    const vy = py - cy;
    const len = Math.hypot(vx, vy);
    if (len < 1e-4) return [px, py];
    return [px + (vx / len) * 0.45, py + (vy / len) * 0.45];
  };
  const [ex0, ey0] = expand(dx0, dy0);
  const [ex1, ey1] = expand(dx1, dy1);
  const [ex2, ey2] = expand(dx2, dy2);

  const m11 = (dx0 * (sy1 - sy2) + dx1 * (sy2 - sy0) + dx2 * (sy0 - sy1)) / denom;
  const m12 = (dy0 * (sy1 - sy2) + dy1 * (sy2 - sy0) + dy2 * (sy0 - sy1)) / denom;
  const m21 = (dx0 * (sx2 - sx1) + dx1 * (sx0 - sx2) + dx2 * (sx1 - sx0)) / denom;
  const m22 = (dy0 * (sx2 - sx1) + dy1 * (sx0 - sx2) + dy2 * (sx1 - sx0)) / denom;
  const dx = (dx0 * (sx1 * sy2 - sx2 * sy1) + dx1 * (sx2 * sy0 - sx0 * sy2) + dx2 * (sx0 * sy1 - sx1 * sy0)) / denom;
  const dy = (dy0 * (sx1 * sy2 - sx2 * sy1) + dy1 * (sx2 * sy0 - sx0 * sy2) + dy2 * (sx0 * sy1 - sx1 * sy0)) / denom;

  ctx.save();
  ctx.beginPath();
  ctx.moveTo(ex0, ey0);
  ctx.lineTo(ex1, ey1);
  ctx.lineTo(ex2, ey2);
  ctx.closePath();
  ctx.clip();
  ctx.transform(m11, m12, m21, m22, dx, dy);
  ctx.drawImage(img, 0, 0);
  ctx.restore();
}

function createCanvas2DRenderer(canvas: HTMLCanvasElement): PuppetRendererHandle {
  const ctx = canvas.getContext('2d');
  const portraitMesh = createGridMesh(16, 20);
  const layerMesh = createGridMesh(8, 8);

  const drawMesh2D = (
    mesh: GridMeshBuffers,
    img: HTMLImageElement,
    rect: { x: number; y: number; w: number; h: number },
  ) => {
    if (!ctx || !img.complete || img.naturalWidth === 0) return;
    const iw = img.naturalWidth;
    const ih = img.naturalHeight;
    const { uvs, positions, indices } = mesh;
    for (let i = 0; i < indices.length; i += 3) {
      const i0 = indices[i] * 2;
      const i1 = indices[i + 1] * 2;
      const i2 = indices[i + 2] * 2;
      drawTexturedTriangle2D(
        ctx,
        img,
        uvs[i0] * iw, uvs[i0 + 1] * ih,
        uvs[i1] * iw, uvs[i1 + 1] * ih,
        uvs[i2] * iw, uvs[i2 + 1] * ih,
        rect.x + positions[i0] * rect.w, rect.y + positions[i0 + 1] * rect.h,
        rect.x + positions[i1] * rect.w, rect.y + positions[i1 + 1] * rect.h,
        rect.x + positions[i2] * rect.w, rect.y + positions[i2 + 1] * rect.h,
      );
    }
  };

  return {
    backend: 'canvas2d',
    render(manifest, assets, frame, options) {
      if (!ctx) return;
      ctx.imageSmoothingEnabled = true;
      ctx.imageSmoothingQuality = 'high';
      ctx.clearRect(0, 0, canvas.width, canvas.height);

      const useLayered = manifest.rigMode === 'layered' && manifest.parts.length > 0 && assets.parts.size > 0;
      if (useLayered) {
        const refImg = assets.master || assets.parts.values().next().value;
        const rect = computeContainRect(
          canvas.width,
          canvas.height,
          refImg?.naturalWidth || manifest.width,
          refImg?.naturalHeight || manifest.height,
        );
        const visibleParts = manifest.parts.filter((p) => p.visible !== false).sort((a, b) => a.z - b.z);
        const availVisemes = new Set<PuppetViseme>();
        let hasClosed = false;
        let hasHappy = false;
        for (const p of visibleParts) {
          if (!assets.parts.has(p.id)) continue;
          if (p.role === 'mouth' && p.viseme) availVisemes.add(p.viseme);
          if (p.role === 'eyes_closed') hasClosed = true;
          if (p.role === 'eyes_happy') hasHappy = true;
        }
        const activeViseme = selectActiveViseme(frame.pose.mouthOpen, frame.pose.mouthForm, availVisemes);
        const showHappyEyes = hasHappy && frame.pose.happy > 0.55 && frame.blinkAmount < 0.5;
        const showClosedEyes = hasClosed && frame.blinkAmount >= 0.55;

        for (const part of visibleParts) {
          const img = assets.parts.get(part.id);
          if (!img) continue;
          if (part.role === 'mouth' && part.viseme && part.viseme !== activeViseme) continue;
          if (part.role === 'eyes_closed' && !showClosedEyes) continue;
          if (part.role === 'eyes_happy' && !showHappyEyes) continue;
          if ((part.role === 'eye_white' || part.role === 'iris' || part.role === 'lash') && (showClosedEyes || showHappyEyes)) {
            continue;
          }
          deformLayerMesh(layerMesh, part, manifest, frame);
          drawMesh2D(layerMesh, img, rect);
        }
        return;
      }

      const master = assets.master;
      if (!master) return;
      const rect = computeContainRect(canvas.width, canvas.height, master.naturalWidth || manifest.width, master.naturalHeight || manifest.height);
      deformPortraitMesh(portraitMesh, manifest, frame);
      drawMesh2D(portraitMesh, master, rect);

      if (!options?.skipOverlays) {
        // Soft mouth speech shadow + blush cue in portrait-mesh mode
        if (frame.pose.mouthOpen > 0.08) {
          const mx = rect.x + (manifest.mouth.x + frame.pose.yaw * 0.028) * rect.w;
          const my = rect.y + (manifest.mouth.y + frame.pose.pitch * 0.022 + frame.pose.mouthOpen * manifest.mouth.w * 0.08) * rect.h;
          const rx = manifest.mouth.w * rect.w * (0.38 - frame.pose.mouthForm * 0.06);
          const ry = Math.max(1.5, frame.pose.mouthOpen * manifest.mouth.w * rect.h * 0.24);
          ctx.save();
          ctx.fillStyle = `rgba(92, 34, 46, ${Math.min(0.45, frame.pose.mouthOpen * 0.42).toFixed(3)})`;
          ctx.beginPath();
          ctx.ellipse(mx, my, Math.max(2, rx), ry, 0, 0, Math.PI * 2);
          ctx.fill();
          ctx.restore();
        }
        if (frame.pose.shy > 0.15) {
          const alpha = Math.min(0.28, frame.pose.shy * 0.26);
          ctx.save();
          ctx.fillStyle = `rgba(244, 114, 134, ${alpha.toFixed(3)})`;
          const drawBlush = (ex: number, ey: number) => {
            const bx = rect.x + (ex + frame.pose.yaw * 0.028) * rect.w;
            const by = rect.y + (ey + manifest.eyes.size * 1.45 + frame.pose.pitch * 0.022) * rect.h;
            ctx.beginPath();
            ctx.ellipse(bx, by, manifest.eyes.size * rect.w * 0.9, manifest.eyes.size * rect.h * 0.42, 0, 0, Math.PI * 2);
            ctx.fill();
          };
          drawBlush(manifest.eyes.l[0], manifest.eyes.l[1]);
          drawBlush(manifest.eyes.r[0], manifest.eyes.r[1]);
          ctx.restore();
        }
      }
    },
    dispose() {
      // Canvas2D needs no explicit GPU teardown.
    },
  };
}

export function createPuppetRenderer(canvas: HTMLCanvasElement, preferCanvas2D = false): PuppetRendererHandle {
  if (!preferCanvas2D) {
    const gl2 = createWebGL2Renderer(canvas);
    if (gl2) return gl2;
  }
  return createCanvas2DRenderer(canvas);
}

export interface RestPoseDiffReport {
  maxDelta: number;
  meanDelta: number;
  pass: boolean;
  sampledPixels: number;
  backend: 'webgl2' | 'canvas2d';
}

/**
 * Rest-Pose QA Diff Check:
 * Renders the puppet at exact neutral rest pose and compares against the raw master portrait.
 */
export function computeRestPoseDiff(
  manifest: PuppetManifestV1,
  assets: PuppetRenderAssets,
): RestPoseDiffReport | null {
  const master = assets.master;
  if (!master || !master.complete || master.naturalWidth === 0) return null;

  const w = 180;
  const h = 240;
  const refCanvas = document.createElement('canvas');
  refCanvas.width = w;
  refCanvas.height = h;
  const refCtx = refCanvas.getContext('2d', { willReadFrequently: true });
  if (!refCtx) return null;

  const rect = computeContainRect(w, h, master.naturalWidth, master.naturalHeight);
  refCtx.clearRect(0, 0, w, h);
  refCtx.drawImage(master, rect.x, rect.y, rect.w, rect.h);

  const testCanvas = document.createElement('canvas');
  testCanvas.width = w;
  testCanvas.height = h;
  const renderer = createPuppetRenderer(testCanvas, false);
  const restFrame: PuppetRuntimeFrame = {
    pose: { ...DEFAULT_PUPPET_POSE, mouthForm: 0 },
    breathOffset: 0,
    hairLagX: 0,
    hairLagY: 0,
    blinkAmount: 0,
  };
  renderer.render(manifest, assets, restFrame, { skipOverlays: true });

  // Read back via Canvas2D copy so both WebGL2 and Canvas2D are sampled uniformly
  const probeCanvas = document.createElement('canvas');
  probeCanvas.width = w;
  probeCanvas.height = h;
  const probeCtx = probeCanvas.getContext('2d', { willReadFrequently: true });
  if (!probeCtx) {
    renderer.dispose();
    return null;
  }
  probeCtx.drawImage(testCanvas, 0, 0);

  let maxDelta = 0;
  let sumDelta = 0;
  let count = 0;
  try {
    const a = refCtx.getImageData(0, 0, w, h).data;
    const b = probeCtx.getImageData(0, 0, w, h).data;
    for (let i = 0; i < a.length; i += 4) {
      if (a[i + 3] < 12 && b[i + 3] < 12) continue;
      const d = Math.max(Math.abs(a[i] - b[i]), Math.abs(a[i + 1] - b[i + 1]), Math.abs(a[i + 2] - b[i + 2]));
      if (d > maxDelta) maxDelta = d;
      sumDelta += d;
      count += 1;
    }
  } catch {
    renderer.dispose();
    return null;
  }

  const backend = renderer.backend;
  renderer.dispose();
  const meanDelta = count > 0 ? sumDelta / count : 0;
  return {
    maxDelta,
    meanDelta: Number(meanDelta.toFixed(2)),
    pass: meanDelta <= 6.5,
    sampledPixels: count,
    backend,
  };
}
