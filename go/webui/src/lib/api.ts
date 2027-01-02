export type ApiEnvelope<T> = {
  data?: T;
  error?: {
    code?: string;
    message?: string;
  };
};

export type Overview = {
  schemaVersion?: number;
  counts?: Record<string, number>;
  models?: {
    configured?: number;
    healthy?: number;
    unhealthy?: number;
    unknown?: number;
  };
  routing?: {
    mode?: string;
    lockedLaneCount?: number;
  };
  northStar?: {
    windowHours?: number;
    latencyP50Ms?: number | null;
    latencyP95Ms?: number | null;
    groupReplyRate?: number | null;
    mediaFirstPassRate?: number | null;
    modelFallbackRate?: number | null;
    samples?: {
      latency?: number;
      group?: number;
      media?: number;
      model?: number;
    };
  };
};

export type MediaCapabilityStatus = {
  status?: 'available' | 'degraded' | 'unverified' | string;
  reason?: string;
  probeHealthy?: boolean;
  successCount?: number;
  failureCount?: number;
  lastAttemptAt?: string;
};

export type Observability = {
  quality?: TaskQualityStats;
  groupParticipation?: {
    attempts: number;
    replies: number;
    ignored: number;
    errors: number;
    avgDurationMs: number;
    failuresByCode: Record<string, number>;
    lastAttemptAt?: string;
  };
  media?: {
    image?: MediaCapabilityStatus;
    video?: MediaCapabilityStatus;
  };
  retrieval?: {
    enabled?: boolean;
    documentCount?: number;
    chunkCount?: number;
    embeddingCount?: number;
    queryCount24h?: number;
    embeddingQueryCount24h?: number;
    fallbackCount24h?: number;
    lastQueryAt?: string;
  };
  memory?: {
    storedCount?: number;
    accessedCount?: number;
    recallCount24h?: number;
    lastWriteAt?: string;
    lastAccessAt?: string;
    lastRecallAt?: string;
  };
};

export type ObservabilityLatencyPoint = {
  hour: string;
  avgLatencyMs: number;
  successRate: number;
  samples: number;
};

export type ObservabilityDailyUsage = {
  unpricedCalls?: number;
  date: string;
  calls: number;
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  estimatedCost: number;
};

export type ObservabilityUpstreamAlert = {
  endpointId: string;
  model: string;
  code: string;
  summary: string;
  rawMessage: string;
  checkedAt: string;
};

export type ObservabilityTrends = {
  generatedAt: string;
  latencySeries: ObservabilityLatencyPoint[];
  dailyUsage: ObservabilityDailyUsage[];
  usageTotals: ObservabilityDailyUsage;
  alerts: ObservabilityUpstreamAlert[];
};

export type TaskQualityStats = {
  windowHours: number;
  generatedRuns: number;
  deliveredRuns: number;
  qualityOperations: number;
  passed: number;
  failed: number;
  unverified: number;
  generationRounds: number;
  accepted: number;
  corrections: number;
  redos: number;
  rejected: number;
  adminFeedback: number;
  sampleLimited: boolean;
};

export type MediaQualityReport = {
  mediaType: string;
  operationId: string;
  status: string;
  selectedAttempt: number;
  selectionReason?: string;
  attempts: Array<{
    attempt: number;
    generationStatus: string;
    artifactNames: string[];
    assessment: {
      status: string;
      reason?: string;
      identityIssues: string[];
      constraintIssues: string[];
      qualityIssues: string[];
    };
    providerCostKnown: boolean;
  }>;
};

export type TaskDetail = {
  runId: string;
  steps: Array<{ id: string; kind: string; name: string; status: string; attempts: number; errorCode?: string }>;
  artifacts: Array<{ id?: number; kind: string; name: string; mimeType: string; contentUrl?: string }>;
  optimization: {
    intent?: JsonMap;
    visualPlans: JsonMap[];
    mediaQuality: MediaQualityReport[];
    feedback: Array<{ eventId: string; kind: string; source: string; createdAt: string }>;
  };
};

export type RuntimeConfig = {
  activePersonaId?: string;
  learningEnabled?: boolean;
};

export type InstallationCheck = {
  id: string;
  label: string;
  configured: boolean;
  required: boolean;
  source?: string;
  detail?: string;
};

export type InstallationStatus = {
  lifecycle: 'active' | 'setup_required' | string;
  ready: boolean;
  configuredCount: number;
  requiredCount: number;
  checks: InstallationCheck[];
  checkedAt?: string;
};

export type StableUpdate = {
  currentVersion: string;
  latestVersion?: string;
  releaseTag?: string;
  updateAvailable: boolean;
  upgradeReady?: boolean;
  repository: string;
  releaseUrl?: string;
  publishedAt?: string;
  releaseNotes?: string;
  assetName?: string;
  assetUrl?: string;
  assetDigest?: string;
  assetSize?: number;
  checkedAt?: string;
};

export type UpdateStatus = {
  agentConfigured: boolean;
  agentReady: boolean;
  state: 'unavailable' | 'idle' | 'pending' | 'running' | 'succeeded' | 'failed' | string;
  requestId?: string;
  targetVersion?: string;
  message?: string;
  requestedAt?: string;
  startedAt?: string;
  finishedAt?: string;
  heartbeatAt?: string;
};

export type Persona = {
  id: string;
  name?: string;
  description?: string;
  personality?: string;
  firstMessage?: string;
  systemPrompt?: string;
  visualDescription?: string;
  avatarDataUri?: string;
  foregroundActive?: boolean;
  lifecycleTier?: 'primary' | 'promoted' | 'session' | 'archived' | string;
  invitedBy?: string;
  invitedSessionId?: string;
  preferredEngine?: string;
  sourceKind?: 'local' | 'subscription' | 'native_bot' | string;
  sourceFormat?: string;
  entityKind?: 'role' | 'agent' | 'bot' | string;
  memoryScope?: 'all' | 'project' | 'isolated' | string;
  permissionLevel?: 'readonly' | 'approve' | 'project_write' | string;
  homesteadResident?: boolean;
};

export type AgentInstance = {
  id: string;
  displayName?: string;
  personaId?: string;
  policyTemplateId?: string;
  memoryNamespace?: string;
  enabled?: boolean;
  updatedAt?: string;
};

export type PersonaVisualReference = {
  id: string;
  personaId?: string;
  libraryId?: string;
  mediaType?: 'image' | 'video' | string;
  mimeType?: string;
  originalName?: string;
  byteSize?: number;
  category?: string;
  label?: string;
  promptNotes?: string;
  isPrimary?: boolean;
  enabled?: boolean;
  sortOrder?: number;
  contentUrl?: string;
  createdAt?: string;
  updatedAt?: string;
};

export type AppearanceLibrary = {
  id: string;
  namespace?: string;
  name?: string;
  description?: string;
  visualDescription?: string;
  facialAnchor?: string;
  dailyMotifAnchor?: string;
  videoMotionAnchor?: string;
  outfitLength?: 'auto' | 'short' | 'long';
  sourcePersonaId?: string;
  enabled?: boolean;
  referenceCount?: number;
  personaCount?: number;
  previewUrl?: string;
  createdAt?: string;
  updatedAt?: string;
};

export type DashboardData = {
  overview: Overview;
  observability: Observability;
  config: RuntimeConfig;
  installation: InstallationStatus;
  personas: {
    items?: Persona[];
  };
  agentInstances: {
    items?: AgentInstance[];
  };
};

export type JsonMap = Record<string, unknown>;
export type ModuleData = Record<string, unknown>;

export class ApiError extends Error {
  readonly authRequired: boolean;
  readonly status: number;

  constructor(message: string, authRequired = false, status = 0) {
    super(message);
    this.name = 'ApiError';
    this.authRequired = authRequired;
    this.status = status;
  }
}

export type CloudConnectionConfig = {
  serverUrl: string;
  token: string;
  mediaToken?: string;
};

const CLOUD_CONN_STORAGE_KEY = 'nisoo:cloud-connection:v1';

export function isNativeCapacitorApp(): boolean {
  if (typeof window === 'undefined') return false;
  const w = window as unknown as { Capacitor?: { isNativePlatform?: () => boolean } };
  if (typeof w.Capacitor?.isNativePlatform === 'function') {
    return w.Capacitor.isNativePlatform();
  }
  return window.location.protocol === 'capacitor:' || window.location.protocol === 'ionic:';
}

export function isLoopbackServerUrl(raw: string): boolean {
  try {
    const u = new URL(raw);
    return u.protocol === 'http:' && (u.hostname === '127.0.0.1' || u.hostname === 'localhost') && Boolean(u.port);
  } catch {
    return false;
  }
}

function validateCloudServer(server: string) {
  if (!isNativeCapacitorApp()) return;
  if (isLoopbackServerUrl(server)) return;
  let url: URL | undefined;
  try { url = new URL(server); } catch { /* Show a single actionable validation message below. */ }
  if (!/^https:\/\//i.test(server) || /[\s\\?#]/.test(server) || !url || url.protocol !== 'https:' || url.username || url.password || url.search || url.hash || url.origin === window.location.origin) {
    throw new ApiError('请填写 Nisoo 服务的 HTTPS 地址，例如 https://nisoo.example.com');
  }
}

type CapacitorLocalCorePlugin = {
  startLocalCore?: () => Promise<{ ready?: boolean; serverUrl?: string; token?: string; version?: string; error?: string }>;
  getLocalCoreStatus?: () => Promise<{ ready?: boolean; serverUrl?: string; token?: string; version?: string }>;
};

let androidLocalCoreBootPromise: Promise<boolean> | null = null;

/**
 * 在 Android 原生壳中自动拉起内置的纯 Go 本地独立大脑核心（127.0.0.1:<随机端口>），
 * 让手机即使断网/无云端/电脑关机也能 100% 本地独立运行，有网时通过 /api/v1/brain-sync 无感合流。
 */
export async function ensureAndroidStandaloneCore(): Promise<boolean> {
  if (!isNativeCapacitorApp() || typeof window === 'undefined') return false;
  const existing = getCloudConnectionConfig();
  // Respect an explicitly configured remote HTTPS server unless it's already pointing to loopback
  if (existing.serverUrl && !isLoopbackServerUrl(existing.serverUrl) && existing.token) {
    return false;
  }
  const w = window as unknown as { Capacitor?: { Plugins?: { NisooLocalCore?: CapacitorLocalCorePlugin } } };
  const plugin = w.Capacitor?.Plugins?.NisooLocalCore;
  if (!plugin?.startLocalCore) return false;
  if (!androidLocalCoreBootPromise) {
    androidLocalCoreBootPromise = plugin
      .startLocalCore()
      .then((res) => {
        if (res?.ready && res.serverUrl && res.token) {
          saveCloudConnectionConfig({ serverUrl: res.serverUrl, token: res.token });
          return true;
        }
        androidLocalCoreBootPromise = null;
        return false;
      })
      .catch(() => {
        androidLocalCoreBootPromise = null;
        return false;
      });
  }
  return androidLocalCoreBootPromise;
}

export function getCloudConnectionConfig(): CloudConnectionConfig {
  if (typeof window === 'undefined') return { serverUrl: '', token: '' };
  try {
    const raw = window.localStorage.getItem(CLOUD_CONN_STORAGE_KEY);
    if (!raw) return { serverUrl: '', token: '' };
    const parsed = JSON.parse(raw) as Partial<CloudConnectionConfig>;
    const serverUrl = String(parsed.serverUrl || '').trim().replace(/\/+$/, '');
    validateCloudServer(serverUrl);
    return {
      serverUrl,
      token: String(parsed.token || '').trim(),
      mediaToken: String(parsed.mediaToken || '').trim() || undefined,
    };
  } catch {
    return { serverUrl: '', token: '' };
  }
}

export function saveCloudConnectionConfig(cfg: CloudConnectionConfig): CloudConnectionConfig {
  const prev = getCloudConnectionConfig();
  const cleanServer = String(cfg.serverUrl || '').trim().replace(/\/+$/, '');
  if (cleanServer) validateCloudServer(cleanServer);
  const cleanTok = String(cfg.token || '').trim();
  const next: CloudConnectionConfig = {
    serverUrl: cleanServer,
    token: cleanTok,
    mediaToken:
      cfg.mediaToken !== undefined
        ? String(cfg.mediaToken || '').trim() || undefined
        : cleanServer === prev.serverUrl && cleanTok === prev.token
          ? prev.mediaToken
          : undefined,
  };
  if (typeof window !== 'undefined') {
    try {
      if (!next.serverUrl && !next.token) {
        window.localStorage.removeItem(CLOUD_CONN_STORAGE_KEY);
      } else {
        window.localStorage.setItem(CLOUD_CONN_STORAGE_KEY, JSON.stringify(next));
      }
    } catch {
      throw new ApiError('无法保存连接，请检查本机存储空间或权限。');
    }
  }
  return next;
}

export function resolveApiUrl(path: string): string {
  if (!path || /^https?:\/\//i.test(path)) return path;
  const cfg = getCloudConnectionConfig();
  if (cfg.serverUrl) {
    return `${cfg.serverUrl}${path.startsWith('/') ? path : `/${path}`}`;
  }
  return path;
}

/**
 * 统一处理 <img / <video / <audio> 标签的媒体资源地址：
 * - 本地内置静态资源（/avatars/*、/assets/*、data:、blob:）保持原样，不误发往已关闭静态页的无头云端；
 * - 云端 API 媒体流（/api/v1/companion/media/*、/api/v1/companion/avatar-files/* 等）在跨端直连云端时自动补齐 serverUrl 与只读媒体令牌 ?mt=...
 */
export function resolveMediaUrl(rawUrl: string): string {
  if (!rawUrl) return rawUrl;
  if (/^(data:|blob:|https?:\/\/)/i.test(rawUrl)) return rawUrl;
  if (!rawUrl.startsWith('/api/v1/')) return rawUrl;
  const cfg = getCloudConnectionConfig();
  if (!cfg.serverUrl) return rawUrl;
  let full = `${cfg.serverUrl}${rawUrl}`;
  if (cfg.mediaToken && !/[?&]mt=/.test(full)) {
    full += `${full.includes('?') ? '&' : '?'}mt=${encodeURIComponent(cfg.mediaToken)}`;
  }
  return full;
}

export function buildClientAuthHeaders(extra?: HeadersInit): Record<string, string> {
  const merged: Record<string, string> = {};
  if (extra) {
    if (extra instanceof Headers) {
      extra.forEach((v, k) => {
        merged[k] = v;
      });
    } else if (Array.isArray(extra)) {
      for (const [k, v] of extra) merged[k] = v;
    } else {
      Object.assign(merged, extra);
    }
  }
  const cfg = getCloudConnectionConfig();
  if (cfg.token && !merged['X-Nisoo-Admin-Token'] && !merged['x-nisoo-admin-token']) {
    merged['X-Nisoo-Admin-Token'] = cfg.token;
  }
  return merged;
}

/**
 * 为 Android 原生客户端 / 远端云端模式拉取带鉴权头的音频 Blob URL，
 * 避免 <audio> 标签跨源无法附带 X-Nisoo-Admin-Token 导致 401/404 无法出声。
 * 同源桌面端与本地模式下直接返回原路径，零额外开销。
 */
export async function fetchAuthenticatedAudioUrl(audioUrl: string): Promise<{ url: string; revoke: () => void }> {
  const cfg = getCloudConnectionConfig();
  if (!cfg.serverUrl && !cfg.token) {
    return { url: audioUrl, revoke: () => {} };
  }
  const resolved = resolveApiUrl(audioUrl);
  const resp = await fetch(resolved, {
    headers: buildClientAuthHeaders(),
  });
  if (!resp.ok) {
    throw new Error(`音频拉取失败 (HTTP ${resp.status})`);
  }
  const blob = await resp.blob();
  const objUrl = URL.createObjectURL(blob);
  return {
    url: objUrl,
    revoke: () => {
      try {
        URL.revokeObjectURL(objUrl);
      } catch {
        // ignore
      }
    },
  };
}

const inflightGets = new Map<string, Promise<unknown>>();

function headersToRecord(extra?: HeadersInit): Record<string, string> {
  const out: Record<string, string> = {};
  if (!extra) return out;
  if (extra instanceof Headers) {
    extra.forEach((v, k) => {
      out[k] = v;
    });
  } else if (Array.isArray(extra)) {
    for (const [k, v] of extra) out[k] = v;
  } else {
    Object.assign(out, extra);
  }
  return out;
}

function createAbortError(): Error {
  try {
    return new DOMException('Aborted', 'AbortError');
  } catch {
    const err = new Error('Aborted');
    err.name = 'AbortError';
    return err;
  }
}

function isAbortError(cause: unknown): boolean {
  return cause instanceof Error && cause.name === 'AbortError';
}

function waitWithSignal<T>(promise: Promise<T>, signal?: AbortSignal | null): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(createAbortError());
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(createAbortError());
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

export async function apiRequest<T>(path: string, options?: RequestInit): Promise<T> {
  const method = (options?.method || 'GET').toUpperCase();
  const isFormData = typeof FormData !== 'undefined' && options?.body instanceof FormData;
  const resolvedUrl = resolveApiUrl(path);
  const headers = buildClientAuthHeaders({
    accept: 'application/json',
    ...(options?.body && !isFormData ? { 'content-type': 'application/json' } : {}),
    ...headersToRecord(options?.headers),
  });

  const execute = async (): Promise<T> => {
    const response = await fetch(resolvedUrl, {
      ...options,
      headers,
    }).catch((cause: unknown) => {
      if (isAbortError(cause)) throw cause;
      throw new ApiError('无法连接服务器，请检查网络或云端地址配置后重试。');
    });
    if (response.status === 204) return undefined as T;
    const payload = (await response.json().catch(() => null)) as ApiEnvelope<T> | null;
    if (!response.ok) {
      const detail = payload?.error?.message || payload?.error?.code || '';
      const message = response.status === 401 ? '登录已失效，请重新登录后再保存。'
        : response.status === 403 ? '当前登录没有执行这项操作的权限。'
          : response.status >= 500 ? `服务暂时无法处理请求，请稍后重试。${detail ? `（${detail}）` : ''}`
            : detail || `请求失败（HTTP ${response.status}）`;
      throw new ApiError(message, response.status === 401, response.status);
    }
    if (!payload || typeof payload !== 'object' || !Object.hasOwn(payload, 'data')) {
      throw new ApiError('服务器返回的内容不完整，请刷新或重试。', false, response.status);
    }
    return payload.data as T;
  };

  // Pure inflight GET deduplication (zero TTL cache).
  // Preserves primary caller's options.signal verbatim and never deduplicates /auth/session.
  const canDedup = method === 'GET' && !options?.body && !path.startsWith('/auth/session');
  if (!canDedup) {
    return execute();
  }

  const tokenKey = headers['X-Nisoo-Admin-Token'] || headers['x-nisoo-admin-token'] || '';
  const dedupKey = `${resolvedUrl}|${tokenKey}|${headers.accept || ''}`;
  const existing = inflightGets.get(dedupKey) as Promise<T> | undefined;
  if (existing) {
    try {
      return await waitWithSignal(existing, options?.signal);
    } catch (cause) {
      // If the primary caller aborted the shared fetch while our signal is still alive, retry once directly.
      if (isAbortError(cause) && !options?.signal?.aborted) {
        return execute();
      }
      throw cause;
    }
  }

  const reqPromise = execute();
  inflightGets.set(dedupKey, reqPromise);
  void reqPromise.then(
    () => {
      if (inflightGets.get(dedupKey) === reqPromise) inflightGets.delete(dedupKey);
    },
    () => {
      if (inflightGets.get(dedupKey) === reqPromise) inflightGets.delete(dedupKey);
    },
  );
  return reqPromise;
}

export function collectionItems<T = JsonMap>(value: unknown): T[] {
  if (Array.isArray(value)) return value as T[];
  if (value && typeof value === 'object') {
    const items = (value as { items?: unknown }).items;
    if (Array.isArray(items)) return items as T[];
  }
  return [];
}

export async function apiCollection<T = JsonMap>(path: string, signal?: AbortSignal): Promise<{ items: T[]; total: number }> {
  const url = new URL(path, 'http://localhost');
  url.searchParams.set('limit', '100');
  let offset = 0;
  const items: T[] = [];
  for (;;) {
    url.searchParams.set('offset', String(offset));
    const page = await apiRequest<unknown>(url.pathname + url.search, { signal });
    const batch = collectionItems<T>(page);
    const total = page && !Array.isArray(page) && typeof page === 'object' ? Number((page as JsonMap).total) : NaN;
    items.push(...batch);
    const hasMore = page && !Array.isArray(page) && typeof page === 'object' && (page as JsonMap).hasMore === true;
    if (Number.isFinite(total) ? items.length >= total : !hasMore) return { items, total: Number.isFinite(total) ? total : items.length };
    if (!batch.length || items.length >= 10000) throw new ApiError('记录数量过多或分页数据发生变化，请缩小筛选范围后重试。');
    offset += batch.length;
  }
}

export async function readSettingsRecord(path: string, source: JsonMap = {}): Promise<JsonMap> {
  const route = path.split('?')[0];
  const id = decodeURIComponent(route.split('/').pop() || '');
  let items: JsonMap[] | undefined;
  if (route.startsWith('/api/v1/persona-bindings/')) items = collectionItems(await apiRequest('/api/v1/persona-bindings'));
  if (route.startsWith('/api/v1/provider-connections/')) items = (await apiCollection('/api/v1/provider-connections')).items;
  if (route.startsWith('/api/v1/memories/')) {
    const params = new URLSearchParams({personaId:String(source.personaId||''),scopeKind:String(source.scopeKind||''),scopeReference:String(source.scopeReference||'')});
    return apiRequest<JsonMap>(`${route}?${params}`);
  }
  if (route.startsWith('/api/v1/relationships/')) {
    const collection = route.slice(0, route.lastIndexOf('/'));
    items = (await apiCollection(`${collection}?personaId=${encodeURIComponent(String(source.personaId || ''))}`)).items;
  }
  if (route === '/api/v1/routing/lanes') {
    items = collectionItems(await apiRequest(route));
    const record = items.find((item) => item.lane === source.lane);
    if (!record) throw new ApiError('这个模型分工已不存在，请刷新列表。');
    return record;
  }
  if (items) {
    const record = items.find((item) => item.id === id);
    if (!record) throw new ApiError('这条记录已不存在，请刷新列表。');
    return record;
  }
  return apiRequest<JsonMap>(path);
}

// Check a candidate in isolation. No existing token, cookie or media grant may follow it.
export async function verifyCloudConnection(cfg: CloudConnectionConfig): Promise<CloudConnectionConfig> {
  const serverUrl = cfg.serverUrl.trim().replace(/\/+$/, '');
  const token = cfg.token.trim();
  validateCloudServer(serverUrl);
  if (!serverUrl || !token) throw new ApiError('请填写服务地址与管理员密钥。');
  const response = await fetch(`${serverUrl}/auth/session`, {
    headers: { accept: 'application/json', 'X-Nisoo-Admin-Token': token },
    credentials: 'omit', redirect: 'error', cache: 'no-store', signal: AbortSignal.timeout(15000),
  }).catch(() => { throw new ApiError('无法连接 Nisoo，请检查服务地址、证书或网络。'); });
  const payload = await response.json().catch(() => null);
  if (response.status === 401 || response.status === 403 || payload?.data?.authenticated === false) {
    throw new ApiError('管理员密钥校验未通过，请重新核对。');
  }
  if (!response.ok || payload?.data?.authenticated !== true) {
    throw new ApiError('未收到有效的 Nisoo 登录响应，请检查服务地址。');
  }
  return { serverUrl, token, mediaToken: typeof payload.data.mediaToken === 'string' ? payload.data.mediaToken : '' };
}

export async function connectCloud(cfg: CloudConnectionConfig) {
  return saveCloudConnectionConfig(await verifyCloudConnection(cfg));
}

export async function getSession() {
  // The native shell serves bundled assets only until a Core endpoint is bound.
  const source = getCloudConnectionConfig();
  if (isNativeCapacitorApp() && (!source.serverUrl || !source.token)) return false;
  try {
    const session = await apiRequest<{ authenticated?: boolean; mediaToken?: string }>('/auth/session',
      source.serverUrl ? { redirect: 'error', cache: 'no-store', signal: AbortSignal.timeout(15000) } : undefined);
    if (session?.authenticated && session.mediaToken) {
      const cur = getCloudConnectionConfig();
      if (cur.serverUrl && cur.serverUrl === source.serverUrl && cur.token === source.token && cur.mediaToken !== session.mediaToken) {
        saveCloudConnectionConfig({ ...cur, mediaToken: session.mediaToken });
      }
    }
    return session?.authenticated === true;
  } catch (error) {
    if (error instanceof ApiError && (error.status === 401 || error.status === 403)) return false;
    throw error;
  }
}

export function login(credentials: { token?: string; username?: string; password?: string }) {
  return apiRequest<{ authenticated: boolean }>('/auth/login', {
    method: 'POST',
    body: JSON.stringify(credentials),
  });
}

export async function logout() {
  const { serverUrl, token } = getCloudConnectionConfig();
  if (serverUrl && token) {
    saveCloudConnectionConfig({ serverUrl, token: '', mediaToken: '' });
    return { loggedOut: true };
  }
  return apiRequest<{ loggedOut: boolean }>('/auth/logout', { method: 'POST' });
}

export async function loadDashboard(signal?: AbortSignal): Promise<DashboardData> {
  const reqOpts = signal ? { signal } : undefined;
  const [overview, observability, config, installation, personas, agentInstances] = await Promise.all([
    apiRequest<Overview>('/api/v1/overview', reqOpts),
    apiRequest<Observability>('/api/v1/observability', reqOpts),
    apiRequest<RuntimeConfig>('/api/v1/runtime/config', reqOpts),
    apiRequest<InstallationStatus>('/api/v1/installation/status', reqOpts),
    apiCollection<Persona>('/api/v1/personas?namespace=default', signal),
    apiRequest<{ items?: AgentInstance[] }>('/api/v1/agent-instances', reqOpts),
  ]);
  return { overview, observability, config, installation, personas, agentInstances };
}

export function retryTask(id: string) {
  return apiRequest<{ runId: string; state: string }>(`/api/v1/tasks/${encodeURIComponent(id)}/retry`, { method: 'POST' });
}

async function loadEntries(entries: Array<[string, string]>, signal?: AbortSignal): Promise<ModuleData> {
  const reqOpts = signal ? { signal } : undefined;
  const values = await Promise.all(
    entries.map(([, path]) => (path.includes('limit=100') ? apiCollection(path, signal) : apiRequest<unknown>(path, reqOpts))),
  );
  return Object.fromEntries(entries.map(([key], index) => [key, values[index]]));
}

export async function loadModuleData(view: string, preferredPersonaId?: string, signal?: AbortSignal): Promise<ModuleData> {
  const reqOpts = signal ? { signal } : undefined;
  switch (view) {
    case 'operations':
      return loadEntries([
        ['runs', '/api/v1/runs'],
        ['runStats', '/api/v1/runs/stats?hours=24'],
        ['observability', '/api/v1/observability'],
        ['usageStats', '/api/v1/usage/stats?hours=24'],
        ['audit', '/api/v1/audit?limit=100'],
      ], signal);
    case 'runtime':
      return loadEntries([
        ['platforms', '/api/v1/platforms'],
        ['platformRuntime', '/api/v1/platforms/runtime-status'],
        ['platformCatalog', '/api/v1/platforms/catalog'],
        ['agentInstances', '/api/v1/agent-instances'],
        ['agentPolicyTemplates', '/api/v1/agent-policy-templates'],
        ['agentInstanceRoutes', '/api/v1/agent-instance-routes'],
        ['agentInstanceCapabilities', '/api/v1/agent-instance-capabilities'],
        ['personas', '/api/v1/personas?namespace=default&limit=100'],
        ['integrations', '/api/v1/integrations'],
        ['groupSlang', '/api/v1/group-slang'],
        ['theaterPolicy', '/api/v1/companion/theater/policy'],
      ], signal);
    case 'media': {
      const [base, visualHistory] = await Promise.all([
        loadEntries([
          ['integrations', '/api/v1/integrations'],
          ['mediaQuotas', '/api/v1/runtime/media-quotas'],
          ['voices', '/api/v1/voice/voices'],
          ['personas', '/api/v1/personas?namespace=default&limit=100'],
          ['models', '/api/v1/model-endpoints'],
          ['providerConnections', '/api/v1/provider-connections'],
        ], signal),
        apiRequest<unknown>('/api/v1/observability/visual-history?limit=40', reqOpts).catch(() => ({ items: [] })),
      ]);
      return { ...base, visualHistory };
    }
    case 'roles': {
      // Launch all persona-independent endpoints immediately alongside personas to cut 1 full RTT.
      const independentPromise = Promise.all([
        apiRequest<unknown>('/api/v1/persona-bindings', reqOpts),
        apiRequest<unknown>('/api/v1/personas/runtime-profiles', reqOpts),
        apiRequest<unknown>('/api/v1/appearance-libraries?namespace=default', reqOpts),
        apiRequest<unknown>('/api/v1/visual-scenes?namespace=default', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/runtime/style-presets', reqOpts),
        apiRequest<unknown>('/api/v1/worldbooks?namespace=default', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/personas/readiness?namespace=default', reqOpts).catch(() => ({ items: [], byId: {} })),
        apiRequest<unknown>('/api/v1/voice/voices', reqOpts).catch(() => ({})),
        apiRequest<unknown>('/api/v1/integrations', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/provider-connections', reqOpts).catch(() => ({ items: [] })),
      ]);
      const personas = await apiCollection<Persona>('/api/v1/personas?namespace=default', signal);
      const personaId = preferredPersonaId || personas.items?.[0]?.id || '';
      const [
        [
          personaBindings,
          personaProfiles,
          appearanceLibraries,
          visualScenes,
          stylePresets,
          sharedWorldbooks,
          personaReadiness,
          voiceCatalog,
          integrations,
          providerConnections,
        ],
        traits,
        samples,
        worldbook,
        appearanceBindings,
      ] = await Promise.all([
        independentPromise,
        personaId ? apiCollection(`/api/v1/personas/${encodeURIComponent(personaId)}/traits?namespace=default`, signal) : { items: [] },
        personaId ? apiCollection(`/api/v1/personas/${encodeURIComponent(personaId)}/samples?namespace=default`, signal) : { items: [] },
        personaId ? apiCollection(`/api/v1/personas/${encodeURIComponent(personaId)}/worldbook?namespace=default`, signal) : { items: [] },
        Promise.all((personas.items || []).map(async (persona) => [
          persona.id,
          await apiRequest<{ libraryId?: string }>(`/api/v1/personas/${encodeURIComponent(persona.id)}/appearance-library?namespace=default`, reqOpts),
        ] as const)),
      ]);
      const appearanceAssignments = Object.fromEntries(appearanceBindings.map(([id, binding]) => [id, binding.libraryId || '']));
      const selectedAppearanceLibraryId = appearanceAssignments[personaId] || '';
      const visualReferences = selectedAppearanceLibraryId
        ? await apiRequest<{ items?: PersonaVisualReference[] }>(`/api/v1/appearance-libraries/${encodeURIComponent(selectedAppearanceLibraryId)}/references?namespace=default`, reqOpts)
        : { items: [] };
      return {
        personas,
        personaBindings,
        personaProfiles,
        appearanceLibraries,
        visualScenes,
        visualReferences,
        selectedAppearanceLibraryId,
        stylePresets,
        traits,
        samples,
        worldbook,
        sharedWorldbooks,
        personaReadiness,
        voiceCatalog,
        voices: voiceCatalog,
        integrations,
        providerConnections,
        appearanceAssignments,
        selectedPersonaId: personaId,
      };
    }
    case 'assets': {
      const [personas, stickers, presetPhotos, presetVideos, presetSongs, integrations, mediaQuotas, visualHistory] = await Promise.all([
        apiCollection<Persona>('/api/v1/personas?namespace=default', signal),
        apiRequest<unknown>('/api/v1/stickers', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/preset-photos', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/preset-videos', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/preset-songs', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/integrations', reqOpts).catch(() => ({ items: [] })),
        apiRequest<unknown>('/api/v1/runtime/media-quotas', reqOpts).catch(() => ({})),
        apiRequest<unknown>('/api/v1/observability/visual-history?limit=40', reqOpts).catch(() => ({ items: [] })),
      ]);
      return { personas, stickers, presetPhotos, presetVideos, presetSongs, integrations, mediaQuotas, visualHistory };
    }
    case 'memories': {
      const integrationsPromise = apiRequest<unknown>('/api/v1/integrations', reqOpts);
      const personas = await apiCollection<Persona>('/api/v1/personas?namespace=default', signal);
      const personaId = preferredPersonaId || personas.items?.[0]?.id || '';
      const [memories, relationships, integrations] = await Promise.all([
        personaId ? apiCollection(`/api/v1/memories?personaId=${encodeURIComponent(personaId)}`, signal) : { items: [] },
        personaId ? apiCollection(`/api/v1/relationships?personaId=${encodeURIComponent(personaId)}`, signal) : { items: [] },
        integrationsPromise,
      ]);
      return { personas, memories, relationships, integrations, selectedPersonaId: personaId };
    }
    case 'models': {
      const [base, localEngines] = await Promise.all([
        loadEntries([
          ['models', '/api/v1/model-endpoints'],
          ['providerConnections', '/api/v1/provider-connections'],
          ['providerDrivers', '/api/v1/provider-drivers'],
          ['health', '/api/v1/model-health'],
          ['lanes', '/api/v1/routing/lanes'],
          ['control', '/api/v1/routing/control'],
          ['integrations', '/api/v1/integrations'],
          ['credentials', '/api/v1/credentials'],
        ], signal),
        apiRequest<unknown>('/api/v1/system/local-engines', reqOpts).catch(() => ({ engines: [], summary: {} })),
      ]);
      return { ...base, localEngines };
    }
    case 'tools':
      return loadEntries([
        ['skills', '/api/v1/skills'],
        ['tools', '/api/v1/tools'],
        ['mcp', '/api/v1/mcp/servers'],
        ['mcpPresets', '/api/v1/mcp/presets'],
        ['documents', '/api/v1/knowledge/documents?namespace=default&limit=100'],
        ['candidates', '/api/v1/runtime/knowledge-candidates?limit=100'],
        ['integrations', '/api/v1/integrations'],
        ['config', '/api/v1/runtime/config'],
      ], signal);
    case 'security':
      return loadEntries([
        ['integrations', '/api/v1/integrations'],
        ['config', '/api/v1/runtime/config'],
        ['directives', '/api/v1/runtime/directives?limit=100'],
      ], signal);
    case 'system': {
      const [base, proSyncStatus, localEngines, overview] = await Promise.all([
        loadEntries([
          ['credentials', '/api/v1/credentials'],
          ['serviceTokens', '/api/v1/system/service-tokens'],
          ['integrations', '/api/v1/integrations'],
          ['config', '/api/v1/runtime/config'],
          ['configLayers', '/api/v1/config/layers'],
          ['installation', '/api/v1/installation/status'],
          ['updateStatus', '/api/v1/update/status'],
        ], signal),
        apiRequest<unknown>('/api/v1/pro-sync/status', reqOpts).catch(() => ({})),
        apiRequest<unknown>('/api/v1/system/local-engines', reqOpts).catch(() => ({ engines: [], summary: {} })),
        apiRequest<unknown>('/api/v1/overview', reqOpts).catch(() => ({})),
      ]);
      return { ...base, proSyncStatus, localEngines, overview };
    }
    default:
      return {};
  }
}
