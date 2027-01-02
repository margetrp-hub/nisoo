import { VoiceRouteSettings } from './VoiceRouteSettings';
import { MemorySlotAndBudgetSettings } from './MemorySlotAndBudgetSettings';
import { UnifiedTokenPoolPanel } from './UnifiedTokenPoolPanel';
import { DesktopWindowControls } from './DesktopWindowControls';
import { NisooSelect } from './NisooSelect';
import '../styles/nisoo-settings.css';
import { createRovingTabindex } from '@ai-design-system/effects';
import {
  UiPopconfirm,
  UiShortcutKey,
  UiTabs,
} from '@ai-design-system/react';
import {
  ArrowLeft,
  BarChart3,
  Blocks,
  Bot,
  Brain,
  Check,
  ChevronRight,
  Cloud,
  GitBranch,
  HardDrive,
  Keyboard,
  Lock,
  LogOut,
  Bell,
  Palette,
  RotateCcw,
  Search,
  Server,
  Settings,
  Shield,
  Sparkles,
  Terminal,
  Upload,
  UserRound,
  Volume2,
  X,
} from 'lucide-react';
import { lazy, Suspense, type Dispatch, type SetStateAction, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  apiRequest,
  getCloudConnectionConfig,
  saveCloudConnectionConfig,
  connectCloud,
  type JsonMap,
} from '../lib/api';
import { getCloseAction, setCloseAction, type DesktopInfo } from '../lib/desktopBridge';
import { useUiTheme, type BubbleAccentId, type BubbleAccentOption, type UiThemeId } from '../theme';
import type { StylePreset } from './chat/types';

const ConnectorsSection = lazy(() => import('./ConnectorsSection').then((m) => ({ default: m.ConnectorsSection })));
const VaultSection = lazy(() => import('./VaultSection').then((m) => ({ default: m.VaultSection })));
const ChatChannelsPanel = lazy(() => import('./ChatChannelsPanel').then((m) => ({ default: m.ChatChannelsPanel })));
const OfficialAccountsPanel = lazy(() => import('./OfficialAccountsPanel').then((m) => ({ default: m.OfficialAccountsPanel })));
const NativeBotsPanel = lazy(() => import('./NativeBotsPanel').then((m) => ({ default: m.NativeBotsPanel })));
const NisooGuardrailsPanel = lazy(() => import('./NisooGuardrailsPanel').then((m) => ({ default: m.NisooGuardrailsPanel })));
const DesktopDevicePanel = lazy(() => import('./DesktopDevicePanel').then((m) => ({ default: m.DesktopDevicePanel })));
const ReplyStyleDraftPanel = lazy(() => import('./ReplyStyleDraftPanel').then((m) => ({ default: m.ReplyStyleDraftPanel })));

import {
  ALL_NAV_ITEMS,
  FONT_SIZE_OPTIONS,
  SETTINGS_NAV_GROUPS,
  formatDeploymentModeLabel,
  normalizeSectionId,
  type CanonicalSectionId,
  type ProSyncStatusInfo,
  type SettingsSectionId,
} from './settings/settingsCatalog';
import { SettingsAppearanceSection } from './settings/SettingsAppearanceSection';
import { SettingsShortcutsSection } from './settings/SettingsShortcutsSection';
import { SettingsStorageSection } from './settings/SettingsStorageSection';

export type { SettingsSectionId };

export function NisooSettingsModal({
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
  onOpenShortcuts: _onOpenShortcuts,
  onOpenQuickSetup,
  onOpenWardrobe,
  onOpenRoleGallery,
  onDesktopInfoChange,
  onDataImported,
  onExportMarkdown,
  onLogout,
  onVisualAssetUploaded,
  activeProjectId = '',
  onDispatchToolboxPrompt,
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
  onOpenRoleGallery?: () => void;
  onDesktopInfoChange?: (info: DesktopInfo) => void;
  onDataImported?: () => Promise<void> | void;
  onExportMarkdown: () => void;
  onLogout: () => Promise<void>;
  onVisualAssetUploaded?: () => void;
  activeProjectId?: string;
  onDispatchToolboxPrompt?: (prompt: string) => void;
}) {
  const navRef = useRef<HTMLElement | null>(null);
  const uploadInputRef = useRef<HTMLInputElement | null>(null);
  const {
    mode,
    design,
    palette,
    pack,
    fontSize,
    densityId,
    desktopLayout,
    motionMode,
    setMode,
    setFontSize,
    setDensity,
    setDesktopLayout,
    setMotionMode,
    applyBundle,
    resetAppearance,
  } = useUiTheme();
  const [section, setSection] = useState<CanonicalSectionId>(() => normalizeSectionId(initialTab));
  const [searchQuery, setSearchQuery] = useState('');
  const [styleDraftOpen, setStyleDraftOpen] = useState(false);
  const [voiceAdvOpen, setVoiceAdvOpen] = useState(false);
  const [usageSummary, setUsageSummary] = useState<{ calls: number; tokens: number } | null>(null);
  const [proStatus, setProStatus] = useState<ProSyncStatusInfo | null>(null);
  const [closeAction, setCurrentCloseAction] = useState('ask');
  const [cloudUrlInput, setCloudUrlInput] = useState(() => getCloudConnectionConfig().serverUrl);
  const [cloudTokenInput, setCloudTokenInput] = useState(() => getCloudConnectionConfig().token);
  const [cloudTesting, setCloudTesting] = useState(false);
  const [uploadingAvatar, setUploadingAvatar] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    if (open && desktopMode) {
      void getCloseAction().then(setCurrentCloseAction).catch(() => setError('读取关闭偏好失败'));
    }
  }, [open, desktopMode]);

  useEffect(() => {
    if (!open) return;
    const navEl = navRef.current;
    if (!navEl) return;
    const roving = createRovingTabindex(navEl, { itemSelector: 'button.nisoo-settings-nav-btn', orientation: 'vertical' });
    return () => roving.destroy();
  }, [open, section, searchQuery]);

  useEffect(() => {
    if (open) {
      setSection(normalizeSectionId(initialTab));
      setSearchQuery('');
      setNotice('');
      setError('');
    }
  }, [initialTab, open]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key !== 'Escape' || ev.defaultPrevented) return;
      if (document.querySelector('.ui-popconfirm, .ui-popover, .ui-dialog[open], dialog[open]')) return;
      ev.preventDefault();
      onOpenChange(false);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onOpenChange]);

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
    if (!open) return;
    const controller = new AbortController();

    const load = async () => {
      if (section === 'usage') {
        const stats = await apiRequest<JsonMap>('/api/v1/usage/stats?hours=24', { signal: controller.signal }).catch(() => null);
        if (controller.signal.aborted) return;
        if (stats) {
          const calls = Number(stats.totalRuns ?? stats.calls ?? stats.requestCount ?? 0) || 0;
          const tokens = Number(stats.totalTokens ?? stats.tokens ?? 0) || 0;
          setUsageSummary({ calls, tokens });
        }
      }
      if (section === 'general' || section === 'storage' || section === 'device') {
        const ps = await apiRequest<ProSyncStatusInfo>('/api/v1/pro-sync/status', { signal: controller.signal }).catch(() => null);
        if (!controller.signal.aborted && ps) setProStatus(ps);
      }
    };

    void load();
    return () => controller.abort();
  }, [open, section]);

  const filteredGroups = useMemo(() => {
    const needle = searchQuery.trim().toLowerCase();
    if (!needle) return SETTINGS_NAV_GROUPS;
    return SETTINGS_NAV_GROUPS.map((group) => ({
      ...group,
      items: group.items.filter((item) =>
        `${item.label} ${item.subtitle} ${item.keywords} ${group.group}`.toLowerCase().includes(needle),
      ),
    })).filter((g) => g.items.length > 0);
  }, [searchQuery]);

  const activeNav = useMemo(
    () => ALL_NAV_ITEMS.find((n) => n.id === section) || ALL_NAV_ITEMS[0],
    [section],
  );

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

  const appVersion = proStatus?.runtimeVersion || '2027.101.1';
  const displayPartnerName = (personaName || 'Nisoo').trim();
  const personaInitial = Array.from(displayPartnerName)[0] || 'N';

  if (!open) return null;

  return (
    <div className="nisoo-settings-dialog is-fullpage" role="dialog" aria-modal="true" aria-label="设置">
      <div className="nisoo-settings-frame is-fullpage">
        {/* 左侧分组导航（纯单名词 4 组 17 项，零「与」字拼接） */}
        <aside className="nisoo-settings-sidebar">
          <div className="nisoo-settings-sidebar-top" data-tauri-drag-region="">
            <button
              type="button"
              className="nisoo-settings-back-btn"
              onClick={() => onOpenChange(false)}
              autoFocus
            >
              <ArrowLeft size={15} strokeWidth={2} />
              <span>返回应用</span>
            </button>
          </div>

          <div className="nisoo-settings-search-wrap">
            <Search size={14} className="nisoo-settings-search-ico" aria-hidden="true" />
            <input
              type="search"
              className="nisoo-settings-search-input"
              aria-label="搜索设置"
              placeholder="搜索设置…"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                if (e.key === 'Escape' && searchQuery) {
                  e.preventDefault();
                  e.stopPropagation();
                  setSearchQuery('');
                } else if (e.key === 'Enter' && filteredGroups[0]?.items[0]) {
                  e.preventDefault();
                  setSection(filteredGroups[0].items[0].id);
                }
              }}
            />
            {searchQuery ? (
              <button
                type="button"
                className="nisoo-settings-search-clear"
                onClick={() => setSearchQuery('')}
                aria-label="清空搜索"
              >
                <X size={12} />
              </button>
            ) : null}
          </div>

          <nav ref={navRef} className="nisoo-settings-nav" aria-label="设置分类">
            {filteredGroups.length > 0 ? (
              filteredGroups.map((grp) => (
                <div key={grp.group} className="nisoo-settings-nav-group">
                  <div className="nisoo-settings-nav-group-label">{grp.group}</div>
                  {grp.items.map((item) => {
                    const Icon = item.icon;
                    const active = section === item.id;
                    return (
                      <button
                        key={item.id}
                        aria-current={active ? 'page' : undefined}
                        type="button"
                        className={`nisoo-settings-nav-btn${active ? ' is-active' : ''}`}
                        onClick={() => {
                          setSection(item.id);
                          setNotice('');
                          setError('');
                        }}
                      >
                        <Icon size={15.5} strokeWidth={1.85} />
                        <span>{item.label}</span>
                      </button>
                    );
                  })}
                </div>
              ))
            ) : (
              <div className="nisoo-settings-search-empty">
                <span>未找到匹配「{searchQuery}」的设置</span>
                <button type="button" className="nisoo-soft-pill-sm" onClick={() => setSearchQuery('')}>
                  清空筛选
                </button>
              </div>
            )}
          </nav>

          <div className="nisoo-settings-sidebar-foot">
            <div className="nisoo-settings-account-row" title={`Nisoo v${appVersion}`}>
              <span className="nisoo-settings-account-av" aria-hidden="true">{personaInitial}</span>
              <span className="nisoo-settings-account-meta">
                <strong>{displayPartnerName} · Nisoo</strong>
                <small className="tabular-nums">v{appVersion}</small>
              </span>
            </div>

            {!desktopMode ? (
              <UiPopconfirm
                tone="danger"
                title="确定退出当前登录？"
                description="退出后需要重新输入管理员口令或令牌访问。"
                confirmLabel="退出登录"
                cancelLabel="取消"
                onConfirm={() => {
                  onOpenChange(false);
                  void onLogout();
                }}
                trigger={
                  <button
                    type="button"
                    className="nisoo-settings-logout"
                  >
                    <LogOut size={14} />
                    <span>退出登录</span>
                  </button>
                }
              />
            ) : null}
          </div>
        </aside>

        {/* 右侧全宽大画布（1 组归于 1 框 + 单名词分节标题 + 高级设置 > 渐进披露） */}
        <div className="nisoo-settings-main">
          <div className="nisoo-settings-topbar" data-tauri-drag-region="">
            <span className="nisoo-settings-topbar-spacer" />
            {desktopMode ? <DesktopWindowControls /> : null}
          </div>

          <div className="nisoo-settings-scroll" key={section}>
            <div className="nisoo-settings-canvas">
              <header className="nisoo-settings-page-head">
                <h1>{activeNav.label}</h1>
                <p>{activeNav.subtitle}</p>
              </header>

              {notice ? <div className="nisoo-settings-alert is-ok" role="status">{notice}</div> : null}
              {error ? <div className="nisoo-settings-alert is-err" role="alert">{error}</div> : null}

              {/* 1. 常规 */}
              {section === 'general' ? (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label">对话</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>当前主控 · {displayPartnerName}</strong>
                        <small>{formatDeploymentModeLabel(proStatus?.deploymentMode)}</small>
                      </div>
                      <span className={`nisoo-pill-badge${connected ? ' is-ok' : ''}`}>
                        {connected ? '已连接' : '离线'}
                      </span>
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>自然分段气泡</strong>
                        <small>长回复拆分成多条自然气泡依次发出</small>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={bubbleMode}
                        className={`nisoo-tp-toggle${bubbleMode ? ' is-on' : ''}`}
                        onClick={() => setBubbleMode((v) => !v)}
                        aria-label="自然分段气泡"
                      >
                        <span />
                      </button>
                    </div>
                  </div>

                  {desktopMode ? (
                    <>
                      <div className="nisoo-settings-group-label">应用</div>
                      <div className="nisoo-settings-card">
                        <div className="nisoo-settings-card-row">
                          <div>
                            <strong>点击关闭按钮时</strong>
                            <small>选择隐藏到系统托盘或直接退出程序</small>
                          </div>
                          <NisooSelect
                            size="sm"
                            align="end"
                            className="nisoo-settings-select"
                            ariaLabel="点击关闭按钮时"
                            value={closeAction}
                            onChange={(next) => {
                              void setCloseAction(next)
                                .then(() => setCurrentCloseAction(next))
                                .catch(() => setError('保存关闭偏好失败'));
                            }}
                            options={[
                              { value: 'ask', label: '每次询问' },
                              { value: 'tray', label: '隐藏到托盘' },
                              { value: 'quit', label: '退出程序' },
                            ]}
                          />
                        </div>
                        <span className="nisoo-settings-divider" />
                        <div className="nisoo-settings-card-row">
                          <div>
                            <strong>窗口始终置顶</strong>
                            <small>保持 Nisoo 浮在其他应用窗口之上</small>
                          </div>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={alwaysOnTop}
                            className={`nisoo-tp-toggle${alwaysOnTop ? ' is-on' : ''}`}
                            onClick={() => void onTogglePinWindow()}
                            aria-label="窗口始终置顶"
                          >
                            <span />
                          </button>
                        </div>
                        <span className="nisoo-settings-divider" />
                        <div className="nisoo-settings-card-row">
                          <div>
                            <strong>启动时显示桌宠</strong>
                            <small>以迷你陪伴形态启动，鼠标悬停可展开输入框</small>
                          </div>
                          <button
                            type="button"
                            role="switch"
                            aria-checked={startInPetMode}
                            className={`nisoo-tp-toggle${startInPetMode ? ' is-on' : ''}`}
                            onClick={() => void onToggleStartInPetMode(!startInPetMode)}
                            aria-label="启动时显示桌宠"
                          >
                            <span />
                          </button>
                        </div>
                      </div>
                    </>
                  ) : null}

                  <div className="nisoo-settings-group-label">版本</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>应用版本</strong>
                        <small>Nisoo Desktop · Rust / Tauri 2 + Go 内核</small>
                      </div>
                      <span className="tabular-nums" style={{ fontSize: 13, color: 'var(--nisoo-text-secondary, var(--muted))' }}>
                        {appVersion}
                      </span>
                    </div>
                  </div>
                </div>
              ) : null}

              {/* 2. 外观（全宽 720px 编排：主题 / 排版 / 工作台，彻底替换 320px 窄浮层） */}
              {section === 'appearance' ? (
                <SettingsAppearanceSection
                  mode={mode}
                  setMode={setMode}
                  fontSize={fontSize}
                  setFontSize={setFontSize}
                  densityId={densityId}
                  setDensity={setDensity}
                  desktopLayout={desktopLayout}
                  setDesktopLayout={setDesktopLayout}
                  motionMode={motionMode}
                  setMotionMode={setMotionMode}
                  design={design}
                  palette={palette}
                  pack={pack}
                  applyBundle={applyBundle}
                  resetAppearance={resetAppearance}
                  bubbleAccentId={bubbleAccentId}
                  bubbleAccents={bubbleAccents}
                  onBubbleAccentChange={onBubbleAccentChange}
                />
              ) : null}

              {/* 3. 形象 */}
              {section === 'avatar' ? (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label">形象</div>
                  <div className="nisoo-settings-card">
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
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>{displayPartnerName} · 2.5D 形象</strong>
                        <small>切换官方精调 2.5D 成品、管理表情包或上传自定义封面</small>
                      </div>
                      <div className="nisoo-inline-btn-pair">
                        <button
                          type="button"
                          className="nisoo-soft-pill-sm"
                          disabled={uploadingAvatar}
                          onClick={() => uploadInputRef.current?.click()}
                        >
                          <Upload size={13} /> {uploadingAvatar ? '上传中…' : '上传封面'}
                        </button>
                        <button
                          type="button"
                          className="nisoo-primary-pill-sm"
                          onClick={() => {
                            onOpenChange(false);
                            if (onOpenRoleGallery) {
                              onOpenRoleGallery();
                            } else {
                              onOpenWardrobe();
                            }
                          }}
                        >
                          <Sparkles size={13} /> 选择 2.5D 形象
                        </button>
                      </div>
                    </div>
                  </div>

                  <div className="nisoo-settings-group-label">口吻</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>对话口吻</strong>
                        <small>控制回复句长、语气词与陪伴温度</small>
                      </div>
                      <NisooSelect
                        size="sm"
                        align="end"
                        className="nisoo-settings-select"
                        ariaLabel="对话口吻"
                        value={activeStyleId}
                        disabled={switchingStyle}
                        onChange={(next) => void onStyleChange(next)}
                        options={stylePresets.map((preset) => ({
                          value: preset.id,
                          label: preset.name,
                        }))}
                      />
                    </div>
                  </div>

                  <button
                    type="button"
                    className={`nisoo-settings-adv-link${styleDraftOpen ? ' is-open' : ''}`}
                    aria-expanded={styleDraftOpen}
                    onClick={() => setStyleDraftOpen((v) => !v)}
                  >
                    <span>高级设置</span>
                    <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
                  </button>

                  {styleDraftOpen ? (
                    <div className="nisoo-settings-card nisoo-settings-adv-panel">
                      <Suspense fallback={null}>
                        <ReplyStyleDraftPanel
                          activeStyleId={activeStyleId}
                          onStyleChanged={(id) => onStyleChanged?.(id)}
                          onClose={() => setStyleDraftOpen(false)}
                        />
                      </Suspense>
                    </div>
                  ) : null}
                </div>
              ) : null}

              {/* 4. 语音 */}
              {section === 'voice' ? (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label">音色</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>伴侣音色</strong>
                        <small>语音通话与朗读回复使用的声音</small>
                      </div>
                      <NisooSelect
                        size="sm"
                        align="end"
                        className="nisoo-settings-select"
                        ariaLabel="伴侣音色"
                        value={voiceSelectValue}
                        onChange={(next) => void onVoiceChange(next)}
                        options={[
                          { value: 'browser', label: '浏览器默认语音' },
                          ...(fishTtsConfigured && fishVoiceOptions?.length
                            ? fishVoiceOptions.map((v) => ({ value: `fish:${v.id}`, label: `Fish S3 · ${v.name}` }))
                            : []),
                          ...voiceOptions.map((v) => ({ value: v.id, label: v.name })),
                          ...(grokTtsConfigured && grokVoiceOptions?.length
                            ? grokVoiceOptions.map((v) => ({ value: `grok:${v.id}`, label: `Grok · ${v.name}` }))
                            : []),
                          ...(geminiTtsConfigured && geminiVoiceOptions?.length
                            ? geminiVoiceOptions.map((v) => ({ value: `gemini:${v.id}`, label: `Gemini · ${v.name}` }))
                            : []),
                        ]}
                      />
                    </div>
                    <span className="nisoo-settings-divider" />
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>自动朗读回复</strong>
                        <small>收到新回复时自动播放语音</small>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={autoTts}
                        className={`nisoo-tp-toggle${autoTts ? ' is-on' : ''}`}
                        onClick={() => setAutoTts((v) => !v)}
                        aria-label="自动朗读回复"
                      >
                        <span />
                      </button>
                    </div>
                  </div>

                  <button
                    type="button"
                    className={`nisoo-settings-adv-link${voiceAdvOpen ? ' is-open' : ''}`}
                    aria-expanded={voiceAdvOpen}
                    onClick={() => setVoiceAdvOpen((v) => !v)}
                  >
                    <span>高级设置</span>
                    <ChevronRight size={14} className="nisoo-settings-adv-chevron" />
                  </button>

                  {voiceAdvOpen ? (
                    <div className="nisoo-settings-adv-panel">
                      <div className="nisoo-settings-group-label">语音引擎路由</div>
                      <VoiceRouteSettings key={`stt-${personaId}`} slot="stt" personaId={personaId} name={personaName} />
                      <VoiceRouteSettings key={`tts-${personaId}`} slot="tts" personaId={personaId} name={personaName} />
                    </div>
                  ) : null}
                </div>
              ) : null}

              {/* 5. 快捷键 */}
              {section === 'shortcuts' ? (
                <SettingsShortcutsSection desktopMode={desktopMode} />
              ) : null}

              {/* 6. 路由池（独立整页，3 组归入 1 框） */}
              {section === 'pools' ? (
                <UnifiedTokenPoolPanel
                  view="pools"
                  onJumpProviders={() => setSection('providers')}
                  onPoolChanged={() => {
                    void onDataImported?.();
                  }}
                />
              ) : null}

              {/* 7. 供应商（独立整页：多模型管理 + 新增 + 停用清理） */}
              {section === 'providers' ? (
                <UnifiedTokenPoolPanel
                  view="providers"
                  onOpenQuickSetup={() => {
                    onOpenChange(false);
                    onOpenQuickSetup();
                  }}
                  onPoolChanged={() => {
                    void onDataImported?.();
                  }}
                />
              ) : null}

              {/* 8. 官方账号 */}
              {section === 'accounts' ? (
                <Suspense fallback={null}>
                  <OfficialAccountsPanel
                    onFeedback={handleFeedback}
                    onChanged={() => {
                      void onDataImported?.();
                    }}
                  />
                </Suspense>
              ) : null}

              {/* 9. 原生 Bot */}
              {section === 'bots' ? (
                <Suspense fallback={null}>
                  <NativeBotsPanel
                    onFeedback={handleFeedback}
                    onChanged={() => {
                      void onDataImported?.();
                    }}
                    onJumpModels={() => setSection('providers')}
                  />
                </Suspense>
              ) : null}

              {/* 10. 用量 */}
              {section === 'usage' ? (
                <div className="nisoo-settings-stack">
                  <div className="nisoo-settings-group-label">最近 24 小时</div>
                  <div className="nisoo-settings-card">
                    <div className="nisoo-settings-card-row">
                      <div>
                        <strong>对话与任务运行</strong>
                        <small>本机实时观测到的模型调用与 Token 消耗</small>
                      </div>
                      <span className="tabular-nums" style={{ fontSize: 13.5, fontWeight: 600 }}>
                        {usageSummary
                          ? `${usageSummary.calls} 次 · ${usageSummary.tokens.toLocaleString()} tokens`
                          : '暂无用量'}
                      </span>
                    </div>
                  </div>
                </div>
              ) : null}

              {/* 11. 记忆 */}
              {section === 'memory' ? (
                <div className="nisoo-settings-stack">
                  <MemorySlotAndBudgetSettings personaId={personaId} />
                </div>
              ) : null}

              {/* 12. 护栏 */}
              {section === 'toolbox' ? (
                <Suspense fallback={null}>
                  <NisooGuardrailsPanel
                    activeProjectId={activeProjectId}
                    onDispatchPrompt={(prompt) => {
                      onOpenChange(false);
                      onDispatchToolboxPrompt?.(prompt);
                    }}
                    onRulesAdopted={() => {
                      handleFeedback('已将提炼规则写入项目规则库。');
                      void onDataImported?.();
                    }}
                  />
                </Suspense>
              ) : null}

              {/* 13. 通知渠道（通知推送与私信触达为主，群聊机器人仅为渠道下可选模式） */}
              {section === 'channels' ? (
                <Suspense fallback={null}>
                  <ChatChannelsPanel onFeedback={handleFeedback} />
                </Suspense>
              ) : null}

              {/* 14. 插件（MCP 工具连接器与 SKILL 技能） */}
              {section === 'connectors' ? (
                <Suspense fallback={null}>
                  <ConnectorsSection
                    onJumpVault={() => setSection('vault')}
                    onFeedback={handleFeedback}
                  />
                </Suspense>
              ) : null}

              {/* 15. 密钥 */}
              {section === 'vault' ? (
                <Suspense fallback={null}>
                  <VaultSection onFeedback={handleFeedback} />
                </Suspense>
              ) : null}

              {/* 16. 跨端 */}
              {section === 'device' ? (
                <div className="nisoo-settings-stack">
                  {!desktopMode ? (
                    <>
                      <div className="nisoo-settings-group-label">云端</div>
                      <div className="nisoo-settings-card nisoo-vault-form">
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
                            className="nisoo-primary-pill-sm"
                            disabled={cloudTesting}
                            onClick={() => void handleTestAndSaveCloud()}
                          >
                            <Cloud size={13} /> {cloudTesting ? '连接中…' : '测试并连接'}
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
                </div>
              ) : null}

              {/* 17. 存储 */}
              {section === 'storage' ? (
                <SettingsStorageSection
                  desktopMode={desktopMode}
                  proStatus={proStatus}
                  onExportMarkdown={onExportMarkdown}
                  onFeedback={handleFeedback}
                />
              ) : null}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
