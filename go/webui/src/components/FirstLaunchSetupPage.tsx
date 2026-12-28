import { normalizeForgivingInput } from '@ai-design-system/effects';
import {
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cloud,
  Eye,
  EyeOff,
  FileUp,
  Home,
  KeyRound,
  Laptop,
  LoaderCircle,
  Package,
  ShieldCheck,
  Sparkles,
  TriangleAlert,
  Users,
  Wifi,
} from 'lucide-react';
import { useEffect, useRef, useState, type ChangeEvent, type DragEvent, type FormEvent } from 'react';
import {
  apiRequest,
  getCloudConnectionConfig,
  connectCloud,
  verifyCloudConnection,
} from '../lib/api';
import {
  isDesktopQueryOrRuntime,
  saveDesktopConnectionMode,
  testDesktopRemoteServer,
} from '../lib/desktopBridge';
import {
  OnboardingChooseUnavailable, chooseOnboarding, fetchOnboardingStatus, onboardingModeCards,
  onboardingReady, type OnboardingMode, type OnboardingStatus,
} from '../lib/onboarding';
import { DesktopWindowControls } from './DesktopWindowControls';
import { fetchPartners, type Partner } from '../lib/partners';
import { MemoryImportPanel } from './MemoryImportPanel';
import { NisooBrandMark } from './NisooBrandMark';
import { Button } from './ui';
import './first-launch-setup.css';

type LaunchView = 'choose' | 'local' | 'partner' | 'memory' | 'cloud' | 'import';
type PresetId = 'deepseek' | 'siliconflow' | 'gemini' | 'openrouter' | 'dashscope' | 'ollama' | 'custom';
type ImportKind = 'pack' | 'ccv3';

const LOCAL_PRESETS: Record<PresetId, { label: string; apiBase: string; model: string; hint: string; badge?: string; optionalKey?: boolean }> = {
  deepseek: {
    label: 'DeepSeek 官方',
    apiBase: 'https://api.deepseek.com/v1',
    model: 'deepseek-chat',
    hint: '使用 DeepSeek API Key 连接中文对话模型。',
    badge: '推荐',
  },
  siliconflow: {
    label: '硅基流动',
    apiBase: 'https://api.siliconflow.cn/v1',
    model: 'Qwen/Qwen2.5-72B-Instruct',
    hint: '填写硅基流动的 API Key，使用所选模型。',
  },
  gemini: {
    label: 'Google Gemini',
    apiBase: 'https://generativelanguage.googleapis.com/v1beta',
    model: 'gemini-2.5-flash',
    hint: '走原生 Google AI Studio 接口，兼顾聊天、识图与长上下文。',
  },
  openrouter: {
    label: 'OpenRouter',
    apiBase: 'https://openrouter.ai/api/v1',
    model: 'openai/gpt-4o-mini',
    hint: '一个 Key 调用 Claude / GPT / DeepSeek 等主流模型。',
  },
  dashscope: {
    label: '通义千问',
    apiBase: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
    model: 'qwen-plus',
    hint: '阿里云百炼 OpenAI 兼容接口，国内响应快。',
  },
  ollama: {
    label: '本地 Ollama',
    apiBase: 'http://127.0.0.1:11434/v1',
    model: 'qwen2.5:7b',
    hint: '完全离线运行本机模型（需提前启动 ollama serve），无需 API Key。',
    badge: '完全离线',
    optionalKey: true,
  },
  custom: {
    label: '自定义兼容网关',
    apiBase: 'https://your-relay.example/v1',
    model: 'gpt-4o-mini',
    hint: '任意兼容 OpenAI /v1/chat/completions 的中转站或私有模型服务。',
  },
};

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

const cleanToken = (raw: string) =>
  cleanText(raw).replace(/^Bearer\s+/i, '').trim();

type FirstLaunchSetupProps = {
  needsModelSetup?: boolean;
  personaId?: string;
  personaName?: string;
  /* 已有配置（status ready）时自动收起不打扰；用户主动打开时传 false */
  autoDismissWhenReady?: boolean;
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
  personaId,
  personaName,
  autoDismissWhenReady = true,
  mode = 'page',
  initialView = 'choose',
  onOpenChange,
  onCompleted,
  onSkip,
  onOpenChat,
}: FirstLaunchSetupProps) {
  const desktopRuntime = isDesktopQueryOrRuntime();
  const [view, setView] = useState<LaunchView>(initialView);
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

  /* 入住状态：undefined=还在确认，null=接口没就绪/拉不到（按默认三选一展示，
     点下去失败会诚实报错）。已有配置 ready 时自动收起，不打扰。 */
  const [onboardingStatus, setOnboardingStatus] = useState<OnboardingStatus | null | undefined>(undefined);
  const [chooseBusy, setChooseBusy] = useState<OnboardingMode | ''>('');
  const [chooseError, setChooseError] = useState('');
  const [memoryImported, setMemoryImported] = useState(false);
  const autoDismissedRef = useRef(false);
  useEffect(() => {
    let alive = true;
    void fetchOnboardingStatus().then((status) => {
      if (!alive) return;
      setOnboardingStatus(status);
      if (mode === 'page' && autoDismissWhenReady && onboardingReady(status)
        && !autoDismissedRef.current) {
        autoDismissedRef.current = true;
        onSkip?.();
      }
    });
    return () => { alive = false; };
    // 只在挂载时确认一次入住状态
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const afterMoveIn = () => {
    // 入住完成先给一步带记忆进来（可跳过）；dialog 是主动改配置，直接收起
    if (mode === 'dialog') void finishAndClose();
    else setView('memory');
  };
  const chooseMoveIn = async (moveInMode: 'local' | 'partner', extra?: { partnerId?: string }) => {
    if (chooseBusy) return false;
    setChooseBusy(moveInMode);
    setChooseError('');
    try {
      await chooseOnboarding({ mode: moveInMode, ...extra });
      afterMoveIn();
      return true;
    } catch (cause) {
      setChooseError(cause instanceof OnboardingChooseUnavailable
        ? (moveInMode === 'local'
          ? '本地脑子这一步还没开通（本地 core 还没就绪）。可以先填一个 Key、复用已有伙伴，或者先体验角色和家园。'
          : '复用伙伴这一步还没开通（本地 core 还没就绪）。伙伴也可以之后在伙伴墙里接，先填一个 Key 就能聊。')
        : cause instanceof Error ? `没住进来：${cause.message}` : '没住进来，稍后再试。');
      return false;
    } finally {
      setChooseBusy('');
    }
  };

  // 复用已有伙伴：从已注册的伙伴里选一位（端点/Key 在注册表与环境变量里，
  // 不在界面里填）。undefined=还没拉，null=拉不到。
  const [partnerList, setPartnerList] = useState<Partner[] | null | undefined>(undefined);
  const [selectedPartnerId, setSelectedPartnerId] = useState('');
  useEffect(() => {
    if (view !== 'partner' || partnerList !== undefined) return;
    let alive = true;
    void fetchPartners()
      .then((list) => {
        if (!alive) return;
        setPartnerList(list);
        const firstOnline = list.find((p) => p.available) || list[0];
        if (firstOnline) setSelectedPartnerId(firstOnline.id);
      })
      .catch(() => { if (alive) setPartnerList(null); });
    return () => { alive = false; };
  }, [view, partnerList]);
  const handleSubmitPartner = async (e: FormEvent) => {
    e.preventDefault();
    if (!selectedPartnerId) {
      setChooseError('先选一位已接好的伙伴。');
      return;
    }
    await chooseMoveIn('partner', { partnerId: selectedPartnerId });
  };

  // Local mode state
  const [preset, setPreset] = useState<PresetId>('deepseek');
  const [apiKey, setApiKey] = useState('');
  const [showKey, setShowKey] = useState(false);
  const [apiBase, setApiBase] = useState(LOCAL_PRESETS.deepseek.apiBase);
  const [model, setModel] = useState(LOCAL_PRESETS.deepseek.model);
  const [showAdvancedLocal, setShowAdvancedLocal] = useState(false);
  const [localTesting, setLocalTesting] = useState(false);
  const [localSaving, setLocalSaving] = useState(false);
  const [localStatus, setLocalStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  // Cloud mode state
  const [cloudUrl, setCloudUrl] = useState(() => getCloudConnectionConfig().serverUrl);
  const [cloudToken, setCloudToken] = useState(() => getCloudConnectionConfig().token);
  const [showCloudToken, setShowCloudToken] = useState(false);
  const [cloudTesting, setCloudTesting] = useState(false);
  const [cloudSaving, setCloudSaving] = useState(false);
  const [cloudStatus, setCloudStatus] = useState<{ tone: 'ok' | 'err'; text: string } | null>(null);

  // Import mode state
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

  const selectPreset = (next: PresetId) => {
    setPreset(next);
    setApiBase(LOCAL_PRESETS[next].apiBase);
    setModel(LOCAL_PRESETS[next].model);
    setLocalStatus(null);
    if (next === 'custom' || next === 'ollama') {
      setShowAdvancedLocal(true);
    }
  };

  const handleTestLocal = async () => {
    const cleanedBase = cleanText(apiBase);
    const cleanedKey = cleanToken(apiKey);
    const cleanedModel = cleanText(model);
    if (!LOCAL_PRESETS[preset].optionalKey && !cleanedKey) {
      setLocalStatus({ tone: 'err', text: '请先粘贴 API Key 再测试连接。' });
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
        text: res.message || (res.ok ? `已连通 ${cleanedModel}（${res.latencyMs ?? 0}ms）` : '连接测试未通过'),
      });
      return Boolean(res.ok);
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '连接测试失败' });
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
    if (!LOCAL_PRESETS[preset].optionalKey && !cleanedKey) {
      setLocalStatus({ tone: 'err', text: '请粘贴你的大模型 API Key，或者改选「本地 Ollama」。' });
      return;
    }
    setLocalSaving(true);
    setLocalStatus(null);
    try {
      try {
        // 入住选择优先走 onboarding/choose（Ollama 是本地脑子模式）；
        // 旧 core 没这个接口时回落到原有 quick-setup，行为不变。
        await chooseOnboarding(preset === 'ollama'
          ? { mode: 'local', apiBase: cleanedBase, model: cleanedModel }
          : {
              mode: 'key', providerPreset: preset, apiBase: cleanedBase,
              model: cleanedModel, ...(cleanedKey ? { apiKey: cleanedKey } : {}),
            });
      } catch (cause) {
        if (!(cause instanceof OnboardingChooseUnavailable)) throw cause;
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
      }
      setApiKey('');
      afterMoveIn();
    } catch (cause) {
      setLocalStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '保存本地配置失败，请检查地址和密钥' });
    } finally {
      setLocalSaving(false);
    }
  };

  const handleTestCloud = async () => {
    const cleanUrl = cleanText(cloudUrl).replace(/\/+$/, '');
    const cleanedToken = cleanToken(cloudToken);
    if (!cleanUrl) {
      setCloudStatus({ tone: 'err', text: '请先填写 24h 云端服务地址（例如 https://nisoo.example.com）。' });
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
          const authNote = res.authRequired && !res.authVerified ? '（地址已通，请核对管理员密钥）' : ' · 鉴权通过';
          setCloudStatus({
            tone: res.authRequired && !res.authVerified ? 'err' : 'ok',
            text: `已连通云端 Nisoo${ver}${lat}${authNote}`,
          });
        } else {
          setCloudStatus({ tone: 'err', text: res.message || '无法连接该云端地址，请检查网络或端口' });
        }
      } else {
        const t0 = performance.now();
        await verifyCloudConnection({ serverUrl: cleanUrl, token: cleanedToken });
        const latency = Math.round(performance.now() - t0);
        setCloudStatus({ tone: 'ok', text: `已连接 Nisoo，密钥验证通过（${latency}ms）` });
      }
    } catch (cause) {
      setCloudStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '云端连通测试失败' });
    } finally {
      setCloudTesting(false);
    }
  };

  const handleSubmitCloud = async (e: FormEvent) => {
    e.preventDefault();
    const cleanUrl = cleanText(cloudUrl).replace(/\/+$/, '');
    const cleanedToken = cleanToken(cloudToken);
    if (!cleanUrl) {
      setCloudStatus({ tone: 'err', text: '请先填写 24h 云端服务地址。' });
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
          setImportStatus({ tone: 'err', text: preview.errors?.[0] || '该文件不是有效的 Nisoo Pack 配置包。' });
        } else {
          setImportStatus({ tone: 'info', text: `已解析迁移包「${file.name}」，核对摘要后点击确认导入。` });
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
        setImportStatus({ tone: 'info', text: `已识别角色卡「${preview?.persona?.name || file.name}」，确认后立即导入。` });
      }
    } catch (cause) {
      setImportStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '文件读取或校验失败' });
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
        setImportStatus({
          tone: 'ok',
          text: needsModelSetup
            ? '角色包已安装。连接模型后就能开始对话。'
            : '角色包已安装。',
        });
      } else if (importKind === 'ccv3' && cardPreview) {
        const form = new FormData();
        form.append('file', cardPreview.file);
        await apiRequest('/api/v1/personas/import-card?namespace=default', {
          method: 'POST',
          body: form,
        });
        setImportedDone(true);
        setImportStatus({
          tone: 'ok',
          text: needsModelSetup
            ? `角色「${cardPreview.name}」已导入！接下来补填 1 个大模型 Key 就能立刻和她聊天。`
            : `角色「${cardPreview.name}」已导入，现在就可以进入伴侣空间开聊。`,
        });
      }
    } catch (cause) {
      setImportStatus({ tone: 'err', text: cause instanceof Error ? cause.message : '导入失败，请稍后重试' });
    } finally {
      setImportBusy(false);
    }
  };

  return (
    <div className="nisoo-welcome-backdrop" role="dialog" aria-modal="true" aria-label="欢迎使用 Nisoo">
      {desktopRuntime && <div className="nisoo-welcome-titlebar is-desktop-drag"><DesktopWindowControls /></div>}
      <section className="nisoo-welcome-card">
        <header className="nisoo-welcome-header">
          <div className="nisoo-welcome-brand">
            <NisooBrandMark size={44} title="Nisoo" />
            <div>
              <h1>
                {view === 'choose'
                  ? '住进来，和她一起成长'
                  : view === 'local'
                    ? '填一个 Key 就住进来'
                    : view === 'partner'
                      ? '复用已有伙伴'
                      : view === 'memory'
                        ? '她已经住进来了'
                        : view === 'cloud'
                          ? '连接已有云端'
                          : '导入已有配置或角色卡'}
              </h1>
              <p>
                {view === 'choose'
                  ? '她住在这台设备上，记得你、陪你成长。选一种方式住进来，马上就能聊——配置以后慢慢调。'
                  : view === 'local'
                    ? 'Key 只保存在本机；在线模型请求仅发往所选服务商。'
                    : view === 'partner'
                      ? '她在本地当主、记得你们的事，伙伴是可替换的手脚。'
                      : view === 'memory'
                        ? '最后一步可选：把她已经认识你的事带进来，第一句话就不是陌生人。'
                        : view === 'cloud'
                          ? '输入已有服务地址与管理员密钥。'
                          : '支持 Nisoo Pack 整包迁移或 CCv3 角色卡。'}
              </p>
            </div>
          </div>
          {view !== 'choose' && view !== 'memory' ? (
            <button type="button" className="nisoo-welcome-back" onClick={() => setView('choose')}>
              <ArrowLeft size={14} /> 返回
            </button>
          ) : null}
        </header>

        {view === 'choose' ? (
          <>
            <div className="nisoo-choice-grid" role="list" aria-label="入住方式三选一">
              {onboardingModeCards(onboardingStatus ?? null).map((card) => {
                const Icon = card.mode === 'local' ? Home : card.mode === 'key' ? KeyRound : Users;
                const busy = chooseBusy === card.mode;
                return (
                  <button
                    key={card.mode}
                    type="button"
                    className={`nisoo-choice-card${card.recommended ? ' is-featured' : ''}`}
                    disabled={!card.available || Boolean(chooseBusy)}
                    aria-disabled={!card.available}
                    onClick={() => {
                      setChooseError('');
                      if (card.mode === 'local') void chooseMoveIn('local');
                      else if (card.mode === 'key') setView('local');
                      else setView('partner');
                    }}
                  >
                    <div className="nisoo-choice-card-top">
                      <span className="nisoo-choice-icon"><Icon size={20} /></span>
                      <span className={`nisoo-choice-badge${card.recommended ? '' : ' is-neutral'}`}>{card.badge}</span>
                    </div>
                    <h2>{card.title}</h2>
                    <p>{card.description}</p>
                    <span className="nisoo-choice-cta">
                      {busy ? <LoaderCircle size={14} className="spin" /> : null}
                      {busy ? '正在住进来…' : card.cta} <ArrowRight size={14} />
                    </span>
                  </button>
                );
              })}
            </div>
            {chooseError ? (
              <div className="nisoo-welcome-status is-err" role="alert">
                <TriangleAlert size={16} /><span>{chooseError}</span>
              </div>
            ) : null}
            <div className="nisoo-welcome-secondary">
              <span>已经有别的安排？</span>
              <button type="button" className="nisoo-welcome-secondary-btn" onClick={() => setView('cloud')}>
                <Cloud size={13} /> 连接已有云端
              </button>
              <button type="button" className="nisoo-welcome-secondary-btn" onClick={() => setView('import')}>
                <Package size={13} /> 带回角色与配置包
              </button>
            </div>
          </>
        ) : null}

        {view === 'local' ? (
          <form className="nisoo-welcome-panel" onSubmit={(e) => void handleSubmitLocal(e)}>
            <label className="nisoo-welcome-field">
              <span>粘贴你的 API Key{LOCAL_PRESETS[preset].optionalKey ? '（本地 Ollama 可留空）' : ''}</span>
              <div className="nisoo-welcome-input-row">
                <input
                  type={showKey ? 'text' : 'password'}
                  className="nisoo-welcome-input"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  placeholder={LOCAL_PRESETS[preset].optionalKey ? '本地运行无需填写，直接点下方住进来即可' : '粘贴 sk-... 或供应商 API Key（仅保存在本机受管凭据）'}
                  autoComplete="off"
                  autoFocus
                  style={{ paddingRight: 38 }}
                />
                <button
                  type="button"
                  className="nisoo-welcome-eye"
                  onClick={() => setShowKey((v) => !v)}
                  aria-label={showKey ? '隐藏密钥' : '显示密钥'}
                >
                  {showKey ? <EyeOff size={16} /> : <Eye size={16} />}
                </button>
              </div>
              <p className="nisoo-welcome-field-hint">
                默认按 {LOCAL_PRESETS[preset].label} · {model} 接入，填完就能聊。
                Key 不是这个来源的？在 Pro 里换。
              </p>
            </label>

            <button
              type="button"
              className="nisoo-welcome-advanced-toggle"
              aria-expanded={showAdvancedLocal}
              onClick={() => setShowAdvancedLocal((v) => !v)}
            >
              {showAdvancedLocal ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
              <span>{showAdvancedLocal ? '收起 Pro / 高级' : 'Pro / 高级：换来源、接口地址与模型名'}</span>
            </button>

            {showAdvancedLocal ? (
              <>
                <div className="nisoo-welcome-field">
                  <span>大模型来源</span>
                  <div className="nisoo-preset-pills">
                    {(Object.keys(LOCAL_PRESETS) as PresetId[]).map((id) => (
                      <button
                        key={id}
                        type="button"
                        className={`nisoo-preset-pill${preset === id ? ' is-active' : ''}`}
                        onClick={() => selectPreset(id)}
                      >
                        <span>{LOCAL_PRESETS[id].label}</span>
                        {LOCAL_PRESETS[id].badge ? <small>{LOCAL_PRESETS[id].badge}</small> : null}
                      </button>
                    ))}
                  </div>
                  <p className="nisoo-welcome-field-hint">{LOCAL_PRESETS[preset].hint}</p>
                </div>
                <div className="nisoo-welcome-two-col">
                  <label className="nisoo-welcome-field">
                    <span>接口地址 (API Base)</span>
                    <input
                      type="url"
                      className="nisoo-welcome-input"
                      value={apiBase}
                      onChange={(e) => setApiBase(e.target.value)}
                    />
                  </label>
                  <label className="nisoo-welcome-field">
                    <span>主力对话模型</span>
                    <input
                      type="text"
                      className="nisoo-welcome-input"
                      value={model}
                      onChange={(e) => setModel(e.target.value)}
                    />
                  </label>
                </div>
              </>
            ) : null}

            {localStatus ? (
              <div className={`nisoo-welcome-status is-${localStatus.tone}`}>
                {localStatus.tone === 'ok' ? <CheckCircle2 size={16} /> : <TriangleAlert size={16} />}
                <span>{localStatus.text}</span>
              </div>
            ) : null}

            <div className="nisoo-welcome-actions">
              <Button
                type="button"
                variant="secondary"
                disabled={localTesting || localSaving}
                icon={localTesting ? <LoaderCircle size={14} className="spin" /> : <Wifi size={14} />}
                onClick={() => void handleTestLocal()}
              >
                {localTesting ? '正在测通…' : '测试连通'}
              </Button>
              <Button
                type="submit"
                variant="primary"
                disabled={localSaving || localTesting}
                icon={localSaving ? <LoaderCircle size={14} className="spin" /> : <Sparkles size={14} />}
              >
                {localSaving ? '正在住进来…' : '保存并住进来'}
              </Button>
            </div>
          </form>
        ) : null}

        {view === 'partner' ? (
          <form className="nisoo-welcome-panel" onSubmit={(e) => void handleSubmitPartner(e)}>
            <p className="nisoo-welcome-field-hint">
              你已经付费的 Bot 不用浪费：选一位已接好的伙伴，她在本地当主安排、记得你们聊过做过的事，
              伙伴只是可替换的手脚。伙伴的端点和 Key 在注册表与环境变量里，不经过界面。
            </p>
            {partnerList === undefined ? (
              <p className="nisoo-welcome-field-hint" role="status">
                <LoaderCircle size={14} className="spin" /> 正在看看有哪些伙伴已接好…
              </p>
            ) : partnerList === null ? (
              <div className="nisoo-welcome-status is-err" role="alert">
                <TriangleAlert size={16} />
                <span>伙伴名单暂时拉不到。可以先填一个 Key 或用本地脑子住进来，伙伴之后在伙伴墙里接。</span>
              </div>
            ) : partnerList.length === 0 ? (
              <div className="nisoo-welcome-status is-info" role="status">
                <ShieldCheck size={16} />
                <span>
                  还没有伙伴接进来。启动 nisoo 前设置环境变量 NISOO_PARTNERS_FILE（伙伴注册表 JSON）
                  或 NISOO_BOT2API_BASE_URL，Key 只放环境变量、不进界面；接好后回这里选一位就行。
                  现在可以先用本地脑子或填一个 Key 住进来。
                </span>
              </div>
            ) : (
              <div className="nisoo-welcome-field">
                <span>选一位伙伴</span>
                <div className="nisoo-preset-pills" role="radiogroup" aria-label="选一位已接好的伙伴">
                  {partnerList.map((partner) => (
                    <button
                      key={partner.id}
                      type="button"
                      role="radio"
                      aria-checked={selectedPartnerId === partner.id}
                      className={`nisoo-preset-pill${selectedPartnerId === partner.id ? ' is-active' : ''}`}
                      onClick={() => setSelectedPartnerId(partner.id)}
                    >
                      <span>{partner.name}</span>
                      <small>{partner.available ? '在线' : '暂时联系不上'}</small>
                    </button>
                  ))}
                </div>
              </div>
            )}
            {chooseError ? (
              <div className="nisoo-welcome-status is-err" role="alert">
                <TriangleAlert size={16} /><span>{chooseError}</span>
              </div>
            ) : null}
            <div className="nisoo-welcome-actions">
              {partnerList !== undefined && !(partnerList && partnerList.length) ? (
                <Button type="button" variant="secondary" icon={<Home size={14} />}
                  onClick={() => { setChooseError(''); void chooseMoveIn('local'); }}>
                  先用本地脑子住进来
                </Button>
              ) : null}
              <Button
                type="submit"
                variant="primary"
                disabled={chooseBusy === 'partner' || !selectedPartnerId}
                icon={chooseBusy === 'partner' ? <LoaderCircle size={14} className="spin" /> : <Users size={14} />}
              >
                {chooseBusy === 'partner' ? '正在住进来…' : '就用这位伙伴住进来'}
              </Button>
            </div>
          </form>
        ) : null}

        {view === 'memory' ? (
          <>
            <MemoryImportPanel
              personaId={personaId}
              personaName={personaName}
              onImported={() => setMemoryImported(true)}
            />
            <div className="nisoo-welcome-actions">
              <Button type="button" variant="secondary" onClick={() => void finishAndClose()}>
                {memoryImported ? '先去聊天，之后再带' : '跳过，先去和她聊'}
              </Button>
              {memoryImported ? (
                <Button type="button" variant="primary" icon={<Sparkles size={14} />} onClick={() => void finishAndClose()}>
                  带着她的第一句话去聊天
                </Button>
              ) : null}
            </div>
          </>
        ) : null}

        {view === 'cloud' ? (
          <form className="nisoo-welcome-panel" onSubmit={(e) => void handleSubmitCloud(e)}>
            <label className="nisoo-welcome-field">
              <span>1. 24h 云端服务地址</span>
              <input
                type="url"
                className="nisoo-welcome-input"
                value={cloudUrl}
                onChange={(e) => { setCloudUrl(e.target.value); setCloudToken(''); setCloudStatus(null); }}
                placeholder="https://nisoo.example.com"
              />
            </label>

            <label className="nisoo-welcome-field">
              <span>2. 管理员密钥（桌面端采用 Windows DPAPI 加密保存）</span>
              <div className="nisoo-welcome-input-row">
                <input
                  type={showCloudToken ? 'text' : 'password'}
                  className="nisoo-welcome-input"
                  value={cloudToken}
                  onChange={(e) => setCloudToken(e.target.value)}
                  placeholder="粘贴云端 ERDAI_ADMIN_TOKEN"
                  autoComplete="off"
                  style={{ paddingRight: 38 }}
                />
                <button
                  type="button"
                  className="nisoo-welcome-eye"
                  onClick={() => setShowCloudToken((v) => !v)}
                  aria-label={showCloudToken ? '隐藏密钥' : '显示密钥'}
                >
                  {showCloudToken ? <EyeOff size={16} /> : <Eye size={16} />}
                </button>
              </div>
            </label>

            {cloudStatus ? (
              <div className={`nisoo-welcome-status is-${cloudStatus.tone}`}>
                {cloudStatus.tone === 'ok' ? <CheckCircle2 size={16} /> : <TriangleAlert size={16} />}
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
                {cloudTesting ? '探测云端…' : '测试连接'}
              </Button>
              <Button
                type="submit"
                variant="primary"
                disabled={cloudSaving || cloudTesting}
                icon={cloudSaving ? <LoaderCircle size={14} className="spin" /> : <Cloud size={14} />}
              >
                {cloudSaving ? '正在接入云端…' : '连接并进入'}
              </Button>
            </div>
          </form>
        ) : null}

        {view === 'import' ? (
          <div className="nisoo-welcome-panel">
            <div className="nisoo-import-tabs" role="tablist" aria-label="导入类型">
              <button
                type="button"
                role="tab"
                aria-selected={importKind === 'pack'}
                className={`nisoo-import-tab${importKind === 'pack' ? ' is-active' : ''}`}
                onClick={() => {
                  setImportKind('pack');
                  setImportStatus(null);
                  setImportedDone(false);
                }}
              >
                Nisoo Pack 整包迁移 (.json)
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={importKind === 'ccv3'}
                className={`nisoo-import-tab${importKind === 'ccv3' ? ' is-active' : ''}`}
                onClick={() => {
                  setImportKind('ccv3');
                  setImportStatus(null);
                  setImportedDone(false);
                }}
              >
                酒馆 CCv3 角色卡 (.png / .json)
              </button>
            </div>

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
              {importBusy ? <LoaderCircle size={24} className="spin" /> : <FileUp size={24} />}
              <strong>
                {importKind === 'pack'
                  ? '点击选择或拖入 Nisoo Pack (.json) 迁移包'
                  : '点击选择或拖入酒馆 CCv3 角色卡 (.png / .json)'}
              </strong>
              <span>
                {importKind === 'pack'
                  ? '先做安全体检与冲突预览，再原子事务导入，支持一键回滚'
                  : '自动识别角色人设、开场白与附带世界书'}
              </span>
            </div>

            {importKind === 'pack' && packPreview ? (
              <div className="nisoo-import-summary">
                <strong>迁移包预览 · {packFileName}</strong>
                <div className="nisoo-import-metrics">
                  <span className="nisoo-import-metric">角色 {packPreview.summary?.personas ?? 0}</span>
                  <span className="nisoo-import-metric">世界书 {packPreview.summary?.worldbook ?? 0}</span>
                  <span className="nisoo-import-metric">技能 {packPreview.summary?.skills ?? 0}</span>
                  <span className="nisoo-import-metric">冲突 {packPreview.conflicts?.length ?? 0}</span>
                  <span className="nisoo-import-metric">
                    密钥体检 {(packPreview.secretFindings?.length ?? 0) === 0 ? '未发现疑似密钥' : `发现 ${packPreview.secretFindings?.length} 项`}
                  </span>
                </div>
                <label className="nisoo-welcome-field" style={{ flexDirection: 'row', alignItems: 'center', gap: 10 }}>
                  <span>角色 ID 冲突时</span>
                  <select
                    className="nisoo-welcome-input"
                    style={{ width: 'auto', height: 32, fontSize: 12.5 }}
                    value={packStrategy}
                    onChange={(e) => setPackStrategy(e.target.value as 'copy_as_new' | 'merge' | 'overwrite')}
                  >
                    <option value="merge">保留已有角色，补充新内容</option>
                    <option value="copy_as_new">新建角色副本</option>
                    <option value="overwrite">覆盖为导入版本</option>
                  </select>
                </label>
              </div>
            ) : null}

            {importKind === 'ccv3' && cardPreview ? (
              <div className="nisoo-import-summary">
                <strong>角色卡预览 · {cardPreview.name}</strong>
                <div className="nisoo-import-metrics">
                  {cardPreview.creator ? <span className="nisoo-import-metric">作者 {cardPreview.creator}</span> : null}
                  <span className="nisoo-import-metric">附带世界书 {cardPreview.worldbookCount} 条</span>
                </div>
                {cardPreview.description ? (
                  <p className="nisoo-welcome-field-hint">{cardPreview.description.slice(0, 140)}</p>
                ) : null}
              </div>
            ) : null}

            {importStatus ? (
              <div className={`nisoo-welcome-status is-${importStatus.tone}`}>
                {importStatus.tone === 'ok' ? (
                  <CheckCircle2 size={16} />
                ) : importStatus.tone === 'err' ? (
                  <TriangleAlert size={16} />
                ) : (
                  <ShieldCheck size={16} />
                )}
                <span>{importStatus.text}</span>
              </div>
            ) : null}

            <div className="nisoo-welcome-actions">
              {importedDone ? (
                <>
                  {needsModelSetup ? (
                    <Button type="button" variant="primary" icon={<Laptop size={14} />} onClick={() => setView('local')}>
                      去补填 1 个模型 Key 唤醒
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    variant={needsModelSetup ? 'secondary' : 'primary'}
                    onClick={() => void finishAndClose()}
                  >
                    进入伴侣空间
                  </Button>
                </>
              ) : (
                <Button
                  type="button"
                  variant="primary"
                  disabled={
                    importBusy ||
                    (importKind === 'pack' ? !packRaw || packPreview?.valid === false : !cardPreview)
                  }
                  icon={importBusy ? <LoaderCircle size={14} className="spin" /> : <Package size={14} />}
                  onClick={() => void handleConfirmImport()}
                >
                  {importBusy ? '正在导入…' : '确认导入'}
                </Button>
              )}
            </div>
          </div>
        ) : null}

        <footer className="nisoo-welcome-footer">
          <span>
            <ShieldCheck size={13} style={{ verticalAlign: '-2px', marginRight: 4 }} />
            入住方式、记忆导入之后都能在「设置」和记忆里改
          </span>
          <button type="button" className="nisoo-welcome-skip" onClick={handleDismiss}>
            {mode === 'dialog' ? '返回草稿' : '先体验角色和家园'}
          </button>
        </footer>
      </section>
    </div>
  );
}
