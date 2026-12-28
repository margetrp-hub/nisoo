import { LocalPrivacyCard } from './LocalPrivacyCard';
import { VoiceRouteSettings } from './VoiceRouteSettings';
import { MemorySlotAndBudgetSettings } from './MemorySlotAndBudgetSettings';
import '../styles/muse-settings.css';
import { createDelayedLoading, createRovingTabindex, trackDualSpringIndicator } from '@ai-design-system/effects';
import { UiAppearancePicker, UiEmptyState, UiSkeleton } from '@ai-design-system/react';
import {
  Blocks,
  Bot,
  Check,
  Cloud,
  Cpu,
  Download,
  FolderOpen,
  HardDrive,
  Keyboard,
  LayoutDashboard,
  LoaderCircle,
  Lock,
  LogOut,
  MessageSquare,
  Plus,
  Settings,
  ShieldCheck,
  Shirt,
  Upload,
  Volume2,
  X,
} from 'lucide-react';
import { lazy, Suspense, type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from 'react';
import {
  apiRequest,
  collectionItems,
  getCloudConnectionConfig,
  isNativeCapacitorApp,
  saveCloudConnectionConfig,
  connectCloud,
  type JsonMap,
} from '../lib/api';
import { getCloseAction, openDesktopDataDir, setCloseAction, type DesktopInfo } from '../lib/desktopBridge';
import { useUiTheme, type BubbleAccentId, type BubbleAccentOption, type UiThemeId } from '../theme';
import type { StylePreset } from './chat/types';

const ConnectorsSection = lazy(() => import('./ConnectorsSection').then((m) => ({ default: m.ConnectorsSection })));
const VaultSection = lazy(() => import('./VaultSection').then((m) => ({ default: m.VaultSection })));
const DesktopDevicePanel = lazy(() => import('./DesktopDevicePanel').then((m) => ({ default: m.DesktopDevicePanel })));
const ReplyStyleDraftPanel = lazy(() => import('./ReplyStyleDraftPanel').then((m) => ({ default: m.ReplyStyleDraftPanel })));

export type SettingsSectionId = 'general' | 'avatar' | 'vault' | 'connectors' | 'device' | 'models' | 'channels';

type PlatformItem = {
  id?: string;
  type?: string;
  displayName?: string;
  enabled?: boolean;
  connected?: boolean;
  status?: string;
};

type ProSyncStatusInfo = {
  contractVersion?: string;
  edition?: string;
  deploymentMode?: string;
  runtimeVersion?: string;
  schemaVersion?: number;
};

type ProSyncValidationPreview = {
  valid: boolean;
  contractVersion?: string;
  secretFindings?: string[];
  readyCredentialRefs?: string[];
  missingCredentialRefs?: string[];
  warnings?: string[];
  summary?: Record<string, number>;
};

function formatDeploymentModeLabel(mode?: string): string {
  switch (mode) {
    case 'desktop_standalone':
      return '本机';
    case 'server_desktop_pro':
      return '云端';
    case 'server_standalone':
      return '云端';
    default:
      return '标准运行';
  }
}

export function MuseSettingsModal({
  open,
  initialTab = 'general',
  onOpenChange,
  personaId,
  personaName,
  libraryId,
  connected = true,
  activeThemeId: _activeThemeId,
  onThemeChange: _onThemeChange,
  bubbleAccentId,
  bubbleAccents,
  onBubbleAccentChange,
  bubbleMode,
  setBubbleMode,
  stylePresets,
  activeStyleId,
  switchingStyle,
  onStyleChange,
  onStyleChanged,
  voiceOptions,
  fishVoiceOptions,
  fishTtsConfigured,
  grokVoiceOptions,
  grokTtsConfigured,
  geminiVoiceOptions,
  geminiTtsConfigured,
  selectedVoiceEngine,
  selectedVoiceId,
  onVoiceChange,
  autoTts,
  setAutoTts,
  desktopMode,
  startInPetMode,
  onToggleStartInPetMode,
  alwaysOnTop,
  onTogglePinWindow,
  onOpenShortcuts,
  onOpenQuickSetup,
  onOpenWardrobe,
  onDesktopInfoChange,
  onDataImported,
  onExportMarkdown,
  onOpenAdmin,
  onLogout,
  onVisualAssetUploaded,
}: {
  open: boolean;
  initialTab?: SettingsSectionId;
  onOpenChange: (open: boolean) => void;
  personaId: string;
  personaName: string;
  libraryId?: string;
  connected?: boolean;
  activeThemeId: UiThemeId;
  onThemeChange: (id: UiThemeId) => void;
  bubbleAccentId: BubbleAccentId;
  bubbleAccents: readonly BubbleAccentOption[];
  onBubbleAccentChange: (id: BubbleAccentId) => void;
  bubbleMode: boolean;
  setBubbleMode: Dispatch<SetStateAction<boolean>>;
  stylePresets: StylePreset[];
  activeStyleId: string;
  switchingStyle: boolean;
  onStyleChange: (id: string) => Promise<void> | void;
  onStyleChanged?: (id: string) => void;
  voiceOptions: Array<{ id: string; name: string }>;
  fishVoiceOptions?: Array<{ id: string; name: string }>;
  fishTtsConfigured?: boolean;
  grokVoiceOptions?: Array<{ id: string; name: string }>;
  grokTtsConfigured?: boolean;
  geminiVoiceOptions?: Array<{ id: string; name: string }>;
  geminiTtsConfigured?: boolean;
  selectedVoiceEngine: string;
  selectedVoiceId: string;
  onVoiceChange: (id: string) => Promise<void> | void;
  autoTts: boolean;
  setAutoTts: Dispatch<SetStateAction<boolean>>;
  desktopMode: boolean;
  startInPetMode: boolean;
  onToggleStartInPetMode: (enabled: boolean) => Promise<void> | void;
  alwaysOnTop: boolean;
  onTogglePinWindow: () => Promise<void> | void;
  onOpenShortcuts: () => void;
  onOpenQuickSetup: () => void;
  onOpenWardrobe: () => void;
  onDesktopInfoChange?: (info: DesktopInfo) => void;
  onDataImported?: () => Promise<void> | void;
  onExportMarkdown: () => void;
  onOpenAdmin: () => void;
  onLogout: () => Promise<void>;
  onVisualAssetUploaded?: () => void;
}) {
  const dialogRef = useRef<HTMLDialogElement | null>(null);
  const navRef = useRef<HTMLElement | null>(null);
  const uploadInputRef = useRef<HTMLInputElement | null>(null);
  const proSyncFileInputRef = useRef<HTMLInputElement | null>(null);
  const {
    mode,
    design,
    palette,
    pack,
    fontId,
    fontSize,
    densityId,
    setMode,
    setDesign,
    setPalette,
    setFont,
    setFontSize,
    setDensity,
    applyBundle,
    resetAppearance,
  } = useUiTheme();
  const [section, setSection] = useState<SettingsSectionId>(initialTab);
  const [styleDraftOpen, setStyleDraftOpen] = useState(false);
  const [usageSummary, setUsageSummary] = useState<{ calls: number; tokens: number } | null>(null);
  const [proStatus, setProStatus] = useState<ProSyncStatusInfo | null>(null);
  const [closeAction, setCurrentCloseAction] = useState('ask');
  useEffect(() => {
    if (open && desktopMode) void getCloseAction().then(setCurrentCloseAction).catch(() => setError('读取关闭偏好失败'));
  }, [open, desktopMode]);
  const [proExporting, setProExporting] = useState(false);
  const [proValidating, setProValidating] = useState(false);
  const [proImporting, setProImporting] = useState(false);
  const [cloudUrlInput, setCloudUrlInput] = useState(() => getCloudConnectionConfig().serverUrl);
  const [cloudTokenInput, setCloudTokenInput] = useState(() => getCloudConnectionConfig().token);
  const [cloudTesting, setCloudTesting] = useState(false);
  const [devUnlocked, setDevUnlocked] = useState(false);
  const [devTapCount, setDevTapCount] = useState(0);
  const isCompactMobile = typeof window !== 'undefined' && (isNativeCapacitorApp() || window.innerWidth < 768);
  const showAdvancedWorkbenchEntry = desktopMode || !isCompactMobile || devUnlocked;
  const [proPendingBundle, setProPendingBundle] = useState<Record<string, unknown> | null>(null);
  const [proValidation, setProValidation] = useState<ProSyncValidationPreview | null>(null);
  const [endpoints, setEndpoints] = useState<JsonMap[]>([]);
  const [platforms, setPlatforms] = useState<PlatformItem[]>([]);
  const [loadingTab, setLoadingTab] = useState(false);
  const [showTabSkeleton, setShowTabSkeleton] = useState(false);
  const [uploadingAvatar, setUploadingAvatar] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowTabSkeleton });
    delayed.setLoading(loadingTab);
    return () => delayed.destroy();
  }, [loadingTab]);

  useEffect(() => {
    if (!open) return;
    const navEl = navRef.current;
    if (!navEl) return;
    const stopSpring = trackDualSpringIndicator(navEl, { selector: '[aria-current="page"]' });
    const roving = createRovingTabindex(navEl, { itemSelector: 'button', orientation: 'vertical' });
    return () => {
      stopSpring();
      roving.destroy();
    };
  }, [open, section]);

  useEffect(() => {
    if (open) {
      setSection(initialTab);
      setNotice('');
      setError('');
    }
  }, [initialTab, open]);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;
    if (open) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [open]);

  const handleFeedback = useCallback((msg: string, isErr?: boolean) => {
    if (isErr) {
      setError(msg);
      setNotice('');
    } else {
      setNotice(msg);
      setError('');
    }
  }, []);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!open || !dialog) return;
    const onClose = () => onOpenChange(false);
    dialog.addEventListener('close', onClose);
    let outsideDown = false;
    const isOutside = (ev: PointerEvent) => {
      const box = dialog.firstElementChild;
      if (!box) return false;
      const r = box.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onDown = (ev: PointerEvent) => { outsideDown = isOutside(ev); };
    const onUp = (ev: PointerEvent) => {
      if (outsideDown && isOutside(ev) && dialog.open) dialog.close();
      outsideDown = false;
    };
    dialog.addEventListener('pointerdown', onDown);
    dialog.addEventListener('pointerup', onUp);
    return () => {
      dialog.removeEventListener('close', onClose);
      dialog.removeEventListener('pointerdown', onDown);
      dialog.removeEventListener('pointerup', onUp);
    };
  }, [open, onOpenChange]);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setLoadingTab(true);

    const load = async () => {
      try {
        if (section === 'models') {
          const [stats, models] = await Promise.all([
            apiRequest<JsonMap>('/api/v1/usage/stats?hours=24', { signal: controller.signal }).catch(() => null),
            apiRequest<unknown>('/api/v1/model-endpoints', { signal: controller.signal }).catch(() => null),
          ]);
          if (controller.signal.aborted) return;
          if (stats) {
            const calls = Number(stats.totalRuns ?? stats.calls ?? stats.requestCount ?? 0) || 0;
            const tokens = Number(stats.totalTokens ?? stats.tokens ?? 0) || 0;
            setUsageSummary({ calls, tokens });
          }
          if (models) setEndpoints(collectionItems<JsonMap>(models));
          else setError('无法读取模型列表，请检查连接后重试。');
        } else if (section === 'device' || section === 'general') {
          const ps = await apiRequest<ProSyncStatusInfo>('/api/v1/pro-sync/status', { signal: controller.signal }).catch(() => null);
          if (!controller.signal.aborted) setProStatus(ps);
        } else if (section === 'channels') {
          const platRes = await apiRequest<unknown>('/api/v1/platforms/runtime-status', { signal: controller.signal }).catch(() =>
            controller.signal.aborted ? null : apiRequest<unknown>('/api/v1/platforms', { signal: controller.signal }).catch(() => null),
          );
          if (!controller.signal.aborted && platRes) setPlatforms(collectionItems<PlatformItem>(platRes));
        }
      } finally {
        if (!controller.signal.aborted) setLoadingTab(false);
      }
    };

    void load();
    return () => {
      controller.abort();
    };
  }, [open, section]);

  const voiceSelectValue = selectedVoiceEngine === 'browser'
    ? 'browser'
    : selectedVoiceEngine === 'fish'
      ? `fish:${selectedVoiceId}`
      : selectedVoiceEngine === 'gemini'
        ? `gemini:${selectedVoiceId}`
        : (selectedVoiceEngine === 'grok' || selectedVoiceEngine === 'auto') &&
            grokVoiceOptions?.some((v) => v.id === selectedVoiceId)
          ? `grok:${selectedVoiceId}`
          : selectedVoiceId;

  const handleQuickUploadVisual = async (files: FileList | null) => {
    if (!files?.length || uploadingAvatar) return;
    setUploadingAvatar(true);
    setError('');
    setNotice('');
    try {
      let targetLibId = libraryId || '';
      if (!targetLibId) {
        const res = await apiRequest<{ libraryId?: string }>(`/api/v1/personas/${encodeURIComponent(personaId)}/appearance-library?namespace=default`);
        targetLibId = res.libraryId || '';
      }
      if (!targetLibId) {
        const created = await apiRequest<{ id: string }>('/api/v1/appearance-libraries?namespace=default', {
          method: 'POST',
          body: JSON.stringify({
            name: `${personaName || personaId} · 形象库`,
            sourcePersonaId: personaId,
            enabled: true,
          }),
        });
        targetLibId = created.id;
        await apiRequest(`/api/v1/personas/${encodeURIComponent(personaId)}/appearance-library?namespace=default`, {
          method: 'PUT',
          body: JSON.stringify({ libraryId: targetLibId }),
        });
      }
      const file = files[0];
      const isVideo = file.type.startsWith('video/') || /\.(mp4|webm)$/i.test(file.name);
      const fd = new FormData();
      fd.append('file', file);
      fd.append('category', isVideo ? 'motion' : 'identity');
      fd.append('isPrimary', isVideo ? 'false' : 'true');
      await apiRequest(`/api/v1/appearance-libraries/${encodeURIComponent(targetLibId)}/references`, {
        method: 'POST',
        body: fd,
      });
      setNotice(isVideo ? '已更新动态封面' : '已更新封面');
      onVisualAssetUploaded?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : '上传形象素材失败');
    } finally {
      setUploadingAvatar(false);
    }
  };

  const handleExportProBundle = async () => {
    setError('');
    setNotice('');
    setProExporting(true);
    try {
      const bundle = await apiRequest<Record<string, unknown>>('/api/v1/pro-sync/export');
      const jsonText = JSON.stringify(bundle, null, 2);
      const blob = new Blob([jsonText], { type: 'application/json;charset=utf-8' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      const day = new Date().toISOString().slice(0, 10).replace(/-/g, '');
      a.href = url;
      a.download = `erdai-pro-sync-${day}.json`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      setNotice('已导出脱敏 PRO 配置同步包（零密钥，含伴侣记忆与非密模型/策略配置）。');
    } catch (err) {
      setError(err instanceof Error ? err.message : '导出脱敏 PRO 配置包失败');
    } finally {
      setProExporting(false);
    }
  };

  const handleValidateProBundleFile = async (files: FileList | null) => {
    const file = files?.[0];
    if (!file || proValidating) return;
    setError('');
    setNotice('');
    setProValidating(true);
    setProPendingBundle(null);
    setProValidation(null);
    try {
      const text = await file.text();
      const parsed = JSON.parse(text) as Record<string, unknown>;
      const payload = (parsed && typeof parsed === 'object' && !('contractVersion' in parsed) && 'data' in parsed
        ? parsed.data
        : parsed) as Record<string, unknown>;
      const validation = await apiRequest<ProSyncValidationPreview>('/api/v1/pro-sync/validate', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setProValidation(validation);
      if (validation.valid) {
        setProPendingBundle(payload);
        setNotice('脱敏安全扫描通过，请核对下方凭据就绪状态后确认导入。');
      } else {
        setError(
          validation.secretFindings?.length
            ? `安全门禁拦截到疑似明文密钥字段：${validation.secretFindings.join(', ')}`
            : (validation.warnings?.join('；') || '配置包校验未通过'),
        );
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : '解析或校验配置包失败');
    } finally {
      setProValidating(false);
    }
  };

  const handleConfirmProImport = async () => {
    if (!proPendingBundle || proImporting) return;
    setError('');
    setNotice('');
    setProImporting(true);
    try {
      const res = await apiRequest<{ ok?: boolean; imported?: Record<string, number> }>('/api/v1/pro-sync/import', {
        method: 'POST',
        body: JSON.stringify({ bundle: proPendingBundle }),
      });
      const count = Object.values(res.imported || {}).reduce((sum, n) => sum + (Number(n) || 0), 0);
      setProPendingBundle(null);
      setProValidation(null);
      setNotice(`PRO 配置脱敏同步完成，共同步 ${count} 项记录。`);
    } catch (err) {
      setError(err instanceof Error ? err.message : '导入 PRO 配置包失败');
    } finally {
      setProImporting(false);
    }
  };

  const handleTestAndSaveCloud = async () => {
    const cleanUrl = cloudUrlInput.trim().replace(/\/+$/, '');
    const cleanToken = cloudTokenInput.trim();
    if (!cleanUrl) {
      saveCloudConnectionConfig({ serverUrl: '', token: '' });
      window.location.reload();
      return;
    }
    setCloudTesting(true);
    setError('');
    setNotice('');
    try {
      await connectCloud({ serverUrl: cleanUrl, token: cleanToken });
      setNotice('已连接云端，正在刷新…');
      window.setTimeout(() => window.location.reload(), 600);
    } catch (err) {
      setError(err instanceof Error ? err.message : '无法连通该云端地址，请检查 HTTPS/端口与令牌。');
    } finally {
      setCloudTesting(false);
    }
  };

  const navItems: Array<{ id: SettingsSectionId; label: string; icon: typeof Settings }> = [
    { id: 'general', label: '外观与聊天', icon: Settings },
    { id: 'avatar', label: '声音与陪伴', icon: Volume2 },
    { id: 'models', label: '模型与口吻', icon: Cpu },
    { id: 'device', label: '云端与设备', icon: Cloud },
    { id: 'vault', label: '隐私与密钥', icon: Lock },
    { id: 'connectors', label: '工具连接', icon: Blocks },
  ];

  const activeNav = navItems.find((n) => n.id === section) || navItems[0];

  if (!open) return null;

  return (
    <dialog ref={dialogRef} className="muse-settings-dialog" aria-label="设置">
      <div className="muse-settings-frame">
        {/* 左栏导航 */}
        <aside className="muse-settings-sidebar">
          <div className="muse-settings-sidebar-title">设置</div>
          <nav ref={navRef} className="muse-settings-nav" aria-label="设置分类">
            {navItems.map((item) => {
              const Icon = item.icon;
              return (
                <button
                  key={item.id}
                  aria-current={section === item.id ? 'page' : undefined}
                  type="button"
                  className={`muse-settings-nav-btn${section === item.id ? ' is-active' : ''}`}
                  onClick={() => {
                    setSection(item.id);
                    setNotice('');
                    setError('');
                  }}
                >
                  <Icon size={16} strokeWidth={1.85} />
                  <span>{item.label}</span>
                </button>
              );
            })}
          </nav>

          {!isCompactMobile && (
            <button type="button" className="muse-settings-nav-btn" onClick={() => { onOpenChange(false); onOpenShortcuts(); }}>
              <Keyboard size={16} /> 键盘快捷键
            </button>
          )}
          {showAdvancedWorkbenchEntry ? (
            <button
              type="button"
              className="muse-settings-nav-btn"
              style={{ marginTop: 'auto', opacity: 0.88 }}
              onClick={() => {
                onOpenChange(false);
                onOpenAdmin();
              }}
            >
              <LayoutDashboard size={15} />
              <span>高级控制台</span>
            </button>
          ) : (
            <button
              type="button"
              className="muse-settings-nav-btn"
              style={{ marginTop: 'auto', opacity: 0.55, fontSize: 12 }}
              onClick={() => {
                const next = devTapCount + 1;
                setDevTapCount(next);
                if (next >= 5) {
                  setDevUnlocked(true);
                  setNotice('已解锁临时控制台入口（深度订制建议在桌面端操作体验更佳）。');
                }
              }}
              title="高深度订制统一在桌面端使用；连点 5 次可临时开启移动应急入口"
            >
              <span>Nisoo</span>
            </button>
          )}

          {!desktopMode ? (
            <button
              type="button"
              className="muse-settings-logout"
              onClick={() => {
                onOpenChange(false);
                void onLogout();
              }}
            >
              <LogOut size={15} />
              <span>退出登录</span>
            </button>
          ) : null}
        </aside>

        {/* 右栏内容区 */}
        <div className="muse-settings-main">
          <header className="muse-settings-header">
            <h2>{activeNav.label}</h2>
            <button
              type="button"
              className="muse-icon-circle-sm"
              onClick={() => onOpenChange(false)}
              aria-label="关闭设置"
              autoFocus
            >
              <X size={16} />
            </button>
          </header>

          <div className="muse-settings-scroll" key={section}>
            {notice ? <div className="muse-settings-alert is-ok">{notice}</div> : null}
            {error ? <div className="muse-settings-alert is-err" role="alert">{error}</div> : null}

            {section === 'general' ? (
              <div className="muse-settings-stack">
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>当前角色 · {personaName || '未选择角色'}</strong>
                      {proStatus?.deploymentMode && <small>{formatDeploymentModeLabel(proStatus.deploymentMode)}</small>}
                    </div>
                    <span className={`muse-pill-badge${connected ? ' is-ok' : ''}`}>
                      {connected ? '已连接' : '离线'}
                    </span>
                  </div>
                </div>

                <div className="muse-settings-group-label">外观</div>
                <div className="muse-settings-card">
                  <div className="muse-appearance-inline">
                    <UiAppearancePicker
                      inline
                      mode={mode}
                      design={design}
                      palette={palette}
                      pack={pack}
                      font={fontId}
                      fontSize={fontSize}
                      density={densityId}
                      adaptivePreview
                      showMoreBundles
                      showReset
                      onModeChange={setMode}
                      onBundleSelect={applyBundle}
                      onDesignChange={setDesign}
                      onPaletteChange={setPalette}
                      onFontChange={setFont}
                      onFontSizeChange={setFontSize}
                      onDensityChange={setDensity}
                      onReset={resetAppearance}
                    />
                  </div>

                  <span className="muse-settings-divider" />

                  <div className="muse-settings-card-row">
                    <span>聊天气泡颜色</span>
                    <div className="muse-swatch-row" role="group" aria-label="气泡颜色选择">
                      {bubbleAccents.map((item) => (
                        <button
                          key={item.id}
                          type="button"
                          className={`muse-swatch-dot${bubbleAccentId === item.id ? ' is-active' : ''}`}
                          style={{ backgroundColor: item.swatch }}
                          onClick={() => onBubbleAccentChange(item.id)}
                          title={item.label}
                          aria-label={`气泡颜色：${item.label}`}
                          aria-pressed={bubbleAccentId === item.id}
                        />
                      ))}
                    </div>
                  </div>

                  <span className="muse-settings-divider" />

                  <label className="muse-settings-card-row is-clickable">
                    <div>
                      <strong>自然分段气泡</strong>
                      <small>长回复分成几条发送</small>
                    </div>
                    <input
                      type="checkbox"
                      checked={bubbleMode}
                      onChange={(e) => setBubbleMode(e.target.checked)}
                    />
                  </label>
                </div>
              </div>
            ) : null}

            {section === 'models' ? (
              <div className="muse-settings-stack">
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>对话模型</strong>
                      <small>支持云端模型和本地 Ollama</small>
                    </div>
                    <button
                      type="button"
                      className="muse-primary-pill-sm"
                      onClick={() => {
                        onOpenChange(false);
                        onOpenQuickSetup();
                      }}
                    >
                      连接模型
                    </button>
                  </div>
                </div>

                <details className="muse-settings-stack">
                  <summary className="muse-settings-group-label">Pro / 高级：语音与记忆槽位、预算（展开配置）</summary>
                  <VoiceRouteSettings key={`stt-${personaId}`} slot="stt" personaId={personaId} name={personaName} />
                  <VoiceRouteSettings key={`tts-${personaId}`} slot="tts" personaId={personaId} name={personaName} />
                  <MemorySlotAndBudgetSettings personaId={personaId} />
                </details>
                <div className="muse-settings-group-label">说话风格</div>
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <span>当前对话口吻</span>
                    <select
                      className="muse-native-select"
                      value={activeStyleId}
                      disabled={switchingStyle}
                      onChange={(e) => void onStyleChange(e.target.value)}
                    >
                      {stylePresets.map((preset) => (
                        <option key={preset.id} value={preset.id}>
                          {preset.name}
                        </option>
                      ))}
                    </select>
                  </div>
                  <span className="muse-settings-divider" />
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>自定义口吻</strong>
                      <small>调整句长、语气词和口头禅，取消时保留原风格</small>
                    </div>
                    <button
                      type="button"
                      className="muse-soft-pill-sm"
                      onClick={() => setStyleDraftOpen((prev) => !prev)}
                    >
                      {styleDraftOpen ? '收起编辑器' : '编辑口吻'}
                    </button>
                  </div>
                  {styleDraftOpen ? (
                    <>
                      <span className="muse-settings-divider" />
                      <Suspense fallback={null}>
                        <ReplyStyleDraftPanel
                          activeStyleId={activeStyleId}
                          onStyleChanged={(id) => {
                            onStyleChanged?.(id);
                          }}
                          onClose={() => setStyleDraftOpen(false)}
                        />
                      </Suspense>
                    </>
                  ) : null}
                </div>

                <details className="muse-settings-stack">
                  <summary className="muse-settings-group-label">使用情况与已配置端点（展开查看）</summary>
                <div className="muse-settings-group-label">使用情况（最近 24 小时）</div>
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>对话与任务运行</strong>
                      <small>
                        {usageSummary
                          ? `调用 ${usageSummary.calls} 次 · 累计 ${usageSummary.tokens.toLocaleString()} tokens`
                          : '暂无用量数据'}
                      </small>
                    </div>
                  </div>
                </div>

                <div className="muse-settings-group-label" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
                  <span>已配置模型端点 ({endpoints.length})</span>
                  <button
                    type="button"
                    className="muse-soft-pill-sm"
                    onClick={() => {
                      onOpenChange(false);
                      onOpenAdmin();
                    }}
                  >
                    在控制台完整管理
                  </button>
                </div>
                <div className="muse-settings-card">
                  {showTabSkeleton && !endpoints.length ? (
                    <UiSkeleton lines={3} />
                  ) : endpoints.length ? (
                    endpoints.slice(0, 6).map((ep, idx) => (
                      <div key={String(ep.id || idx)} className="muse-settings-list-row">
                        <div>
                          <strong>{String(ep.model || ep.id || '未命名模型')}</strong>
                          <small>{String(ep.provider || 'openai')} · {ep.enabled === false ? '已停用' : '启用中'}</small>
                        </div>
                        <span className={`muse-pill-badge${ep.enabled !== false ? ' is-ok' : ''}`}>
                          {ep.enabled !== false ? '可用' : '停用'}
                        </span>
                      </div>
                    ))
                  ) : !loadingTab ? (
                    <UiEmptyState illustration="empty" title="尚未连接模型" description="点击上方连接模型或前往控制台添加。" />
                  ) : null}
                </div>
                </details>
              </div>
            ) : null}

            {section === 'vault' ? (
              <div className="muse-settings-stack">
                <LocalPrivacyCard />
                <Suspense fallback={null}>
                  <VaultSection onFeedback={handleFeedback} />
                </Suspense>
              </div>
            ) : null}

            {section === 'connectors' ? (
              <Suspense fallback={null}>
                <ConnectorsSection
                  onJumpVault={() => setSection('vault')}
                  onFeedback={handleFeedback}
                />
              </Suspense>
            ) : null}

            {section === 'channels' ? (
              <div className="muse-settings-stack">
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>聊天渠道</strong>
                      <small>各渠道共用角色和记忆</small>
                    </div>
                    <button
                      type="button"
                      className="muse-soft-pill-sm"
                      onClick={() => {
                        onOpenChange(false);
                        onOpenAdmin();
                      }}
                    >
                      接入渠道
                    </button>
                  </div>
                </div>

                <div className="muse-settings-group-label">已配置渠道实例 ({platforms.length})</div>
                <div className="muse-settings-card">
                  {showTabSkeleton && !platforms.length ? (
                    <UiSkeleton lines={2} />
                  ) : platforms.length ? (
                    platforms.map((p, idx) => {
                      const online = Boolean(p.connected || p.status === 'connected' || p.enabled);
                      return (
                        <div key={p.id || idx} className="muse-settings-list-row">
                          <div>
                            <strong>{p.displayName || p.type || p.id || '消息渠道'}</strong>
                            <small>{p.type || 'channel'} · {p.status || (p.enabled ? '已启用' : '未启用')}</small>
                          </div>
                          <span className={`muse-pill-badge${online ? ' is-ok' : ''}`}>
                            {online ? <><Check size={11} /> 在线</> : '未连接'}
                          </span>
                        </div>
                      );
                    })
                  ) : (
                    <p className="muse-muted-hint">可接入 QQ、飞书、Telegram 和 Discord</p>
                  )}
                </div>
              </div>
            ) : null}

            {section === 'avatar' ? (
              <div className="muse-settings-stack">
                <div className="muse-settings-group-label">{personaName ? `${personaName}的形象` : '角色形象'}</div>
                <div className="muse-settings-card">
                  <input
                    ref={uploadInputRef}
                    type="file"
                    accept="image/png,image/jpeg,image/webp,video/mp4,video/webm"
                    hidden
                    onChange={(e) => {
                      void handleQuickUploadVisual(e.target.files);
                      e.target.value = '';
                    }}
                  />
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>角色封面</strong>
                      <small>支持 PNG、WebP、MP4 和 WebM</small>
                    </div>
                    <button
                      type="button"
                      className="muse-primary-pill-sm"
                      disabled={uploadingAvatar}
                      onClick={() => uploadInputRef.current?.click()}
                    >
                      <Upload size={14} /> {uploadingAvatar ? '上传中…' : '选择文件'}
                    </button>
                  </div>
                  <span className="muse-settings-divider" />
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>动作与 Live2D</strong>
                      <small>设置动作或导入模型</small>
                    </div>
                    <button
                      type="button"
                      className="muse-soft-pill-sm"
                      onClick={() => {
                        onOpenChange(false);
                        onOpenWardrobe();
                      }}
                    >
                      <Shirt size={14} /> 打开 Live2D
                    </button>
                  </div>
                </div>

                <div className="muse-settings-group-label">语音</div>
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <span>伴侣音色</span>
                    <select
                      className="muse-native-select"
                      value={voiceSelectValue}
                      onChange={(e) => void onVoiceChange(e.target.value)}
                    >
                      <option value="browser">浏览器默认语音</option>
                      {fishTtsConfigured && fishVoiceOptions?.length ? (
                        fishVoiceOptions.map((v) => (
                          <option key={`fish:${v.id}`} value={`fish:${v.id}`}>Fish S3 · {v.name}</option>
                        ))
                      ) : null}
                      {voiceOptions.map((v) => (
                        <option key={v.id} value={v.id}>{v.name}</option>
                      ))}
                      {grokTtsConfigured && grokVoiceOptions?.length ? (
                        grokVoiceOptions.map((v) => (
                          <option key={`grok:${v.id}`} value={`grok:${v.id}`}>Grok · {v.name}</option>
                        ))
                      ) : null}
                      {geminiTtsConfigured && geminiVoiceOptions?.length ? (
                        geminiVoiceOptions.map((v) => (
                          <option key={`gemini:${v.id}`} value={`gemini:${v.id}`}>Gemini · {v.name}</option>
                        ))
                      ) : null}
                    </select>
                  </div>
                  <span className="muse-settings-divider" />
                  <label className="muse-settings-card-row is-clickable">
                    <div>
                      <strong>自动朗读回复</strong>
                    </div>
                    <input
                      type="checkbox"
                      checked={autoTts}
                      onChange={(e) => setAutoTts(e.target.checked)}
                    />
                  </label>
                </div>
              </div>
            ) : null}

            {section === 'device' ? (
              <div className="muse-settings-stack">
                {!desktopMode ? (
                  <>
                    <div className="muse-settings-group-label">连接云端</div>
                    <div className="muse-settings-card muse-vault-form">
                      <label>
                        <span>云端服务地址</span>
                        <input
                          type="url"
                          value={cloudUrlInput}
                          onChange={(e) => { setCloudUrlInput(e.target.value); setCloudTokenInput(''); }}
                          placeholder="https://nisoo.example.com"
                        />
                      </label>
                      <label>
                        <span>访问令牌（仅存本机）</span>
                        <input
                          type="password"
                          autoComplete="new-password"
                          value={cloudTokenInput}
                          onChange={(e) => setCloudTokenInput(e.target.value)}
                          placeholder="输入管理员密钥"
                        />
                      </label>
                      <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
                        <button
                          type="button"
                          className="muse-primary-pill-sm"
                          disabled={cloudTesting}
                          onClick={() => void handleTestAndSaveCloud()}
                        >
                          <Cloud size={13} /> {cloudTesting ? '连接中…' : '测试并连接'}
                        </button>
                      </div>
                    </div>
                  </>
                ) : null}

                {desktopMode ? (
                  <>
                    <div className="muse-settings-group-label">桌面端体验</div>
                    <div className="muse-settings-card">
                      <label className="muse-settings-card-row is-clickable">
                        <span>点击关闭按钮时</span>
                        <select
                          className="muse-native-select"
                          aria-label="点击关闭按钮时"
                          value={closeAction}
                          onChange={(event) => {
                            const next = event.target.value;
                            void setCloseAction(next).then(() => setCurrentCloseAction(next)).catch(() => setError('保存关闭偏好失败'));
                          }}
                        >
                          <option value="ask">每次询问</option>
                          <option value="tray">隐藏到托盘</option>
                          <option value="quit">退出程序</option>
                        </select>
                      </label>
                      <span className="muse-settings-divider" />
                      <label className="muse-settings-card-row is-clickable">
                        <div>
                          <strong>窗口始终置顶</strong>
                        </div>
                        <input
                          type="checkbox"
                          checked={alwaysOnTop}
                          onChange={() => void onTogglePinWindow()}
                        />
                      </label>
                      <span className="muse-settings-divider" />
                      <label className="muse-settings-card-row is-clickable">
                        <div>
                          <strong>启动时显示桌宠</strong>
                          <small>鼠标悬停可展开输入框</small>
                        </div>
                        <input
                          type="checkbox"
                          checked={startInPetMode}
                          onChange={(e) => void onToggleStartInPetMode(e.target.checked)}
                        />
                      </label>
                      <span className="muse-settings-divider" />
                      <div className="muse-settings-card-row">
                        <span>本地数据目录</span>
                        <button type="button" className="muse-soft-pill-sm" onClick={() => void openDesktopDataDir()}>
                          <FolderOpen size={13} /> 打开目录
                        </button>
                      </div>
                    </div>
                  </>
                ) : null}

                <Suspense fallback={null}>
                  <DesktopDevicePanel
                    desktopMode={desktopMode}
                    onCloseModal={() => onOpenChange(false)}
                    onDesktopInfoChange={onDesktopInfoChange}
                    onDataImported={onDataImported}
                    onFeedback={handleFeedback}
                  />
                </Suspense>

                <details className="muse-settings-stack">
                  <summary className="muse-settings-group-label">配置备份、迁移与对话记录（展开查看）</summary>
                <div className="muse-settings-group-label">配置备份与迁移</div>
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>数据位置 · {formatDeploymentModeLabel(proStatus?.deploymentMode)}</strong>
                    </div>
                    <span className="muse-pill-badge is-ok">
                      <ShieldCheck size={11} /> 不含密钥
                    </span>
                  </div>
                  <span className="muse-settings-divider" />
                  <input
                    ref={proSyncFileInputRef}
                    type="file"
                    accept=".json,application/json"
                    hidden
                    onChange={(e) => {
                      void handleValidateProBundleFile(e.target.files);
                      e.target.value = '';
                    }}
                  />
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>配置迁移</strong>
                      <small>含记忆、人设和模型配置，请妥善保管</small>
                    </div>
                    <div className="muse-inline-btn-pair">
                      <button
                        type="button"
                        className="muse-soft-pill-sm"
                        disabled={proExporting}
                        onClick={() => void handleExportProBundle()}
                      >
                        <Download size={13} /> {proExporting ? '导出中…' : '导出同步包'}
                      </button>
                      <button
                        type="button"
                        className="muse-primary-pill-sm"
                        disabled={proValidating}
                        onClick={() => proSyncFileInputRef.current?.click()}
                      >
                        <Upload size={13} /> {proValidating ? '校验中…' : '校验并导入'}
                      </button>
                    </div>
                  </div>
                  {proValidation ? (
                    <>
                      <span className="muse-settings-divider" />
                      <div style={{ display: 'grid', gap: 6, fontSize: 12, color: 'var(--muted)' }}>
                        <div>
                          校验结果：{proValidation.valid ? '通过' : '未通过'}
                          {proValidation.missingCredentialRefs?.length
                            ? ` · 待补充凭据键：${proValidation.missingCredentialRefs.join(', ')}`
                            : ' · 所需凭据环境变量已就绪'}
                        </div>
                        {proPendingBundle && proValidation.valid ? (
                          <div>
                            <button
                              type="button"
                              className="muse-primary-pill-sm"
                              disabled={proImporting}
                              onClick={() => void handleConfirmProImport()}
                            >
                              {proImporting ? '导入中…' : '确认合并'}
                            </button>
                          </div>
                        ) : null}
                      </div>
                    </>
                  ) : null}
                </div>

                <div className="muse-settings-group-label">对话记录</div>
                <div className="muse-settings-card">
                  <div className="muse-settings-card-row">
                    <div>
                      <strong>当前对话</strong>
                    </div>
                    <button type="button" className="muse-soft-pill-sm" onClick={onExportMarkdown}>
                      导出 Markdown
                    </button>
                  </div>
                </div>
                </details>
              </div>
            ) : null}
          </div>
        </div>
      </div>
    </dialog>
  );
}
