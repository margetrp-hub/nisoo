import { apiRequest, resolveMediaUrl } from '../../lib/api';
import { resolveDesktopAssetUrl } from '../../lib/desktopBridge';
import {
  DEFAULT_COMPANION_ID,
  OFFICIAL_PRETUNED_REGISTRY_URL,
} from '../../config/nisooConfig';
import type { CompanionActivityItem } from '../chat/types';

export type AvatarPackMode = 'builtin' | 'states' | 'live2d' | 'puppet' | '3d';

export type PresenceStateCode =
  | 'idle'
  | 'listening'
  | 'thinking'
  | 'talking'
  | 'working'
  | 'approval'
  | 'happy'
  | 'sleeping';

export type AvatarSlotCode = PresenceStateCode | 'startup' | 'wallpaper';

export type SkinBackdropKind =
  | ''
  | 'auto'
  | 'none'
  | 'fluid'
  | 'fluted-glass'
  | 'rays'
  | 'nebula'
  | 'particles'
  | 'grid';

export type AvatarSkinConfig = {
  presetId?: string;
  accentColor?: string;
  backdropKind?: SkinBackdropKind;
  wallpaperOpacity?: number;
  wallpaperBlur?: number;
  startupEnabled?: boolean;
  startupMuted?: boolean;
  startupMaxSec?: number;
};

export type AvatarPuppetInfo = {
  manifestUrl?: string;
  masterUrl?: string;
  partCount: number;
  hasLayeredParts: boolean;
  rigMode?: string;
  fileCount: number;
};

export type PuppetPromptPartSpec = {
  id: string;
  label: string;
  role: string;
  z: number;
  depth: number;
  group: string;
  prompt: string;
};

export type PuppetPromptsResponse = {
  masterPromptTemplate: string;
  parts: PuppetPromptPartSpec[];
};

export type PuppetDecomposeResponse = {
  ok: boolean;
  mode: 'layered' | 'portrait-mesh' | string;
  fallbackToPortraitMesh?: boolean;
  notice?: string;
  suggestedManifest?: Record<string, unknown>;
  generatedParts?: Record<string, string>;
  prompts?: PuppetPromptPartSpec[];
};

export type Avatar3DInfo = {
  modelUrl?: string;
  format?: 'glb' | 'vrm' | 'builtin-3d' | string;
  fileName?: string;
  fileSize?: number;
};

export type AvatarPackInfo = {
  personaId: string;
  mode: AvatarPackMode;
  states: Record<string, string>;
  availableCharacterStates?: number;
  assetSource?: string;
  live2d: {
    modelJsonUrl?: string;
    hasCubismCore: boolean;
    cubismCoreUrl?: string;
    fileCount: number;
  };
  puppet?: AvatarPuppetInfo;
  model3d?: Avatar3DInfo;
  skin?: AvatarSkinConfig;
};

export type PresenceMeta = {
  state: PresenceStateCode;
  label: string;
  accent: string;
};

export const AVATAR_STATE_SLOTS: ReadonlyArray<{
  slot: PresenceStateCode;
  label: string;
  hint: string;
  recommended?: boolean;
}> = [
  { slot: 'idle', label: '待机呼吸', hint: '日常陪伴与基准保底画面', recommended: true },
  { slot: 'talking', label: '开口说话', hint: '语音或流式输出时切换', recommended: true },
  { slot: 'listening', label: '倾听语音', hint: '麦克风与通话聆听状态' },
  { slot: 'thinking', label: '思考推理', hint: '等待大模型响应阶段' },
  { slot: 'working', label: '动手干活', hint: '调用工具与处理文件阶段' },
  { slot: 'approval', label: '等待确认', hint: '高风险操作询问授权阶段' },
  { slot: 'happy', label: '开心回应', hint: '收到鼓励或愉悦情绪状态' },
  { slot: 'sleeping', label: '深夜休眠', hint: '深夜时段或困倦语气状态' },
];

export const DEFAULT_AVATAR_PERSONA_ID = DEFAULT_COMPANION_ID;

export type HomesteadStandeeSpec = {
  idleUrl: string;
  waveUrl: string;
  rimColor?: string;
};

export type OfficialPretunedPuppetEntry = {
  id: string;
  label: string;
  tagline: string;
  badge: string;
  manifestUrl: string;
  masterUrl: string;
  thumbUrl: string;
  partCount: number;
  stickersManifestUrl?: string;
  homesteadStandee?: HomesteadStandeeSpec;
};

/**
 * 出厂离线精调 2.5D 角色注册表由 `/puppets/registry.json` 单一数据源驱动，
 * 不在前端组件里散落硬编码角色路径；增补新角色只需在注册表新增一条即可自动生效。
 */
let pretunedRegistryCache: ReadonlyArray<OfficialPretunedPuppetEntry> = [];
let pretunedRegistryMap: Readonly<Record<string, OfficialPretunedPuppetEntry>> = {};
let pretunedRegistryInflight: Promise<ReadonlyArray<OfficialPretunedPuppetEntry>> | null = null;
let pretunedRegistryLoaded = false;
const pretunedRegistryListeners = new Set<() => void>();

function normalizePretunedEntryUrls(item: OfficialPretunedPuppetEntry): OfficialPretunedPuppetEntry {
  return {
    ...item,
    manifestUrl: resolveDesktopAssetUrl(item.manifestUrl),
    masterUrl: resolveDesktopAssetUrl(item.masterUrl),
    thumbUrl: resolveDesktopAssetUrl(item.thumbUrl),
    stickersManifestUrl: item.stickersManifestUrl ? resolveDesktopAssetUrl(item.stickersManifestUrl) : undefined,
    homesteadStandee: item.homesteadStandee
      ? {
          ...item.homesteadStandee,
          idleUrl: resolveDesktopAssetUrl(item.homesteadStandee.idleUrl),
          waveUrl: resolveDesktopAssetUrl(item.homesteadStandee.waveUrl),
        }
      : undefined,
  };
}

function indexPretunedEntries(entries: ReadonlyArray<OfficialPretunedPuppetEntry>) {
  const normalized = entries
    .filter((e) => Boolean(e?.id && e?.manifestUrl))
    .map(normalizePretunedEntryUrls);
  const nextMap: Record<string, OfficialPretunedPuppetEntry> = {};
  for (const item of normalized) {
    const key = (item.id || '').trim().toLowerCase();
    if (key && item.manifestUrl) {
      nextMap[key] = item;
    }
  }
  pretunedRegistryCache = normalized;
  pretunedRegistryMap = nextMap;
  pretunedRegistryLoaded = true;
  pretunedRegistryListeners.forEach((fn) => fn());
}

export function subscribeOfficialPretunedRegistry(listener: () => void): () => void {
  pretunedRegistryListeners.add(listener);
  if (!pretunedRegistryLoaded && typeof window !== 'undefined') {
    void fetchOfficialPretunedRegistry();
  }
  return () => {
    pretunedRegistryListeners.delete(listener);
  };
}

export function getOfficialPretunedPuppetList(): ReadonlyArray<OfficialPretunedPuppetEntry> {
  return pretunedRegistryCache;
}

export function getOfficialPretunedRegistryMap(): Readonly<Record<string, OfficialPretunedPuppetEntry>> {
  return pretunedRegistryMap;
}

export async function fetchOfficialPretunedRegistry(
  signal?: AbortSignal,
): Promise<ReadonlyArray<OfficialPretunedPuppetEntry>> {
  if (pretunedRegistryLoaded) return pretunedRegistryCache;
  if (!pretunedRegistryInflight) {
    const primaryUrl = resolveDesktopAssetUrl(OFFICIAL_PRETUNED_REGISTRY_URL);
    const loadRegistry = async () => {
      const tryFetch = async (url: string) => {
        const resp = await fetch(url, { cache: 'no-cache' });
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        return (await resp.json()) as { items?: OfficialPretunedPuppetEntry[] };
      };
      try {
        const data = await tryFetch(primaryUrl);
        indexPretunedEntries(Array.isArray(data?.items) ? data.items : []);
        return pretunedRegistryCache;
      } catch {
        if (primaryUrl !== OFFICIAL_PRETUNED_REGISTRY_URL) {
          try {
            const data = await tryFetch(OFFICIAL_PRETUNED_REGISTRY_URL);
            indexPretunedEntries(Array.isArray(data?.items) ? data.items : []);
            return pretunedRegistryCache;
          } catch {
            // fall through
          }
        }
        pretunedRegistryInflight = null;
        return pretunedRegistryCache;
      }
    };
    pretunedRegistryInflight = loadRegistry();
  }
  if (!signal) return pretunedRegistryInflight;
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve(pretunedRegistryCache);
      return;
    }
    const onAbort = () => resolve(pretunedRegistryCache);
    signal.addEventListener('abort', onAbort, { once: true });
    void pretunedRegistryInflight!.then((items) => {
      signal.removeEventListener('abort', onAbort);
      resolve(items);
    });
  });
}

export function resolveOfficialPretunedPuppet(personaId?: string): OfficialPretunedPuppetEntry | null {
  const key = (personaId || '').trim().toLowerCase();
  if (!key) return null;
  if (!pretunedRegistryLoaded && typeof window !== 'undefined') {
    void fetchOfficialPretunedRegistry();
  }
  if (!Object.prototype.hasOwnProperty.call(pretunedRegistryMap, key)) {
    return null;
  }
  return pretunedRegistryMap[key];
}

const STARTUP_PLAYED_SESSION_KEY = 'nisoo:startup-played:v1';

export function hasStartupPlayedInSession(): boolean {
  try {
    return typeof window !== 'undefined' && window.sessionStorage.getItem(STARTUP_PLAYED_SESSION_KEY) === '1';
  } catch {
    return false;
  }
}

export function markStartupPlayedInSession(): void {
  try {
    if (typeof window !== 'undefined') {
      window.sessionStorage.setItem(STARTUP_PLAYED_SESSION_KEY, '1');
    }
  } catch {
    // Ignore storage errors.
  }
}

export const AVATAR_PACK_UPDATED_EVENT = 'nisoo:avatar-pack-updated';

const avatarPackInflight = new Map<string, Promise<AvatarPackInfo>>();
const avatarPackCache = new Map<string, { value: AvatarPackInfo; at: number }>();
const AVATAR_PACK_CACHE_TTL_MS = 15000;

export function emitAvatarPackUpdated(pack: AvatarPackInfo) {
  const key = (pack?.personaId || DEFAULT_AVATAR_PERSONA_ID).trim() || DEFAULT_AVATAR_PERSONA_ID;
  avatarPackCache.set(key, { value: pack, at: Date.now() });
  avatarPackInflight.delete(key);
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent<AvatarPackInfo>(AVATAR_PACK_UPDATED_EVENT, { detail: pack }));
  }
}

export function resolvePresenceState({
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
}: {
  hasPendingApproval?: boolean;
  hasPendingDecision?: boolean;
  activeDelegationCount?: number;
  batchCompleted?: boolean;
  isSpeaking?: boolean;
  isListening?: boolean;
  statusText?: string;
  sending?: boolean;
  moodLabel?: string;
  moodCode?: string;
}): PresenceMeta {
  if (hasPendingApproval || hasPendingDecision) {
    return { state: 'approval', label: hasPendingDecision ? '等你拍板方案' : '等你点头确认', accent: '#f59e0b' };
  }
  if (isSpeaking) {
    return { state: 'talking', label: '正在轻声回复', accent: '#22d3ee' };
  }
  if (isListening) {
    return { state: 'listening', label: '认真倾听中', accent: '#10b981' };
  }
  if ((activeDelegationCount || 0) > 0) {
    return { state: 'working', label: `协作推进中 · ${activeDelegationCount} 个助手`, accent: '#3b82f6' };
  }
  const st = (statusText || '').toLowerCase();
  if (sending && (st.includes('工具') || st.includes('读取') || st.includes('写入') || st.includes('搜索') || st.includes('执行') || st.includes('调用'))) {
    return { state: 'working', label: '正在动手处理任务', accent: '#3b82f6' };
  }
  if (sending) {
    return { state: 'thinking', label: '正在整理思绪', accent: '#818cf8' };
  }
  if (batchCompleted) {
    return { state: 'happy', label: '本轮全部收工啦', accent: '#10b981' };
  }
  const moodCombined = `${moodCode || ''} ${moodLabel || ''}`.toLowerCase();
  if (moodCombined.includes('sleepy') || moodCombined.includes('困') || moodCombined.includes('蔫')) {
    return { state: 'sleeping', label: '有点犯困休眠中', accent: '#a78bfa' };
  }
  if (moodCombined.includes('happy') || moodCombined.includes('cheerful') || moodCombined.includes('开心') || moodCombined.includes('不错')) {
    return { state: 'happy', label: '心情晴朗在线', accent: '#38bdf8' };
  }
  if (moodCombined.includes('shy') || moodCombined.includes('害羞')) {
    return { state: 'happy', label: '微醺温柔陪伴', accent: '#fb7185' };
  }
  return { state: 'idle', label: '专注陪伴中', accent: '#22d3ee' };
}

export function isVideoMediaURL(url: string): boolean {
  const clean = url.split('?')[0].toLowerCase();
  return clean.endsWith('.webm') || clean.endsWith('.mp4') || clean.endsWith('.mov');
}

export const STATE_FALLBACK_CHAINS: Record<PresenceStateCode, readonly PresenceStateCode[]> = {
  idle: ['idle', 'happy'],
  talking: ['talking', 'happy', 'idle'],
  listening: ['listening', 'idle', 'happy'],
  thinking: ['thinking', 'working', 'idle'],
  working: ['working', 'thinking', 'idle'],
  approval: ['approval', 'listening', 'thinking', 'idle'],
  happy: ['happy', 'talking', 'idle'],
  sleeping: ['sleeping', 'idle'],
};

const NON_CHARACTER_SLOTS = new Set(['startup', 'wallpaper']);

export function resolveStateMediaURL(
  states: Record<string, string> | undefined,
  targetState: PresenceStateCode,
  failedUrls?: ReadonlySet<string>,
): string {
  if (!states) return '';
  const chain = STATE_FALLBACK_CHAINS[targetState] || ['idle'];
  for (const slot of chain) {
    const candidate = states[slot];
    if (candidate && !failedUrls?.has(candidate)) {
      return candidate;
    }
  }
  for (const [slot, candidate] of Object.entries(states)) {
    if (!NON_CHARACTER_SLOTS.has(slot) && candidate && !failedUrls?.has(candidate)) {
      return candidate;
    }
  }
  return '';
}

const PRELOAD_STATE_ORDER: readonly PresenceStateCode[] = [
  'idle',
  'talking',
  'listening',
  'thinking',
  'working',
  'happy',
  'approval',
  'sleeping',
];

const preloadedMediaUrls = new Set<string>();
const inflightPreloadUrls = new Set<string>();

function isDocumentConservingResources(): boolean {
  if (typeof document === 'undefined') return true;
  if (document.hidden) return true;
  const root = document.documentElement;
  if (root.getAttribute('data-page-hidden') === 'true' || root.classList.contains('nisoo-tray-hidden')) {
    return true;
  }
  const nav = typeof navigator !== 'undefined' ? (navigator as Navigator & { connection?: { saveData?: boolean } }) : undefined;
  return Boolean(nav?.connection?.saveData);
}

function trimPreloadCache(): void {
  if (preloadedMediaUrls.size <= 120) return;
  const iter = preloadedMediaUrls.values();
  while (preloadedMediaUrls.size > 96) {
    const first = iter.next();
    if (first.done) break;
    preloadedMediaUrls.delete(first.value);
  }
}

export function preloadAvatarPackStates(pack: AvatarPackInfo | null | undefined): () => void {
  if (typeof window === 'undefined' || !pack || pack.mode !== 'states' || !pack.states) {
    return () => {};
  }
  if (isDocumentConservingResources()) {
    return () => {};
  }

  const orderedUrls: string[] = [];
  const seen = new Set<string>();
  for (const slot of PRELOAD_STATE_ORDER) {
    const u = pack.states[slot];
    if (u && !seen.has(u) && !preloadedMediaUrls.has(u) && !inflightPreloadUrls.has(u)) {
      seen.add(u);
      orderedUrls.push(u);
    }
  }
  for (const [slot, u] of Object.entries(pack.states)) {
    if (!NON_CHARACTER_SLOTS.has(slot) && u && !seen.has(u) && !preloadedMediaUrls.has(u) && !inflightPreloadUrls.has(u)) {
      seen.add(u);
      orderedUrls.push(u);
    }
  }
  if (orderedUrls.length === 0) {
    return () => {};
  }

  let cancelled = false;
  const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
  const imageUrls: string[] = [];
  const videoUrls: string[] = [];
  const activeImages: Array<{ img: HTMLImageElement; url: string }> = [];
  const primaryVideoSlots = new Set<string>([pack.states.idle || '', pack.states.talking || ''].filter(Boolean));
  for (const u of orderedUrls) {
    if (isVideoMediaURL(u)) {
      if (primaryVideoSlots.size === 0 || primaryVideoSlots.has(u)) {
        videoUrls.push(u);
      }
    } else {
      imageUrls.push(u);
    }
  }

  for (const url of imageUrls) {
    inflightPreloadUrls.add(url);
    const img = new Image();
    img.decoding = 'async';
    activeImages.push({ img, url });
    img.onload = () => {
      inflightPreloadUrls.delete(url);
      if (cancelled) return;
      preloadedMediaUrls.add(url);
      trimPreloadCache();
      if (typeof img.decode === 'function') {
        void img.decode().catch(() => {});
      }
    };
    img.onerror = () => {
      inflightPreloadUrls.delete(url);
    };
    img.src = url;
  }

  // 视频仅在空闲时温和预热待机/说话首态（流式读完即释放缓冲，不驻留整段 ArrayBuffer）
  let videoIdleTimer = 0;
  const runVideoQueue = async () => {
    const queue = videoUrls.slice(0, 2);
    while (!cancelled && queue.length > 0) {
      if (isDocumentConservingResources()) return;
      const url = queue.shift();
      if (!url) return;
      inflightPreloadUrls.add(url);
      try {
        const resp = await fetch(url, {
          credentials: 'include',
          signal: controller?.signal,
        });
        if (resp.ok) {
          if (resp.body?.getReader) {
            const reader = resp.body.getReader();
            while (!cancelled) {
              const { done } = await reader.read();
              if (done) break;
            }
            if (cancelled) {
              void reader.cancel().catch(() => {});
            }
          } else {
            await resp.blob();
          }
          if (!cancelled) {
            preloadedMediaUrls.add(url);
            trimPreloadCache();
          }
        }
      } catch {
        // 忽略取消或网络错误
      } finally {
        inflightPreloadUrls.delete(url);
      }
    }
  };

  if (videoUrls.length > 0) {
    videoIdleTimer = window.setTimeout(() => {
      if (!cancelled) void runVideoQueue();
    }, 900);
  }

  const onVisibilityChange = () => {
    if (isDocumentConservingResources()) {
      cancelled = true;
      if (videoIdleTimer) window.clearTimeout(videoIdleTimer);
      controller?.abort();
    }
  };
  document.addEventListener('visibilitychange', onVisibilityChange);

  return () => {
    cancelled = true;
    if (videoIdleTimer) window.clearTimeout(videoIdleTimer);
    controller?.abort();
    for (const { img, url } of activeImages) {
      img.onload = null;
      img.onerror = null;
      img.src = '';
      inflightPreloadUrls.delete(url);
    }
    document.removeEventListener('visibilitychange', onVisibilityChange);
  };
}

function normalizeAvatarPackMediaUrls(pack: AvatarPackInfo): AvatarPackInfo {
  if (!pack || typeof pack !== 'object') return pack;
  const nextStates: Record<string, string> = {};
  if (pack.states) {
    for (const [k, v] of Object.entries(pack.states)) {
      nextStates[k] = v ? resolveMediaUrl(v) : v;
    }
  }
  const nextLive2d = pack.live2d
    ? {
        ...pack.live2d,
        modelJsonUrl: pack.live2d.modelJsonUrl ? resolveMediaUrl(pack.live2d.modelJsonUrl) : pack.live2d.modelJsonUrl,
      }
    : pack.live2d;
  const nextPuppet = pack.puppet
    ? {
        ...pack.puppet,
        manifestUrl: pack.puppet.manifestUrl ? resolveMediaUrl(pack.puppet.manifestUrl) : pack.puppet.manifestUrl,
        masterUrl: pack.puppet.masterUrl ? resolveMediaUrl(pack.puppet.masterUrl) : pack.puppet.masterUrl,
      }
    : pack.puppet;
  const nextModel3d = pack.model3d
    ? {
        ...pack.model3d,
        modelUrl: pack.model3d.modelUrl ? resolveMediaUrl(pack.model3d.modelUrl) : pack.model3d.modelUrl,
      }
    : pack.model3d;
  return {
    ...pack,
    states: pack.states ? nextStates : pack.states,
    live2d: nextLive2d,
    puppet: nextPuppet,
    model3d: nextModel3d,
  };
}

function raceWithSignal<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) {
    return Promise.reject(new DOMException('Aborted', 'AbortError'));
  }
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(new DOMException('Aborted', 'AbortError'));
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(
      (val) => {
        signal.removeEventListener('abort', onAbort);
        resolve(val);
      },
      (err) => {
        signal.removeEventListener('abort', onAbort);
        reject(err);
      },
    );
  });
}

export async function fetchAvatarPack(personaId?: string, signal?: AbortSignal): Promise<AvatarPackInfo> {
  const key = (personaId || DEFAULT_AVATAR_PERSONA_ID).trim() || DEFAULT_AVATAR_PERSONA_ID;
  const cached = avatarPackCache.get(key);
  if (cached && Date.now() - cached.at < AVATAR_PACK_CACHE_TTL_MS) {
    return cached.value;
  }
  let inflight = avatarPackInflight.get(key);
  if (!inflight) {
    const pid = encodeURIComponent(key);
    inflight = apiRequest<AvatarPackInfo>(`/api/v1/companion/avatar-pack?personaId=${pid}`)
      .then((res) => {
        const normalized = normalizeAvatarPackMediaUrls(res);
        avatarPackCache.set(key, { value: normalized, at: Date.now() });
        return normalized;
      })
      .finally(() => {
        avatarPackInflight.delete(key);
      });
    avatarPackInflight.set(key, inflight);
  }
  return raceWithSignal(inflight, signal);
}

export async function setAvatarPackMode(
  personaId: string,
  mode: AvatarPackMode,
  reset = false,
): Promise<AvatarPackInfo> {
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/mode', {
    method: 'POST',
    body: JSON.stringify({ personaId: personaId || DEFAULT_AVATAR_PERSONA_ID, mode, reset }),
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function uploadStateAsset(
  personaId: string,
  slot: AvatarSlotCode,
  file: File,
): Promise<AvatarPackInfo> {
  const form = new FormData();
  form.append('personaId', personaId || DEFAULT_AVATAR_PERSONA_ID);
  form.append('slot', slot);
  form.append('file', file, file.name);
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/state', {
    method: 'POST',
    body: form,
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function deleteStateAsset(
  personaId: string,
  slot: AvatarSlotCode,
): Promise<AvatarPackInfo> {
  const pid = encodeURIComponent(personaId || DEFAULT_AVATAR_PERSONA_ID);
  const s = encodeURIComponent(slot);
  const raw = await apiRequest<AvatarPackInfo>(`/api/v1/companion/avatar-pack/state?personaId=${pid}&slot=${s}`, {
    method: 'DELETE',
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function saveAvatarSkin(
  personaId: string,
  skin: AvatarSkinConfig,
): Promise<AvatarPackInfo> {
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/skin', {
    method: 'POST',
    body: JSON.stringify({ personaId: personaId || DEFAULT_AVATAR_PERSONA_ID, skin }),
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function applyAvatarMedia(params: {
  personaId: string;
  candidateId?: string;
  storageName?: string;
  mediaUrl?: string;
  slot?: AvatarSlotCode;
  label?: string;
}): Promise<{ ok: boolean; pack: AvatarPackInfo; activity?: CompanionActivityItem }> {
  const res = await apiRequest<{ ok: boolean; pack: AvatarPackInfo; activity?: CompanionActivityItem }>(
    '/api/v1/companion/avatar-pack/apply-media',
    {
      method: 'POST',
      body: JSON.stringify({
        ...params,
        personaId: params.personaId || DEFAULT_AVATAR_PERSONA_ID,
      }),
    },
  );
  if (res?.pack) {
    res.pack = normalizeAvatarPackMediaUrls(res.pack);
    emitAvatarPackUpdated(res.pack);
  }
  return res;
}

export function inferSlotFromFilename(filename: string): AvatarSlotCode | null {
  const lower = filename.toLowerCase();
  if (/(startup|splash|intro|boot|开机|启动|开场)/.test(lower)) return 'startup';
  if (/(wallpaper|backdrop|bg|wall|壁纸|背景)/.test(lower)) return 'wallpaper';
  if (/(idle|breath|stand|main|portrait|normal|待机|呼吸|默认)/.test(lower)) return 'idle';
  if (/(talk|speak|voice|say|wave|greet|说话|开口|讲话)/.test(lower)) return 'talking';
  if (/(listen|hear|mic|倾听|聆听)/.test(lower)) return 'listening';
  if (/(think|reason|ponder|read|book|study|思考|推理)/.test(lower)) return 'thinking';
  if (/(work|tool|code|busy|type|laptop|干活|工具|执行)/.test(lower)) return 'working';
  if (/(approv|confirm|ask|alert|确认|批准)/.test(lower)) return 'approval';
  if (/(happy|smile|cheer|joy|laugh|love|heart|开心|微笑|愉快)/.test(lower)) return 'happy';
  if (/(sleep|nap|night|tired|bed|rest|休眠|睡觉|困)/.test(lower)) return 'sleeping';
  if (/(q版|q-version|chibi|live2d|avatar|立绘)/.test(lower)) return 'idle';
  return null;
}

export async function uploadLive2DFolder(
  personaId: string,
  files: Array<{ file: File; relativePath: string }>,
): Promise<AvatarPackInfo> {
  const form = new FormData();
  form.append('personaId', personaId || DEFAULT_AVATAR_PERSONA_ID);
  for (const item of files) {
    form.append('paths', item.relativePath || item.file.name);
    form.append('files', item.file, item.file.name);
  }
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/live2d', {
    method: 'POST',
    body: form,
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function fetchPuppetPrompts(signal?: AbortSignal): Promise<PuppetPromptsResponse> {
  return apiRequest<PuppetPromptsResponse>('/api/v1/companion/puppet-prompts', { signal });
}

export async function uploadPuppetPack({
  personaId,
  manifest,
  masterFile,
  partFiles,
}: {
  personaId: string;
  manifest: Record<string, unknown>;
  masterFile?: File | null;
  partFiles?: Array<{ file: File; relativePath: string }>;
}): Promise<AvatarPackInfo> {
  const form = new FormData();
  form.append('personaId', personaId || DEFAULT_AVATAR_PERSONA_ID);
  form.append('manifest', JSON.stringify(manifest));
  if (masterFile) {
    form.append('master', masterFile, masterFile.name);
  }
  if (partFiles && partFiles.length > 0) {
    for (const item of partFiles) {
      form.append('paths', item.relativePath || item.file.name);
      form.append('files', item.file, item.file.name);
    }
  }
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/puppet', {
    method: 'POST',
    body: form,
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function deletePuppetPack(personaId: string): Promise<AvatarPackInfo> {
  const pid = encodeURIComponent(personaId || DEFAULT_AVATAR_PERSONA_ID);
  const raw = await apiRequest<AvatarPackInfo>(`/api/v1/companion/avatar-pack/puppet?personaId=${pid}`, {
    method: 'DELETE',
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function decomposePuppetPortrait(params: {
  personaId: string;
  imageDataUri: string;
  parts?: string[];
  preset?: string;
}): Promise<PuppetDecomposeResponse> {
  return apiRequest<PuppetDecomposeResponse>('/api/v1/companion/avatar-pack/puppet/decompose', {
    method: 'POST',
    body: JSON.stringify({
      ...params,
      personaId: params.personaId || DEFAULT_AVATAR_PERSONA_ID,
    }),
  });
}

export async function upload3DModel(personaId: string, file: File): Promise<AvatarPackInfo> {
  const form = new FormData();
  form.append('personaId', personaId || DEFAULT_AVATAR_PERSONA_ID);
  form.append('file', file, file.name);
  const raw = await apiRequest<AvatarPackInfo>('/api/v1/companion/avatar-pack/3d', {
    method: 'POST',
    body: form,
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}

export async function delete3DModel(personaId: string): Promise<AvatarPackInfo> {
  const pid = encodeURIComponent(personaId || DEFAULT_AVATAR_PERSONA_ID);
  const raw = await apiRequest<AvatarPackInfo>(`/api/v1/companion/avatar-pack/3d?personaId=${pid}`, {
    method: 'DELETE',
  });
  const pack = normalizeAvatarPackMediaUrls(raw);
  emitAvatarPackUpdated(pack);
  return pack;
}
