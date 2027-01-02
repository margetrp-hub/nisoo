import { normalizeForgivingInput } from '@ai-design-system/effects';
import { UiStepper, UiTabs } from '@ai-design-system/react';
import { UiCraftCard } from '@ai-design-system/react/core';
import {
  ArrowLeft,
  CheckCircle2,
  Cloud,
  Cpu,
  Eye,
  EyeOff,
  FileUp,
  KeyRound,
  LoaderCircle,
  Lock,
  Package,
  QrCode,
  RotateCcw,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Terminal,
  TriangleAlert,
  Wifi,
} from 'lucide-react';
import { useEffect, useRef, useState, type ChangeEvent, type DragEvent, type FormEvent, type KeyboardEvent } from 'react';
import {
  apiRequest,
  connectCloud,
  getCloudConnectionConfig,
  verifyCloudConnection,
} from '../lib/api';
import {
  isDesktopQueryOrRuntime,
  saveDesktopConnectionMode,
  testDesktopRemoteServer,
} from '../lib/desktopBridge';
import {
  connectMobileRelayE2E,
  parsePairingUri,
} from '../lib/mobileRelayClient';
import {
  DEFAULT_MAGPIE_API_BASE,
  DEFAULT_OLLAMA_API_BASE,
} from '../config/nisooConfig';
import { DesktopWindowControls } from './DesktopWindowControls';
import { NisooBrandMark } from './NisooBrandMark';
import { Button } from './ui';
import './first-launch-setup.css';

type LaunchView = 'choose' | 'local' | 'cloud' | 'import' | 'pair' | 'welcome';
type PresetId =
  | 'anthropic'
  | 'openai'
  | 'gemini'
  | 'xai'
  | 'deepseek'
  | 'openrouter'
  | 'dashscope'
  | 'zhipu'
  | 'volcengine'
  | 'moonshot'
  | 'siliconflow'
  | 'custom'
  | 'magpie'
  | 'ollama'
  | 'nisoo-local';
type ImportKind = 'pack' | 'ccv3';

type OnboardingGateway = {
  detected: boolean;
  preset: PresetId;
  label: string;
  apiBase: string;
  model?: string;
  modelCount: number;
  models?: string[];
  latencyMs?: number;
};

type OnboardingEnvKey = {
  preset: PresetId;
  label: string;
  envVar: string;
  model: string;
};

type OnboardingCliHand = {
  id: string;
  name: string;
  available: boolean;
  version?: string;
};

type OnboardingDiscovery = {
  local: boolean;
  gateways: OnboardingGateway[];
  envKeys: OnboardingEnvKey[];
  cliHands: OnboardingCliHand[];
};

type PresetSpec = {
  label: string;
  apiBase: string;
  model: string;
  models: string[];
  placeholder?: string;
  optionalKey?: boolean;
};

/** Ordered strictly by overall reasoning & flagship intelligence tier (high -> practical -> local). */
const LOCAL_PRESETS: Record<PresetId, PresetSpec> = {
  anthropic: {
    label: 'Claude',
    apiBase: 'https://api.anthropic.com/v1',
    model: 'claude-sonnet-4-6',
    models: ['claude-opus-4-6', 'claude-sonnet-4-6', 'claude-haiku-4-5'],
    placeholder: 'sk-ant-...',
  },
  openai: {
    label: 'OpenAI',
    apiBase: 'https://api.openai.com/v1',
    model: 'gpt-5.4',
    models: ['gpt-5.4', 'gpt-5.2', 'o3', 'gpt-4o-mini'],
    placeholder: 'sk-proj-...',
  },
  gemini: {
    label: 'Gemini',
    apiBase: 'https://generativelanguage.googleapis.com/v1beta',
    model: 'gemini-2.5-pro',
    models: ['gemini-2.5-pro', 'gemini-2.5-flash'],
    placeholder: 'AIza...',
  },
  xai: {
    label: 'Grok',
    apiBase: 'https://api.x.ai/v1',
    model: 'grok-4',
    models: ['grok-4', 'grok-3', 'grok-3-mini'],
    placeholder: 'xai-...',
  },
  deepseek: {
    label: 'DeepSeek',
    apiBase: 'https://api.deepseek.com/v1',
    model: 'deepseek-reasoner',
    models: ['deepseek-reasoner', 'deepseek-chat'],
    placeholder: 'sk-...',
  },
  openrouter: {
    label: 'OpenRouter',
    apiBase: 'https://openrouter.ai/api/v1',
    model: 'anthropic/claude-sonnet-4-6',
    models: ['anthropic/claude-sonnet-4-6', 'openai/gpt-5.4', 'google/gemini-2.5-pro'],
    placeholder: 'sk-or-...',
  },
  dashscope: {
    label: '通义千问',
    apiBase: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    model: 'qwen3-max',
    models: ['qwen3-max', 'qwen-plus', 'qwen-turbo'],
    placeholder: 'sk-...',
  },
  zhipu: {
    label: '智谱 GLM',
    apiBase: 'https://open.bigmodel.cn/api/paas/v4',
    model: 'glm-4.7',
    models: ['glm-4.7', 'glm-4.5-air'],
    placeholder: 'api-key...',
  },
  volcengine: {
    label: '豆包',
    apiBase: 'https://ark.cn-beijing.volces.com/api/v3',
    model: 'doubao-seed-1-6-thinking',
    models: ['doubao-seed-1-6-thinking', 'doubao-seed-1-6-flash-250615'],
  },
  moonshot: {
    label: 'Kimi',
    apiBase: 'https://api.moonshot.cn/v1',
    model: 'kimi-k2-0905-preview',
    models: ['kimi-k2-0905-preview', 'moonshot-v1-auto'],
  },
  siliconflow: {
    label: '硅基流动',
    apiBase: 'https://api.siliconflow.cn/v1',
    model: 'deepseek-ai/DeepSeek-R1',
    models: ['deepseek-ai/DeepSeek-R1', 'Qwen/Qwen2.5-72B-Instruct'],
  },
  custom: {
    label: '自定义 / 中转',
    apiBase: 'https://your-relay.example/v1',
    model: 'claude-sonnet-4-6',
    models: ['claude-sonnet-4-6', 'gpt-5.4', 'deepseek-chat'],
    placeholder: 'sk-...',
  },
  magpie: {
    label: 'Magpie',
    apiBase: DEFAULT_MAGPIE_API_BASE,
    model: 'auto',
    models: ['auto'],
    optionalKey: true,
  },
  ollama: {
    label: 'Ollama',
    apiBase: DEFAULT_OLLAMA_API_BASE,
    model: 'qwen2.5:7b',
    models: ['qwen2.5:7b', 'qwen3:8b'],
    optionalKey: true,
  },
  'nisoo-local': {
    label: 'Nisoo 离线',
    apiBase: DEFAULT_OLLAMA_API_BASE,
    model: 'nisoo-chat-4b',
    models: ['nisoo-chat-4b', 'nisoo-chat-14b'],
    optionalKey: true,
  },
};

const PRIMARY_PRESET_IDS: PresetId[] = [
  'anthropic',
  'openai',
  'gemini',
  'xai',
  'deepseek',
  'openrouter',
  'dashscope',
  'zhipu',
  'custom',
];

const EXTRA_PRESET_IDS: PresetId[] = ['volcengine', 'moonshot', 'siliconflow', 'magpie', 'ollama', 'nisoo-local'];

/** Auto-detects provider from pasted key prefix (Alma frQsGuess pattern). */
function guessPresetFromApiKey(rawKey: string): PresetId | null {
  const k = rawKey.trim();
  if (k.length < 10) return null;
  if (k.startsWith('sk-ant-')) return 'anthropic';
  if (k.startsWith('sk-or-')) return 'openrouter';
  if (k.startsWith('AIza')) return 'gemini';
  if (k.startsWith('xai-')) return 'xai';
  if (k.startsWith('sk-proj-') || k.startsWith('sk-svcacct-') || k.startsWith('sk-admin-')) return 'openai';
  if (/^sk-[0-9a-f]{32}$/i.test(k)) return 'deepseek';
  return null;
}

type PackValidationPreview = {
  sha256: string;
  valid?: boolean;
  summary?: {
    personas?: number;
    worldbook?: number;
    skills?: number;
  };
  conflicts?: Array<{ kind?: string; id?: string; reason?: string }>;
  secretFindings?: Array<{ path?: string; rule?: string }>;
  errors?: string[];
};

type CardPreview = {
  file: File;
  name: string;
  creator?: string;
  description?: string;
  worldbookCount: number;
  warnings: string[];
};

const cleanText = (raw: string) =>
  normalizeForgivingInput(raw, 'text')
    .replace(/[\u200B-\u200D\uFEFF]/g, '')
    .trim();

const cleanToken = (raw: string) => cleanText(raw).replace(/^Bearer\s+/i, '').trim();

type FirstLaunchSetupProps = {
  needsModelSetup?: boolean;
  mode?: 'page' | 'dialog';
  initialView?: LaunchView;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  onCompleted?: () => Promise<void> | void;
  onSkip?: () => void;
  onOpenChat?: () => void;
};

export function FirstLaunchSetupPage(props: FirstLaunchSetupProps) {
  if ((props.mode ?? 'page') === 'dialog' && !(props.open ?? true)) return null;
  return <FirstLaunchSetupContent {...props} />;
}

function FirstLaunchSetupContent({
  needsModelSetup = false,
  mode = 'page',
  initialView = 'local',
  onOpenChange,
  onCompleted,
  onSkip,
  onOpenChat,
}: FirstLaunchSetupProps) {
  const desktopRuntime = isDesktopQueryOrRuntime();
  const [view, setView] = useState<LaunchView>(
    initialView === 'cloud' || initialView === 'import' || initialView === 'pair' ? initialView : 'local',
  );

  const finishAndClose = async () => {
    await onCompleted?.();
    if (mode === 'dialog') {
      onOpenChange?.(false);
      onOpenChat?.();
    }
  };
  const handleDismiss = () => {
    onSkip?.();
    onOpenChange?.(false);
  };

  // Auto-discovery state
  const [discovery, setDiscovery] = useState<OnboardingDiscovery | null>(null);
  const [quickConnectingId, setQuickConnectingId] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    void apiRequest<OnboardingDiscovery>('/api/v1/system/onboarding-discover', {
      signal: controller.signal,
    })
      .then((res) => {
        if (!controller.signal.aborted && res) setDiscovery(res);
      })
      .catch(() => {});
    return () => controller.abort();
  }, []);

  // Primary key + URL + model state (defaults to top intelligence tier: Claude)
  const [preset, setPreset] = useState<PresetId>('anthropic');
  const [showMorePresets, setShowMorePresets] = useState(false);
  const [apiKey, setApiKey] = useState('');
  const [autoDetectedNote, setAutoDetectedNote] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [apiBase, setApiBase] = useState(LOCAL_PRESETS.anthropic.apiBase);
  const [model, setModel] = useState(LOCAL_PRESETS.anthropic.model);
  const [localTesting, setLocalTesting] = useState(false);
  const [localSaving, setLocalSaving] = useState(false);
  const [stewardName, setStewardName] = useState('');
  const [wikiDirInput, setWikiDirInput] = useState('');
  const [welcomeSaving, setWelcomeSaving] = useState(false);
  const [welcomeStatus, setWelcomeStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);
  const [localStatus, setLocalStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  // Cloud state
  const [cloudUrl, setCloudUrl] = useState(() => getCloudConnectionConfig().serverUrl);
  const [cloudToken, setCloudToken] = useState(() => getCloudConnectionConfig().token);
  const [showCloudToken, setShowCloudToken] = useState(false);
  const [cloudTesting, setCloudTesting] = useState(false);
  const [cloudSaving, setCloudSaving] = useState(false);
  const [cloudStatus, setCloudStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  // Mobile pair state
  const [pairUri, setPairUri] = useState('');
  const [pairConnecting, setPairConnecting] = useState(false);
  const [pairStatus, setPairStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  // Import state
  const [importKind, setImportKind] = useState<ImportKind>('pack');
  const [dragOver, setDragOver] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const [importStatus, setImportStatus] = useState<{ tone: 'ok' | 'err' | 'info'; text: string } | null>(null);
  const [packRaw, setPackRaw] = useState<Record<string, unknown> | null>(null);
  const [packFileName, setPackFileName] = useState('');
  const [packPreview, setPackPreview] = useState<PackValidationPreview | null>(null);
  const [packStrategy, setPackStrategy] = useState<'copy_as_new' | 'merge' | 'overwrite'>('merge');
  const [cardPreview, setCardPreview] = useState<CardPreview | null>(null);
  const [importedDone, setImportedDone] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const presetSpec = LOCAL_PRESETS[preset];
  const baseModified = apiBase.trim() !== presetSpec.apiBase;

  const selectPreset = (next: PresetId) => {
    setPreset(next);
    setApiBase(LOCAL_PRESETS[next].apiBase);
    setModel(LOCAL_PRESETS[next].model);
    setLocalStatus(null);
    setAutoDetectedNote('');
  };

  const handleApiKeyChange = (val: string) => {
    setApiKey(val);
    const guessed = guessPresetFromApiKey(cleanToken(val));
    if (guessed && guessed !== preset) {
      setPreset(guessed);
      if (!baseModified || preset === 'custom') {
        setApiBase(LOCAL_PRESETS[guessed].apiBase);
      }
      setModel(LOCAL_PRESETS[guessed].model);
      setAutoDetectedNote(`已识别为 ${LOCAL_PRESETS[guessed].label}`);
    }
  };

  const handleOneClickGateway = async (gw: OnboardingGateway) => {
    setQuickConnectingId(`gw:${gw.preset}`);
    setLocalStatus(null);
    try {
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: gw.preset,
          apiBase: gw.apiBase,
          model: gw.model || LOCAL_PRESETS[gw.preset]?.model || 'auto',
          replyStylePresetId: 'lively-natural',
        }),
      });
      await finishAndClose();
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '接入失败' });
    } finally {
      setQuickConnectingId('');
    }
  };

  const handleOneClickEnvKey = async (env: OnboardingEnvKey) => {
    setQuickConnectingId(`env:${env.envVar}`);
    setLocalStatus(null);
    try {
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: env.preset,
          useEnvKey: env.envVar,
          model: env.model || LOCAL_PRESETS[env.preset]?.model || '',
          replyStylePresetId: 'lively-natural',
        }),
      });
      await finishAndClose();
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '环境变量接入失败' });
    } finally {
      setQuickConnectingId('');
    }
  };

  const handleTestLocal = async () => {
    const cleanedBase = cleanText(apiBase);
    const cleanedKey = cleanToken(apiKey);
    const cleanedModel = cleanText(model);
    if (!presetSpec.optionalKey && !cleanedKey) {
      setLocalStatus({ tone: 'err', text: '请先填入 API Key' });
      return false;
    }
    setLocalTesting(true);
    setLocalStatus(null);
    try {
      const res = await apiRequest<{ ok: boolean; latencyMs?: number; message?: string }>('/api/v1/quick-setup/test', {
        method: 'POST',
        body: JSON.stringify({
          providerPreset: preset,
          apiBase: cleanedBase,
          apiKey: cleanedKey,
          model: cleanedModel,
        }),
      });
      setLocalStatus({
        tone: res.ok ? 'ok' : 'err',
        text: res.message || (res.ok ? `已连通 ${cleanedModel}（${res.latencyMs ?? 0}ms）` : '测试未通过'),
      });
      return Boolean(res.ok);
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '测通失败' });
      return false;
    } finally {
      setLocalTesting(false);
    }
  };

  const handleSubmitLocal = async (e: FormEvent) => {
    e.preventDefault();
    const cleanedBase = cleanText(apiBase);
    const cleanedKey = cleanToken(apiKey);
    const cleanedModel = cleanText(model);
    if (!presetSpec.optionalKey && !cleanedKey) {
      setLocalStatus({ tone: 'err', text: '请填入 API Key，或选择本机 Magpie / Ollama' });
      return;
    }
    setLocalSaving(true);
    setLocalStatus(null);
    try {
      const payload: Record<string, string> = {
        providerPreset: preset,
        apiBase: cleanedBase,
        model: cleanedModel,
        replyStylePresetId: 'lively-natural',
      };
      if (cleanedKey) payload.apiKey = cleanedKey;
      await apiRequest('/api/v1/quick-setup', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setApiKey('');
      setView('welcome');
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '连接失败，请核对地址与密钥' });
    } finally {
      setLocalSaving(false);
    }
  };

  const handleSaveWelcomeStep = async (e: FormEvent) => {
    e.preventDefault();
    setWelcomeSaving(true);
    setWelcomeStatus(null);
    try {
      const cleanName = stewardName.trim();
      if (cleanName) {
        await apiRequest('/api/v1/companion/partners/invite', {
          method: 'POST',
          body: JSON.stringify({
            name: cleanName,
            description: '长期懂我的专属主控伙伴，统筹日常协作与外部代理派活',
            scope: 'promoted',
            invitedBy: 'user',
          }),
        });
      }
      const cleanDir = wikiDirInput.trim();
      if (cleanDir) {
        await apiRequest('/api/v1/assets/wiki-mounts', {
          method: 'POST',
          body: JSON.stringify({ path: cleanDir, label: cleanDir.split(/[\\/]/).filter(Boolean).pop() || '我的知识库' }),
        });
      }
      await finishAndClose();
    } catch (cause) {
      setWelcomeStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '保存偏好失败，也可先跳过直接开始' });
    } finally {
      setWelcomeSaving(false);
    }
  };

  const handleFormKeyDown = (e: KeyboardEvent<HTMLFormElement>) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      void handleTestLocal();
    } else if (e.key === 'Escape' && mode === 'dialog') {
      e.preventDefault();
      handleDismiss();
    }
  };

  const handleTestCloud = async () => {
    const cleanUrl = cleanText(cloudUrl).replace(/\/+$/, '');
    const cleanedToken = cleanToken(cloudToken);
    if (!cleanUrl) {
      setCloudStatus({ tone: 'err', text: '请填写云端服务地址' });
      return;
    }
    setCloudTesting(true);
    setCloudStatus(null);
    try {
      if (desktopRuntime) {
        const res = await testDesktopRemoteServer(cleanUrl, cleanedToken);
        if (res.ok) {
          const ver = res.version ? ` v${res.version}` : '';
          const lat = typeof res.latencyMs === 'number' ? ` · ${res.latencyMs}ms` : '';
          const authNote = res.authRequired && !res.authVerified ? '（请核对密钥）' : ' · 鉴权通过';
          setCloudStatus({
            tone: res.authRequired && !res.authVerified ? 'err' : 'ok',
            text: `已连通云端${ver}${lat}${authNote}`,
          });
        } else {
          setCloudStatus({ tone: 'err', text: res.message || '无法连接该云端地址' });
        }
      } else {
        const t0 = performance.now();
        await verifyCloudConnection({ serverUrl: cleanUrl, token: cleanedToken });
        const latency = Math.round(performance.now() - t0);
        setCloudStatus({ tone: 'ok', text: `已连通（${latency}ms）` });
      }
    } catch (cause) {
      setCloudStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '测通失败' });
    } finally {
      setCloudTesting(false);
    }
  };

  const handleSubmitCloud = async (e: FormEvent) => {
    e.preventDefault();
    const cleanUrl = cleanText(cloudUrl).replace(/\/+$/, '');
    const cleanedToken = cleanToken(cloudToken);
    if (!cleanUrl) {
      setCloudStatus({ tone: 'err', text: '请填写云端服务地址' });
      return;
    }
    setCloudSaving(true);
    setCloudStatus(null);
    try {
      if (desktopRuntime) {
        const info = await saveDesktopConnectionMode('remote', cleanUrl, cleanedToken, false);
        if (info.remoteLastError && !info.remoteConnected) {
          setCloudStatus({ tone: 'err', text: info.remoteLastError });
          return;
        }
        await finishAndClose();
      } else {
        await connectCloud({ serverUrl: cleanUrl, token: cleanedToken });
        await finishAndClose();
      }
    } catch (cause) {
      setCloudStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '连接云端失败' });
    } finally {
      setCloudSaving(false);
    }
  };

  const handleSubmitPair = async (e: FormEvent) => {
    e.preventDefault();
    const parsed = parsePairingUri(pairUri);
    if (!parsed) {
      setPairStatus({ tone: 'err', text: '请粘贴桌面端生成的 nisoo://connect?... 配对链接' });
      return;
    }
    setPairConnecting(true);
    setPairStatus(null);
    try {
      const session = await connectMobileRelayE2E(parsed);
      const ping = await session.request('GET', '/healthz');
      session.close();
      setPairStatus({
        tone: 'ok',
        text: `已通过${session.route === 'lan' ? '局域网直连' : 'E2E 加密中继'}完成配对（HTTP ${ping.status}）`,
      });
      await finishAndClose();
    } catch (cause) {
      setPairStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '配对失败' });
    } finally {
      setPairConnecting(false);
    }
  };

  const handleImportFile = async (file: File) => {
    setImportBusy(true);
    setImportStatus(null);
    setImportedDone(false);
    try {
      if (importKind === 'pack') {
        const rawText = await file.text();
        const parsed = JSON.parse(rawText) as Record<string, unknown>;
        const preview = await apiRequest<PackValidationPreview>('/api/v1/nisoo-pack/validate', {
          method: 'POST',
          body: JSON.stringify(parsed),
        });
        setPackStrategy('merge');
        setPackRaw(parsed);
        setPackFileName(file.name);
        setPackPreview(preview);
        if (preview.valid === false || (preview.errors && preview.errors.length > 0)) {
          setImportStatus({ tone: 'err', text: preview.errors?.[0] || '无效的 Nisoo 备份包' });
        } else {
          setImportStatus({ tone: 'info', text: `已校验「${file.name}」` });
        }
      } else {
        const form = new FormData();
        form.append('file', file);
        const preview = await apiRequest<{
          worldbookCount?: number;
          warnings?: string[];
          persona?: { name?: string; description?: string; creator?: string };
        }>('/api/v1/personas/import-card?preview=1&namespace=default', {
          method: 'POST',
          body: form,
        });
        setCardPreview({
          file,
          name: preview?.persona?.name || file.name,
          creator: preview?.persona?.creator,
          description: preview?.persona?.description,
          worldbookCount: Number(preview?.worldbookCount || 0),
          warnings: Array.isArray(preview?.warnings) ? preview.warnings : [],
        });
        setImportStatus({ tone: 'info', text: `已识别「${preview?.persona?.name || file.name}」` });
      }
    } catch (cause) {
      setImportStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '校验失败' });
    } finally {
      setImportBusy(false);
    }
  };

  const handleFileInput = (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (file) void handleImportFile(file);
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    const file = e.dataTransfer.files?.[0];
    if (file) void handleImportFile(file);
  };

  const handleConfirmImport = async () => {
    setImportBusy(true);
    setImportStatus(null);
    try {
      if (importKind === 'pack' && packRaw && packPreview?.valid) {
        await apiRequest('/api/v1/nisoo-pack/import', {
          method: 'POST',
          body: JSON.stringify({ pack: packRaw, strategy: packStrategy, previewDigest: packPreview.sha256 }),
        });
        setImportedDone(true);
        setImportStatus({ tone: 'ok', text: needsModelSetup ? '已恢复，连接模型即可开聊' : '已恢复' });
      } else if (importKind === 'ccv3' && cardPreview) {
        const form = new FormData();
        form.append('file', cardPreview.file);
        await apiRequest('/api/v1/personas/import-card?namespace=default', {
          method: 'POST',
          body: form,
        });
        setImportedDone(true);
        setImportStatus({ tone: 'ok', text: `已导入「${cardPreview.name}」` });
      }
    } catch (cause) {
      setImportStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '导入失败' });
    } finally {
      setImportBusy(false);
    }
  };

  const hasAutoDiscoveries = Boolean(
    discovery && (discovery.gateways.length > 0 || discovery.envKeys.length > 0),
  );
  const visiblePresets: PresetId[] = showMorePresets
    ? [...PRIMARY_PRESET_IDS, ...EXTRA_PRESET_IDS]
    : PRIMARY_PRESET_IDS;

  return (
    <div className="nisoo-welcome-backdrop" role="dialog" aria-modal="true" aria-label="连接 Nisoo 的大脑">
      {desktopRuntime && (
        <div className="nisoo-welcome-titlebar is-desktop-drag">
          <DesktopWindowControls />
        </div>
      )}
      <UiCraftCard surface="porcelain" feel="fluid" className="nisoo-welcome-shell" innerClassName="nisoo-welcome-card">
        <header className="nisoo-welcome-header">
          <div className="nisoo-welcome-brand">
            <NisooBrandMark size={36} title="Nisoo" />
            <h1>
              {view === 'local'
                ? '连接 Nisoo 的大脑'
                : view === 'welcome'
                  ? '邀请你的第一位伙伴'
                  : view === 'cloud'
                    ? '连接已有云端'
                    : view === 'pair'
                      ? '扫码连电脑'
                      : '从备份恢复'}
            </h1>
          </div>
          {view !== 'local' ? (
            <button type="button" className="nisoo-welcome-back" onClick={() => setView('local')}>
              <ArrowLeft size={14} /> 返回
            </button>
          ) : (
            <span className="nisoo-welcome-trust-pill">
              <Lock size={11} aria-hidden="true" /> 仅存本机
            </span>
          )}
        </header>

        {view === 'local' || view === 'welcome' ? (
          <UiStepper
            variant="dots"
            className="nisoo-welcome-stepper"
            label="初始化引导步骤"
            clickable={view === 'welcome'}
            onCurrentChange={(stepId) => {
              if (stepId === 'brain' && view === 'welcome') {
                setView('local');
              }
            }}
            steps={[
              {
                id: 'brain',
                title: '连接大脑',
                status: view === 'local' ? 'current' : 'done',
              },
              {
                id: 'partner',
                title: '邀请伙伴',
                status: view === 'welcome' ? 'current' : 'pending',
              },
              {
                id: 'ready',
                title: '开始陪伴',
                status: 'pending',
              },
            ]}
          />
        ) : null}

        {view === 'local' ? (
          <>
            {hasAutoDiscoveries && discovery ? (
              <section className="nisoo-discover-box" aria-label="本机自动发现">
                <div className="nisoo-discover-head">
                  <Sparkles size={12} aria-hidden="true" />
                  <span>本机已就绪</span>
                </div>
                <div className="nisoo-discover-list">
                  {discovery.gateways.map((gw) => (
                    <div key={gw.preset} className="nisoo-discover-row">
                      <div className="nisoo-discover-meta">
                        <strong>
                          <Cpu size={13} aria-hidden="true" /> {gw.label}
                        </strong>
                        <small>
                          {gw.model || gw.apiBase}
                          {gw.modelCount > 0 ? ` · ${gw.modelCount} 模型` : ''}
                        </small>
                      </div>
                      <Button
                        type="button"
                        variant="secondary"
                        disabled={Boolean(quickConnectingId)}
                        onClick={() => void handleOneClickGateway(gw)}
                      >
                        {quickConnectingId === `gw:${gw.preset}` ? '接入中…' : '一键接入'}
                      </Button>
                    </div>
                  ))}
                  {discovery.envKeys.slice(0, 2).map((env) => (
                    <div key={env.envVar} className="nisoo-discover-row">
                      <div className="nisoo-discover-meta">
                        <strong>
                          <KeyRound size={13} aria-hidden="true" /> {env.label}
                        </strong>
                        <small>{env.envVar}</small>
                      </div>
                      <Button
                        type="button"
                        variant="secondary"
                        disabled={Boolean(quickConnectingId)}
                        onClick={() => void handleOneClickEnvKey(env)}
                      >
                        {quickConnectingId === `env:${env.envVar}` ? '接入中…' : '直接接入'}
                      </Button>
                    </div>
                  ))}
                </div>
              </section>
            ) : null}

            <form className="nisoo-welcome-form" onSubmit={(e) => void handleSubmitLocal(e)} onKeyDown={handleFormKeyDown}>
              <div className="nisoo-welcome-field">
                <div className="nisoo-welcome-field-row">
                  <span>服务商</span>
                  <button
                    type="button"
                    className="nisoo-welcome-link-inline"
                    onClick={() => setShowMorePresets((v) => !v)}
                  >
                    {showMorePresets ? '收起' : '更多 / 本机'}
                  </button>
                </div>
                <div className="nisoo-preset-pills" role="radiogroup" aria-label="模型服务商">
                  {visiblePresets.map((id) => (
                    <button
                      key={id}
                      type="button"
                      role="radio"
                      aria-checked={preset === id}
                      className={`nisoo-preset-pill${preset === id ? ' is-active' : ''}`}
                      onClick={() => selectPreset(id)}
                    >
                      <span>{LOCAL_PRESETS[id].label}</span>
                    </button>
                  ))}
                </div>
              </div>

              <label className="nisoo-welcome-field">
                <div className="nisoo-welcome-field-row">
                  <span>API Key{presetSpec.optionalKey ? '（可留空）' : ''}</span>
                  {autoDetectedNote ? <small className="nisoo-welcome-autodetect">{autoDetectedNote}</small> : null}
                </div>
                <div className="nisoo-welcome-input-row">
                  <input
                    type={showKey ? 'text' : 'password'}
                    className="nisoo-welcome-input"
                    value={apiKey}
                    onChange={(e) => handleApiKeyChange(e.target.value)}
                    placeholder={presetSpec.optionalKey ? '本机运行可留空' : presetSpec.placeholder || 'sk-...'}
                    autoComplete="off"
                    style={{ paddingRight: 38 }}
                  />
                  <button
                    type="button"
                    className="nisoo-welcome-eye"
                    onClick={() => setShowKey((v) => !v)}
                    aria-label={showKey ? '隐藏密钥' : '显示密钥'}
                  >
                    {showKey ? <EyeOff size={15} /> : <Eye size={15} />}
                  </button>
                </div>
              </label>

              <div className="nisoo-welcome-url-model-grid">
                <label className="nisoo-welcome-field">
                  <div className="nisoo-welcome-field-row">
                    <span>接口地址 (URL)</span>
                    {baseModified ? (
                      <button
                        type="button"
                        className="nisoo-welcome-link-inline"
                        onClick={() => setApiBase(presetSpec.apiBase)}
                        title="恢复官方默认地址"
                      >
                        <RotateCcw size={11} style={{ verticalAlign: '-1px', marginRight: 2 }} />
                        恢复默认
                      </button>
                    ) : null}
                  </div>
                  <input
                    type="url"
                    className="nisoo-welcome-input is-mono"
                    value={apiBase}
                    onChange={(e) => setApiBase(e.target.value)}
                    placeholder="https://api.example.com/v1"
                  />
                </label>

                <label className="nisoo-welcome-field">
                  <div className="nisoo-welcome-field-row">
                    <span>模型</span>
                  </div>
                  <input
                    type="text"
                    list="nisoo-onboarding-models"
                    className="nisoo-welcome-input is-mono"
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    placeholder={presetSpec.model}
                  />
                  <datalist id="nisoo-onboarding-models">
                    {presetSpec.models.map((m) => (
                      <option key={m} value={m} />
                    ))}
                  </datalist>
                </label>
              </div>

              {presetSpec.models.length > 1 ? (
                <div className="nisoo-model-quick-chips" aria-label="快捷模型切换">
                  {presetSpec.models.map((m) => (
                    <button
                      key={m}
                      type="button"
                      className={`nisoo-model-chip${model === m ? ' is-active' : ''}`}
                      onClick={() => setModel(m)}
                    >
                      {m}
                    </button>
                  ))}
                </div>
              ) : null}

              {localStatus ? (
                <div className={`nisoo-welcome-status is-${localStatus.tone}`}>
                  {localStatus.tone === 'ok' ? <CheckCircle2 size={15} /> : <TriangleAlert size={15} />}
                  <span>{localStatus.text}</span>
                </div>
              ) : null}

              <div className="nisoo-welcome-actions-bar">
                {discovery && discovery.cliHands.length > 0 ? (
                  <span className="nisoo-discover-hands-pill" title="已发现本机后台执行工具">
                    <Terminal size={12} aria-hidden="true" />
                    <span>本机执行手：{discovery.cliHands.map((h) => h.name).join(' · ')}</span>
                  </span>
                ) : (
                  <span />
                )}
                <div className="nisoo-welcome-actions">
                  <Button
                    type="button"
                    variant="secondary"
                    disabled={localTesting || localSaving}
                    icon={localTesting ? <LoaderCircle size={14} className="spin" /> : <Wifi size={14} />}
                    onClick={() => void handleTestLocal()}
                  >
                    {localTesting ? '测通中…' : '测试连通'}
                  </Button>
                  <Button
                    type="submit"
                    variant="primary"
                    disabled={localSaving || localTesting}
                    icon={localSaving ? <LoaderCircle size={14} className="spin" /> : <Sparkles size={14} />}
                  >
                    {localSaving ? '连接中…' : '下一步'}
                  </Button>
                </div>
              </div>
            </form>
          </>
        ) : null}

        {view === 'welcome' ? (
          <form className="nisoo-welcome-form" onSubmit={(e) => void handleSaveWelcomeStep(e)}>
            <div className="nisoo-welcome-status is-ok">
              <CheckCircle2 size={15} />
              <span>模型算力已接通。给你的主控伙伴起个称呼，或稍后直接导入你自己的角色（可跳过）。</span>
            </div>

            <label className="nisoo-welcome-field">
              <span>第一位主控伙伴称呼（选填，也可稍后导入本地角色）</span>
              <input
                type="text"
                className="nisoo-welcome-input"
                value={stewardName}
                onChange={(e) => setStewardName(e.target.value)}
                placeholder="例如：哈吉米（留空则稍后在「伙伴」页邀请或导入）"
                maxLength={32}
              />
            </label>

            <label className="nisoo-welcome-field">
              <span>挂载本机知识库 / 项目目录（选填 · 归你本机所有）</span>
              <input
                type="text"
                className="nisoo-welcome-input is-mono"
                value={wikiDirInput}
                onChange={(e) => setWikiDirInput(e.target.value)}
                placeholder="例如：G:\wiki 或 D:\Projects（可留空稍后在「资料」挂载）"
              />
            </label>

            {welcomeStatus ? (
              <div className={`nisoo-welcome-status is-${welcomeStatus.tone}`}>
                <TriangleAlert size={15} />
                <span>{welcomeStatus.text}</span>
              </div>
            ) : null}

            <div className="nisoo-welcome-actions-bar">
              <span />
              <div className="nisoo-welcome-actions">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={welcomeSaving}
                  onClick={() => void finishAndClose()}
                >
                  先跳过，直接开始
                </Button>
                <Button
                  type="submit"
                  variant="primary"
                  disabled={welcomeSaving}
                  icon={welcomeSaving ? <LoaderCircle size={14} className="spin" /> : <Sparkles size={14} />}
                >
                  {welcomeSaving ? '进入中…' : stewardName.trim() ? `邀请「${stewardName.trim()}」并开始` : '进入工作台'}
                </Button>
              </div>
            </div>
          </form>
        ) : null}

        {view === 'cloud' ? (
          <form className="nisoo-welcome-form" onSubmit={(e) => void handleSubmitCloud(e)}>
            <label className="nisoo-welcome-field">
              <span>云端服务地址</span>
              <input
                type="url"
                className="nisoo-welcome-input is-mono"
                value={cloudUrl}
                onChange={(e) => {
                  setCloudUrl(e.target.value);
                  setCloudToken('');
                  setCloudStatus(null);
                }}
                placeholder="https://nisoo.example.com"
              />
            </label>

            <label className="nisoo-welcome-field">
              <span>管理员密钥</span>
              <div className="nisoo-welcome-input-row">
                <input
                  type={showCloudToken ? 'text' : 'password'}
                  className="nisoo-welcome-input"
                  value={cloudToken}
                  onChange={(e) => setCloudToken(e.target.value)}
                  placeholder="粘贴访问密钥"
                  autoComplete="off"
                  style={{ paddingRight: 38 }}
                />
                <button
                  type="button"
                  className="nisoo-welcome-eye"
                  onClick={() => setShowCloudToken((v) => !v)}
                  aria-label={showCloudToken ? '隐藏密钥' : '显示密钥'}
                >
                  {showCloudToken ? <EyeOff size={15} /> : <Eye size={15} />}
                </button>
              </div>
            </label>

            {cloudStatus ? (
              <div className={`nisoo-welcome-status is-${cloudStatus.tone}`}>
                {cloudStatus.tone === 'ok' ? <CheckCircle2 size={15} /> : <TriangleAlert size={15} />}
                <span>{cloudStatus.text}</span>
              </div>
            ) : null}

            <div className="nisoo-welcome-actions">
              <Button
                type="button"
                variant="secondary"
                disabled={cloudTesting || cloudSaving}
                icon={cloudTesting ? <LoaderCircle size={14} className="spin" /> : <Wifi size={14} />}
                onClick={() => void handleTestCloud()}
              >
                {cloudTesting ? '探测中…' : '测试连接'}
              </Button>
              <Button
                type="submit"
                variant="primary"
                disabled={cloudSaving || cloudTesting}
                icon={cloudSaving ? <LoaderCircle size={14} className="spin" /> : <Cloud size={14} />}
              >
                {cloudSaving ? '接入中…' : '连接并进入'}
              </Button>
            </div>
          </form>
        ) : null}

        {view === 'pair' ? (
          <form className="nisoo-welcome-form" onSubmit={(e) => void handleSubmitPair(e)}>
            <label className="nisoo-welcome-field">
              <span>桌面端配对链接</span>
              <input
                type="text"
                className="nisoo-welcome-input is-mono"
                value={pairUri}
                onChange={(e) => {
                  setPairUri(e.target.value);
                  setPairStatus(null);
                }}
                placeholder="nisoo://connect?lan=http://192.168.x.x:8080&k=...&e2e=1"
                autoComplete="off"
              />
            </label>
            {pairStatus ? (
              <div className={`nisoo-welcome-status is-${pairStatus.tone}`}>
                {pairStatus.tone === 'ok' ? <CheckCircle2 size={15} /> : <TriangleAlert size={15} />}
                <span>{pairStatus.text}</span>
              </div>
            ) : null}
            <div className="nisoo-welcome-actions">
              <Button
                type="submit"
                variant="primary"
                disabled={pairConnecting}
                icon={pairConnecting ? <LoaderCircle size={14} className="spin" /> : <Smartphone size={14} />}
              >
                {pairConnecting ? '握手中…' : '验证并配对电脑'}
              </Button>
            </div>
          </form>
        ) : null}

        {view === 'import' ? (
          <div className="nisoo-welcome-form">
            <UiTabs
              className="nisoo-import-tabs-bar"
              variant="segment"
              size="sm"
              hidePanels
              label="导入类型"
              value={importKind}
              onValueChange={(next) => {
                setImportKind(next as ImportKind);
                setImportStatus(null);
                setImportedDone(false);
              }}
              items={[
                { value: 'pack', label: 'Nisoo 备份包' },
                { value: 'ccv3', label: 'CCv3 角色卡' },
              ]}
            />

            <input
              ref={fileInputRef}
              type="file"
              accept={importKind === 'pack' ? '.json,application/json' : '.png,.json,image/png,application/json'}
              style={{ display: 'none' }}
              onChange={handleFileInput}
            />

            <div
              className={`nisoo-dropzone${dragOver ? ' is-drag' : ''}`}
              onClick={() => fileInputRef.current?.click()}
              onDragOver={(e) => {
                e.preventDefault();
                setDragOver(true);
              }}
              onDragLeave={() => setDragOver(false)}
              onDrop={handleDrop}
            >
              {importBusy ? <LoaderCircle size={20} className="spin" /> : <FileUp size={20} />}
              <strong>{importKind === 'pack' ? '拖入或选择 .json 备份包' : '拖入或选择 .png / .json 角色卡'}</strong>
            </div>

            {importKind === 'pack' && packPreview ? (
              <div className="nisoo-import-summary">
                <strong>{packFileName}</strong>
                <div className="nisoo-import-metrics">
                  <span className="nisoo-import-metric">角色 {packPreview.summary?.personas ?? 0}</span>
                  <span className="nisoo-import-metric">世界书 {packPreview.summary?.worldbook ?? 0}</span>
                  <span className="nisoo-import-metric">技能 {packPreview.summary?.skills ?? 0}</span>
                </div>
              </div>
            ) : null}

            {importKind === 'ccv3' && cardPreview ? (
              <div className="nisoo-import-summary">
                <strong>{cardPreview.name}</strong>
                <div className="nisoo-import-metrics">
                  {cardPreview.creator ? <span className="nisoo-import-metric">{cardPreview.creator}</span> : null}
                  <span className="nisoo-import-metric">世界书 {cardPreview.worldbookCount}</span>
                </div>
              </div>
            ) : null}

            {importStatus ? (
              <div className={`nisoo-welcome-status is-${importStatus.tone}`}>
                {importStatus.tone === 'ok' ? (
                  <CheckCircle2 size={15} />
                ) : importStatus.tone === 'err' ? (
                  <TriangleAlert size={15} />
                ) : (
                  <ShieldCheck size={15} />
                )}
                <span>{importStatus.text}</span>
              </div>
            ) : null}

            <div className="nisoo-welcome-actions">
              {importedDone ? (
                <>
                  {needsModelSetup ? (
                    <Button type="button" variant="primary" onClick={() => setView('local')}>
                      去连模型
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    variant={needsModelSetup ? 'secondary' : 'primary'}
                    onClick={() => void finishAndClose()}
                  >
                    进入工作台
                  </Button>
                </>
              ) : (
                <Button
                  type="button"
                  variant="primary"
                  disabled={
                    importBusy || (importKind === 'pack' ? !packRaw || packPreview?.valid === false : !cardPreview)
                  }
                  icon={importBusy ? <LoaderCircle size={14} className="spin" /> : <Package size={14} />}
                  onClick={() => void handleConfirmImport()}
                >
                  {importBusy ? '恢复中…' : '确认恢复'}
                </Button>
              )}
            </div>
          </div>
        ) : null}

        <footer className="nisoo-welcome-footer">
          <div className="nisoo-welcome-secondary-links">
            <button type="button" className="nisoo-welcome-sub-link" onClick={() => setView('cloud')}>
              <Cloud size={12} aria-hidden="true" /> 连已有云端
            </button>
            <button type="button" className="nisoo-welcome-sub-link" onClick={() => setView('import')}>
              <Package size={12} aria-hidden="true" /> 备份恢复
            </button>
            {!desktopRuntime ? (
              <button type="button" className="nisoo-welcome-sub-link" onClick={() => setView('pair')}>
                <QrCode size={12} aria-hidden="true" /> 扫码连电脑
              </button>
            ) : null}
          </div>
          <button type="button" className="nisoo-welcome-skip" onClick={handleDismiss}>
            {mode === 'dialog' ? '稍后再说' : '先看界面'}
          </button>
        </footer>
      </UiCraftCard>
    </div>
  );
}
