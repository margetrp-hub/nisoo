import {
  createRovingTabindex,
  findZeroResultSuggestions,
  scoreFuzzyMatch,
  startSafeViewTransition,
  trackDualSpringIndicator,
} from '@ai-design-system/effects';
import {
  DEFAULT_BUNDLES,
  UiAlert,
  UiAppearancePicker,
  UiApprovalCard,
  UiBackdrop,
  UiButton,
  UiDialog,
  UiEmptyState,
  UiShortcutKey,
  UiSkeleton,
  UiTheme,
  UiToolActivity,
  useToast,
  type SlashCommandItem,
} from '@ai-design-system/react';
import {
  ArrowRight,
  Bell,
  BookHeart,
  BookmarkPlus,
  Check,
  ChevronDown,
  FolderOpen,
  Home,
  Menu,
  MessageCircle,
  Moon,
  Palette,
  PanelRight,
  Phone,
  PhoneOff,
  Plus,
  Search,
  Sparkles,
  Sun,
  Upload,
  Users,
  Volume2,
  X,
} from 'lucide-react';
import {
  Suspense,
  lazy,
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ComponentProps,
  type SetStateAction,
} from 'react';
import type {
  ComposerMentionOption,
  QueuedPromptPreview,
  ReplyToneMode,
} from '../components/chat/AgentAiComposer';
import {
  ChatComposerHost,
  type ChatComposerHostHandle,
  type ComposerSubmitPayload,
} from '../components/chat/ChatComposerHost';
import type { PersonaGalleryActivatedPayload } from '../components/chat/PersonaGalleryModal';
import type { SideChatAnchor } from '../components/chat/SideChatDrawer';
import { BUILTIN_PARTY_OPTIONS } from '../components/chat/types';
import { ChatMessageList } from '../components/chat/ChatMessageList';
import { ChatPresenceDock, type PresenceBubble } from '../components/chat/ChatPresenceDock';
import { ChatSidebar } from '../components/chat/ChatSidebar';
import { MuseIconRail, type MuseWorkspaceTab } from '../components/chat/MuseIconRail';
import { MuseUnifiedSidebar } from '../components/chat/MuseUnifiedSidebar';
import { MuseBottomSheetDialog, MuseNavDrawerDialog } from '../components/chat/MuseMobileDialogs';
import type { InspectorTabId } from '../components/chat/PersonaInspectorPanel';
import { type ExecutionReceiptItem } from '../components/chat/ExecutionReceiptCards';
import {
  CompanionTaskBanner,
  deriveCompanionTaskPhase,
  type SwarmDelegationItem,
} from '../components/chat/CompanionTaskBanner';
import type { WorkspaceProject } from '../components/MaterialsHubView';
import type { MemoryDetailTarget } from '../components/MemoryDetailDialog';
import type { UsedMemoryRef } from '../components/chat/types';
import { useSpeakingLevel } from '../components/chat/speakingLevelStore';
import { createStreamDeltaCoalescer } from '../components/chat/streamCoalescer';
import { usePersonaVisualCard } from '../components/chat/usePersonaVisualCard';
import { useCompanionEvents } from '../components/chat/useCompanionEvents';
import { useCompanionSessions } from '../components/chat/useCompanionSessions';
import { useVoiceCall } from '../components/chat/useVoiceCall';
import { DesktopWindowControls } from '../components/DesktopWindowControls';
import { triggerLatestUndo } from '../components/ui';
import type { SettingsSectionId } from '../components/MuseSettingsModal';
import {
  usePrefersReducedMotion,
  useStageVisibilityPaused,
} from '../components/stage/ChibiStateStageMedia';
import {
  AVATAR_PACK_UPDATED_EVENT,
  DEFAULT_AVATAR_PERSONA_ID,
  emitAvatarPackUpdated,
  applyAvatarMedia,
  fetchAvatarPack,
  hasStartupPlayedInSession,
  isVideoMediaURL,
  resolvePresenceState,
  resolveStateMediaURL,
  type AvatarPackInfo,
} from '../components/stage/avatarPackApi';

const DEFAULT_COMPANION_PERSONA_ID = DEFAULT_AVATAR_PERSONA_ID;
const DEFAULT_COMPANION_NAME = '阿栖';
const DEFAULT_COMPANION_VIDEO_URL = '/avatars/default-idle.mp4';
const DEFAULT_COMPANION_POSTER_URL = '/avatars/default-poster.jpg';

const MuseSettingsModal = lazy(() =>
  import('../components/MuseSettingsModal').then((m) => ({ default: m.MuseSettingsModal })),
);
const AvatarWardrobeDrawer = lazy(() =>
  import('../components/stage/AvatarWardrobeDrawer').then((m) => ({ default: m.AvatarWardrobeDrawer })),
);
const FirstLaunchSetupPage = lazy(() =>
  import('../components/FirstLaunchSetupPage').then((m) => ({ default: m.FirstLaunchSetupPage })),
);
const RelationshipMemoryDrawer = lazy(() =>
  import('../components/RelationshipMemoryDrawer').then((m) => ({ default: m.RelationshipMemoryDrawer })),
);
const RemindersDialog = lazy(() =>
  import('../components/RemindersDialog').then((m) => ({ default: m.RemindersDialog })),
);
const ArtifactStageDrawer = lazy(() =>
  import('../components/ArtifactStageDrawer').then((m) => ({ default: m.ArtifactStageDrawer })),
);
const HomesteadView = lazy(() =>
  import('../components/homestead/HomesteadView').then((m) => ({ default: m.HomesteadView })),
);
const PetModeOverlay = lazy(() =>
  import('../components/PetModeOverlay').then((m) => ({ default: m.PetModeOverlay })),
);
const AvatarShareModal = lazy(() =>
  import('../components/chat/AvatarShareModal').then((m) => ({ default: m.AvatarShareModal })),
);
const PersonaGalleryModal = lazy(() =>
  import('../components/chat/PersonaGalleryModal').then((m) => ({ default: m.PersonaGalleryModal })),
);
const SideChatDrawer = lazy(() =>
  import('../components/chat/SideChatDrawer').then((m) => ({ default: m.SideChatDrawer })),
);
const MuseGoalsView = lazy(() =>
  import('../components/chat/MuseGoalsView').then((m) => ({ default: m.MuseGoalsView })),
);
const PartnerWallView = lazy(() =>
  import('../components/chat/PartnerWallView').then((m) => ({ default: m.PartnerWallView })),
);
const PersonaInspectorPanel = lazy(() =>
  import('../components/chat/PersonaInspectorPanel').then((m) => ({ default: m.PersonaInspectorPanel })),
);
const MaterialsHubView = lazy(() =>
  import('../components/MaterialsHubView').then((m) => ({ default: m.MaterialsHubView })),
);
const MemoryDetailDialog = lazy(() =>
  import('../components/MemoryDetailDialog').then((m) => ({ default: m.MemoryDetailDialog })),
);
const PresenceCharacterStage = lazy(() =>
  import('../components/stage/PresenceCharacterStage').then((m) => ({ default: m.PresenceCharacterStage })),
);
const StartupSplashOverlay = lazy(() =>
  import('../components/stage/StartupSplashOverlay').then((m) => ({ default: m.StartupSplashOverlay })),
);
import type {
  ArtifactPreviewItem,
  ChatAttachment,
  ChatAutoCapture,
  ChatMessage,
  CompanionStateInfo,
  PartyTurnReply,
  StylePreset,
  WebReadMeta,
} from '../components/chat/types';
import { apiRequest, buildClientAuthHeaders, resolveApiUrl, type DashboardData, type Persona } from '../lib/api';
import {
  captureDesktopScreen,
  getDesktopInfo,
  isDesktopQueryOrRuntime,
  notifyDesktop,
  readDesktopClipboardImage,
  readDesktopClipboardText,
  setDesktopMiniMode,
  setDesktopPetMode,
  setDesktopStartInPetMode,
  subscribeDesktopCareNudge,
  subscribeDesktopPetMode,
  subscribeDesktopQuickFocus,
  subscribeDesktopQuickScreenshot,
  toggleDesktopAlwaysOnTop,
  toggleMaximiseDesktopWindow,
} from '../lib/desktopBridge';
import { useUiTheme } from '../theme';
import '../assistant-chat.css';
import '../styles/muse-layout.css';
import '../styles/avatar-stage.css';
import '../styles/chat-presence.css';
import '../styles/muse-goals-feed.css';
import '../styles/chat-motion.css';

function buildPersonaQuickPrompts(personaName?: string): string[] {
  const name = (personaName || '阿栖').trim();
  const hour = new Date().getHours();
  const greetPrompt =
    hour < 11
      ? `早安${name}，陪我理理今天的安排`
      : hour < 18
        ? `今天有点忙，陪我聊几句`
        : `晚上好${name}，陪我聊几句`;
  return [
    greetPrompt,
    `看看你今天的穿搭`,
    `今天 AI 圈有什么新鲜事？`,
    `记住我喜欢的称呼`,
  ];
}

type WorkspaceTab = MuseWorkspaceTab;

type ChatCommandEntry = {
  id: string;
  group: string;
  label: string;
  keywords: string;
  shortcut?: string[];
};

function stripMoodTag(text: string): string {
  return text.replace(/\s*\[mood:(happy|shy|pout|surprised|sleepy|calm)\]\s*/gi, ' ').trim();
}

function updateTailMessage(
  prev: ChatMessage[],
  id: string,
  updater: (msg: ChatMessage) => ChatMessage,
): ChatMessage[] {
  if (prev.length > 0 && prev[prev.length - 1].id === id) {
    const next = prev.slice();
    next[next.length - 1] = updater(next[next.length - 1]);
    return next;
  }
  return prev.map((m) => (m.id === id ? updater(m) : m));
}

function copyTextFallback(text: string): boolean {
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', 'true');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

const PausedLoopVideo = memo(function PausedLoopVideo({
  src,
  disabled = false,
  className,
}: {
  src: string;
  disabled?: boolean;
  className?: string;
}) {
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const paused = useStageVisibilityPaused(videoRef, disabled);
  useEffect(() => {
    const el = videoRef.current;
    if (!el) return;
    if (paused) el.pause();
    else void el.play().catch(() => {});
  }, [paused, src]);
  return (
    <video
      ref={videoRef}
      src={src}
      className={className}
      autoPlay={!paused}
      loop
      muted
      playsInline
    />
  );
});

type PetModeOverlayHostProps = Omit<ComponentProps<typeof PetModeOverlay>, 'speakingLevel'>;

const PetModeOverlayHost = memo(function PetModeOverlayHost(props: PetModeOverlayHostProps) {
  const speakingLevel = useSpeakingLevel(props.isSpeaking);
  return (
    <Suspense fallback={null}>
      <PetModeOverlay {...props} speakingLevel={speakingLevel} />
    </Suspense>
  );
});

export function AssistantChatPage({
  data,
  activeInstanceId,
  onOpenAdmin,
  onLogout,
  onRefresh,
}: {
  data: DashboardData;
  activeInstanceId: string;
  onOpenAdmin: () => void;
  onLogout: () => Promise<void>;
  onRefresh?: () => Promise<void> | void;
}) {
  const [extraPersonas, setExtraPersonas] = useState<Persona[]>([]);
  const personas = useMemo(() => {
    const base = data.personas.items || [];
    if (extraPersonas.length === 0) return base;
    const seen = new Set(base.map((p) => p.id));
    const appended = extraPersonas.filter((p) => p.id && !seen.has(p.id));
    return appended.length > 0 ? [...base, ...appended] : base;
  }, [data.personas.items, extraPersonas]);
  const defaultPersonaId = useMemo(() => {
    const instance = data.agentInstances.items?.find((item) => item.id === activeInstanceId);
    const activeInstancePersona = instance?.enabled === true ? instance.personaId : '';
    return data.config.activePersonaId || activeInstancePersona || personas[0]?.id || DEFAULT_COMPANION_PERSONA_ID;
  }, [activeInstanceId, data.agentInstances.items, data.config.activePersonaId, personas]);

  const {
    activeThemeId,
    designSystemTheme: designTheme,
    isDark,
    mode,
    design,
    palette,
    pack,
    fontId,
    fontSize,
    densityId,
    setTheme,
    setMode,
    setDesign,
    setPalette,
    setFont,
    setFontSize,
    setDensity,
    applyBundle,
    resetAppearance,
    toggleColorScheme,
    bubbleAccentId,
    bubbleAccents,
    setBubbleAccent,
  } = useUiTheme();
  const toast = useToast();
  const prefersReducedMotion = usePrefersReducedMotion();

  const [personaId, setPersonaId] = useState(defaultPersonaId);
  const prevDefaultPersonaIdRef = useRef(defaultPersonaId);
  useEffect(() => {
    if (defaultPersonaId && defaultPersonaId !== prevDefaultPersonaIdRef.current) {
      prevDefaultPersonaIdRef.current = defaultPersonaId;
      setPersonaId(defaultPersonaId);
    }
  }, [defaultPersonaId]);
  const [workspaceTab, setWorkspaceTab] = useState<WorkspaceTab>('chat');
  const switchWorkspaceTab = useCallback((next: SetStateAction<WorkspaceTab>) => {
    startSafeViewTransition(() => {
      setWorkspaceTab(next);
    });
  }, []);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [desktopSidebarExpanded, setDesktopSidebarExpanded] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth >= 1080 : true,
  );
  const [inspectorOpen, setInspectorOpen] = useState(() =>
    false,
  );
  const [mobileSheetOpen, setMobileSheetOpen] = useState(false);
  const [inspectorTab, setInspectorTab] = useState<InspectorTabId>('tasks');
  const [inspectorRefreshKey, setInspectorRefreshKey] = useState(0);
  const [isMobileViewport, setIsMobileViewport] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth < 768 : false,
  );
  const [isCompactInspectorViewport, setIsCompactInspectorViewport] = useState(() =>
    typeof window !== 'undefined' ? window.innerWidth < 1080 : false,
  );

  const [privateMessages, setPrivateMessages] = useState<ChatMessage[]>([]);
  const [openWorkId,setOpenWorkId]=useState('');
  const [tracked,setTracked]=useState<{scope:string;id:string}>();
  const [workSeed, setWorkSeed] = useState<{ text: string; source: string }>();
  const [queuedMessages, setQueuedMessages] = useState<Array<{ id: string; scope:string; text: string; images: string[] }>>([]);
  const [replyToneMode, setReplyToneMode] = useState<ReplyToneMode>('natural');
  const [projects, setProjects] = useState<WorkspaceProject[]>([]);
  const [activeProjectId, setActiveProjectId] = useState('default');
  const [nativeAssistant, setNativeAssistant] = useState<string>('default');
  const [includeProjectRules, setIncludeProjectRules] = useState(true);
  const [nativeThreads, setNativeThreads] = useState<Record<string, string>>({});
  const [sessionReceipts, setSessionReceipts] = useState<ExecutionReceiptItem[]>([]);
  const [sessionDelegations, setSessionDelegations] = useState<SwarmDelegationItem[]>([]);
  const [completionBannerDismissed, setCompletionBannerDismissed] = useState(false);
  const [activeMemoryDetail, setActiveMemoryDetail] = useState<MemoryDetailTarget | null>(null);
  const [sideChatAnchor, setSideChatAnchor] = useState<SideChatAnchor | null>(null);
  const [chatDragOver, setChatDragOver] = useState(false);
  const chatDragCounterRef = useRef(0);
  const [personaMenuOpen, setPersonaMenuOpen] = useState(false);
  const [hasUnreadBelow, setHasUnreadBelow] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState('');

  const [stylePresets, setStylePresets] = useState<StylePreset[]>([]);
  const [activeStyleId, setActiveStyleId] = useState('');
  const [switchingStyle, setSwitchingStyle] = useState(false);
  const [bubbleMode, setBubbleMode] = useState(true);
  const [autoTts, setAutoTts] = useState(false);
  const [companionState, setCompanionState] = useState<CompanionStateInfo>({
    mood: '',
    moodLabel: '平静在线',
    timeOfDay: '',
    memoryCount: 0,
  });

  const [prefsOpen, setPrefsOpen] = useState(false);
  const [settingsTab, setSettingsTab] = useState<SettingsSectionId>('general');
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [commandOpen, setCommandOpen] = useState(false);
  const [commandQuery, setCommandQuery] = useState('');
  const [commandIndex, setCommandIndex] = useState(0);
  const commandInputRef = useRef<HTMLInputElement | null>(null);
  const [workshop, setWorkshop] = useState<'archetypes' | 'home' | 'wardrobe' | 'live2d' | null>(null);
  const [placement, setPlacement] = useState<{persona: string; item: string} | null>(null);
  const [homeRevision, setHomeRevision] = useState(0);
  const setPersonaGalleryOpen = useCallback((value: boolean) => setWorkshop(value ? 'archetypes' : null), []);
  const [shareModalOpen, setShareModalOpen] = useState(false);
  const [shareFocusMediaUrl, setShareFocusMediaUrl] = useState('');
  const [avatarPack, setAvatarPack] = useState<AvatarPackInfo | null>(null);
  const [startupOpen, setStartupOpen] = useState(false);
  const startupAutoCheckedRef = useRef(false);
  const [memoryDrawerOpen, setMemoryDrawerOpen] = useState(false);
  const [remindersOpen, setRemindersOpen] = useState(false);
  const [quickSetupOpen, setQuickSetupOpen] = useState(false);
  const [firstLaunchOpen, setFirstLaunchOpen] = useState(false);
  const [firstLaunchDismissed, setFirstLaunchDismissed] = useState(() => {
    try {
      return window.localStorage.getItem('nisoo.firstLaunch.dismissed.v1') === '1';
    } catch {
      return false;
    }
  });
  const [copiedMsgId, setCopiedMsgId] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [msgQuery, setMsgQuery] = useState('');
  const [partyMode, setPartyMode] = useState(false);
  const [partyPersonaIds, setPartyPersonaIds] = useState<string[]>(() => {
    const others = (data.personas.items || []).filter((p) => p.id !== defaultPersonaId).slice(0, 2).map((p) => p.id);
    return others.length > 0 ? [defaultPersonaId, ...others] : [defaultPersonaId, 'party_rational'];
  });
  const [pendingApprovalCount, setPendingApprovalCount] = useState(0);
  const [approvingQuick, setApprovingQuick] = useState(false);
  const [activeArtifact, setActiveArtifact] = useState<ArtifactPreviewItem | null>(null);

  const hasOpenModalOverlay = Boolean(
    workshop ||
    prefsOpen ||
    shareModalOpen ||
    shortcutsOpen ||
    commandOpen ||
    memoryDrawerOpen ||
    remindersOpen ||
    quickSetupOpen ||
    activeMemoryDetail ||
    activeArtifact,
  );
  const hasOpenModalOverlayRef = useRef(hasOpenModalOverlay);
  hasOpenModalOverlayRef.current = hasOpenModalOverlay;

  useEffect(() => {
    if (hasOpenModalOverlay) {
      setStartupOpen(false);
    }
  }, [hasOpenModalOverlay]);

  const [desktopMode, setDesktopMode] = useState(isDesktopQueryOrRuntime);
  const [miniMode, setMiniMode] = useState(false);
  const [petMode, setPetMode] = useState(() => {
    if (typeof window === 'undefined') return false;
    const p = new URLSearchParams(window.location.search).get('pet');
    return p === 'medallion' || p === 'head' || p === 'expanded' || p === '1';
  });
  const [petDisplayMode, setPetDisplayMode] = useState<'medallion' | 'head' | 'expanded'>(() => {
    if (typeof window === 'undefined') return 'medallion';
    const p = new URLSearchParams(window.location.search).get('pet');
    if (p === 'head') return 'head';
    if (p === 'expanded') return 'expanded';
    return 'medallion';
  });
  const [startInPetMode, setStartInPetMode] = useState(false);
  const [foregroundSenseEnabled, setForegroundSenseEnabled] = useState(false);
  const [alwaysOnTop, setAlwaysOnTop] = useState(false);
  const [nearBottom, setNearBottom] = useState(true);
  const [showJumpToLatest, setShowJumpToLatest] = useState(false);
  const [voiceOptions, setVoiceOptions] = useState<Array<{ id: string; name: string }>>([]);
  const [fishVoiceOptions, setFishVoiceOptions] = useState<Array<{ id: string; name: string }>>([]);
  const [fishTtsConfigured, setFishTtsConfigured] = useState(false);
  const [grokVoiceOptions, setGrokVoiceOptions] = useState<Array<{ id: string; name: string }>>([]);
  const [grokTtsConfigured, setGrokTtsConfigured] = useState(false);
  const [geminiVoiceOptions, setGeminiVoiceOptions] = useState<Array<{ id: string; name: string }>>([]);
  const [geminiTtsConfigured, setGeminiTtsConfigured] = useState(false);
  const [selectedVoiceId, setSelectedVoiceId] = useState('zh-CN-XiaoyiNeural');
  const [selectedVoiceEngine, setSelectedVoiceEngine] = useState('edge');
  const [dragActive, setDragActive] = useState(false);
  const [setupBannerDismissed, setSetupBannerDismissed] = useState(false);

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const composerInputRef = useRef<HTMLTextAreaElement | null>(null);
  const composerHostRef = useRef<ChatComposerHostHandle | null>(null);
  const pendingImageBufferRef = useRef<string[]>([]);
  const draftStorageKeyRef = useRef('');
  const copiedMsgTimerRef = useRef<number | null>(null);
  const autoScrollRafRef = useRef(0);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const personaMenuWrapRef = useRef<HTMLDivElement | null>(null);
  const personaMenuTriggerRef = useRef<HTMLButtonElement | null>(null);
  const shortcutsDialogRef = useRef<HTMLDialogElement | null>(null);
  const mobileTabbarRef = useRef<HTMLElement | null>(null);
  const prevMsgCountRef = useRef(0);
  const listBottomRef = useRef<HTMLDivElement | null>(null);
  const chatViewRef = useRef<HTMLElement | null>(null);
  const chatComposerDockRef = useRef<HTMLDivElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const sendingRef = useRef(false);
  const sendMessageRef = useRef<(overrideText?: string, overrideImages?: string[]) => Promise<void> | void>(() => {});
  const visualCardRefreshRef = useRef<() => void>(() => {});

  const setComposerDraft = useCallback((next: SetStateAction<string>) => {
    if (composerHostRef.current) {
      composerHostRef.current.setDraft(next);
      return;
    }
    const key = draftStorageKeyRef.current;
    if (typeof window === 'undefined' || !key) return;
    try {
      const prev = window.sessionStorage.getItem(key) || '';
      const resolved = typeof next === 'function' ? next(prev) : next;
      if (resolved.trim()) window.sessionStorage.setItem(key, resolved);
      else window.sessionStorage.removeItem(key);
    } catch {
      // storage unavailable
    }
  }, []);

  const addComposerImages = useCallback((uris: string[]) => {
    if (!uris.length) return;
    if (composerHostRef.current) {
      composerHostRef.current.addPendingImages(uris);
      return;
    }
    pendingImageBufferRef.current = [...pendingImageBufferRef.current, ...uris].slice(0, 4);
  }, []);

  useEffect(() => {
    if ((workspaceTab === 'chat' || workspaceTab === 'presence') && pendingImageBufferRef.current.length > 0) {
      const queued = pendingImageBufferRef.current;
      pendingImageBufferRef.current = [];
      composerHostRef.current?.addPendingImages(queued);
    }
  }, [workspaceTab]);

  useEffect(
    () => () => {
      if (copiedMsgTimerRef.current !== null) {
        window.clearTimeout(copiedMsgTimerRef.current);
        copiedMsgTimerRef.current = null;
      }
      if (autoScrollRafRef.current) {
        window.cancelAnimationFrame(autoScrollRafRef.current);
        autoScrollRafRef.current = 0;
      }
    },
    [],
  );

  useEffect(() => {
    const controller = new AbortController();
    void fetchAvatarPack(personaId, controller.signal)
      .then((res) => {
        if (controller.signal.aborted) return;
        setAvatarPack(res);
        if (!startupAutoCheckedRef.current) {
          startupAutoCheckedRef.current = true;
          const enabled = res.skin?.startupEnabled ?? true;
          const hasOpenDialog = typeof document !== 'undefined' && Boolean(document.querySelector('dialog[open]'));
          if (enabled && !hasStartupPlayedInSession() && !petMode && !miniMode && !hasOpenModalOverlayRef.current && !hasOpenDialog) {
            setStartupOpen(true);
          }
        }
      })
      .catch(() => {});
    const onUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<AvatarPackInfo>).detail;
      if (detail && detail.personaId === (personaId || DEFAULT_AVATAR_PERSONA_ID)) {
        setAvatarPack(detail);
      }
    };
    window.addEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    return () => {
      controller.abort();
      window.removeEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    };
  }, [personaId, petMode, miniMode]);

  const currentPersona = useMemo(
    () => personas.find((item) => item.id === personaId),
    [personaId, personas],
  );
  const customWallpaperUrl = avatarPack?.states?.wallpaper;
  const customAccentColor = avatarPack?.skin?.accentColor || '';
  const wallpaperOpacity = avatarPack?.skin?.wallpaperOpacity ?? 0.3;
  const wallpaperBlur = avatarPack?.skin?.wallpaperBlur ?? 6;
  const needsSetupBanner = data.installation?.lifecycle === 'setup_required' && !setupBannerDismissed;

  useEffect(() => {
    const onShortcut = (ev: KeyboardEvent) => {
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 'k') {
        ev.preventDefault();
        setCommandOpen((v) => !v);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.key === ',') {
        ev.preventDefault();
        setSettingsTab('general');
        setPrefsOpen(true);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.key === '/') {
        ev.preventDefault();
        setShortcutsOpen((v) => !v);
      } else if ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === 'f') {
        ev.preventDefault();
        setWorkspaceTab('chat');
        setSearchOpen(true);
        window.setTimeout(() => {
          searchInputRef.current?.focus();
          searchInputRef.current?.select();
        }, 40);
      } else if ((ev.altKey && !ev.ctrlKey && !ev.metaKey && ev.key.toLowerCase() === 'n') || ((ev.ctrlKey || ev.metaKey) && ev.shiftKey && ev.key.toLowerCase() === 'n')) {
        ev.preventDefault();
        switchWorkspaceTab('chat');
        window.setTimeout(() => composerInputRef.current?.focus(), 60);
        composerHostRef.current?.clearQuote();
        setSearchOpen(false);
        setMsgQuery('');
        window.dispatchEvent(new CustomEvent('erdai:new-session-shortcut'));
      } else if (!ev.ctrlKey && !ev.metaKey && !ev.altKey && !ev.isComposing && ev.key === '/') {
        const target = ev.target as HTMLElement | null;
        const isEditable =
          target &&
          (target.tagName === 'INPUT' ||
            target.tagName === 'TEXTAREA' ||
            target.tagName === 'SELECT' ||
            target.isContentEditable);
        const hasOpenModal = Boolean(document.querySelector('dialog[open]'));
        if (!isEditable && !hasOpenModal) {
          ev.preventDefault();
          switchWorkspaceTab('chat');
          setSearchOpen(true);
          window.setTimeout(() => {
            searchInputRef.current?.focus();
            searchInputRef.current?.select();
          }, 40);
        }
      }
    };
    window.addEventListener('keydown', onShortcut);
    return () => window.removeEventListener('keydown', onShortcut);
  }, [switchWorkspaceTab]);

  useEffect(() => {
    const bar = mobileTabbarRef.current;
    if (!bar) return;
    const stopSpring = trackDualSpringIndicator(bar, { selector: '[aria-current="page"]' });
    const roving = createRovingTabindex(bar, { itemSelector: 'button', orientation: 'horizontal' });
    return () => {
      stopSpring();
      roving.destroy();
    };
  }, [isMobileViewport, miniMode, workspaceTab]);

  useEffect(() => {
    if (!searchOpen) return;
    const id = window.setTimeout(() => {
      searchInputRef.current?.focus();
    }, 30);
    return () => window.clearTimeout(id);
  }, [searchOpen]);

  useEffect(() => {
    if (!personaMenuOpen) return;
    const frame = window.requestAnimationFrame(() => {
      personaMenuWrapRef.current?.querySelector<HTMLElement>('[role="menuitemradio"]')?.focus();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [personaMenuOpen]);

  useEffect(() => {
    if (!personaMenuOpen) return;
    const onOutside = (ev: PointerEvent) => {
      if (personaMenuWrapRef.current && !personaMenuWrapRef.current.contains(ev.target as Node)) {
        setPersonaMenuOpen(false);
      }
    };
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        setPersonaMenuOpen(false);
        personaMenuTriggerRef.current?.focus();
      }
    };
    window.addEventListener('pointerdown', onOutside, { passive: true });
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('pointerdown', onOutside);
      window.removeEventListener('keydown', onKey);
    };
  }, [personaMenuOpen]);

  useEffect(() => {
    if (!commandOpen) return;
    setCommandQuery('');
    setCommandIndex(0);
    const id = window.setTimeout(() => {
      commandInputRef.current?.focus();
    }, 35);
    return () => window.clearTimeout(id);
  }, [commandOpen]);

  useEffect(() => {
    setCommandIndex(0);
  }, [commandQuery]);

  useEffect(() => {
    const dialog = shortcutsDialogRef.current;
    if (!dialog) return;
    if (shortcutsOpen) {
      if (!dialog.open) dialog.showModal();
    } else if (dialog.open) {
      dialog.close();
    }
  }, [shortcutsOpen]);

  useEffect(() => {
    const dialog = shortcutsDialogRef.current;
    if (!dialog) return;
    const onClose = () => setShortcutsOpen(false);
    let pressedOutside = false;
    const isOutside = (ev: PointerEvent) => {
      const sheet = dialog.firstElementChild;
      if (!sheet) return false;
      const r = sheet.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    };
    const onDown = (ev: PointerEvent) => {
      pressedOutside = isOutside(ev);
    };
    const onUp = (ev: PointerEvent) => {
      if (pressedOutside && isOutside(ev) && dialog.open) dialog.close();
      pressedOutside = false;
    };
    dialog.addEventListener('close', onClose);
    dialog.addEventListener('pointerdown', onDown);
    dialog.addEventListener('pointerup', onUp);
    return () => {
      dialog.removeEventListener('close', onClose);
      dialog.removeEventListener('pointerdown', onDown);
      dialog.removeEventListener('pointerup', onUp);
    };
  }, []);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    try {
      window.localStorage.removeItem('erdai:chat-floating-avatar:v1');
    } catch {
      // 忽略本地存储清理异常
    }
    const mqMobile = window.matchMedia('(max-width: 767px)');
    const mqCompact = window.matchMedia('(max-width: 1079px)');
    const mqSidebarCollapse = window.matchMedia('(max-width: 1039px)');
    // Only undo a collapse we caused: if the user manually collapsed the
    // sidebar while wide, widening must not reopen it.
    let sidebarAutoCollapsed = false;
    const syncViewport = () => {
      setIsMobileViewport(mqMobile.matches);
      setIsCompactInspectorViewport(mqCompact.matches);
      if (mqSidebarCollapse.matches) {
        sidebarAutoCollapsed = true;
        setDesktopSidebarExpanded(false);
      } else if (sidebarAutoCollapsed) {
        sidebarAutoCollapsed = false;
        setDesktopSidebarExpanded(true);
      }
    };
    syncViewport();
    mqMobile.addEventListener('change', syncViewport);
    mqCompact.addEventListener('change', syncViewport);
    mqSidebarCollapse.addEventListener('change', syncViewport);
    return () => {
      mqMobile.removeEventListener('change', syncViewport);
      mqCompact.removeEventListener('change', syncViewport);
      mqSidebarCollapse.removeEventListener('change', syncViewport);
    };
  }, []);

  useEffect(() => {
    void getDesktopInfo().then((info) => {
      setDesktopMode(info.desktop);
      setMiniMode(info.miniMode);
      if (info.petMode) {
        setPetMode(true);
        if (info.petDisplayMode === 'head' || info.petDisplayMode === 'expanded' || info.petDisplayMode === 'medallion') {
          setPetDisplayMode(info.petDisplayMode);
        }
      }
      setStartInPetMode(Boolean(info.startInPetMode));
      setForegroundSenseEnabled(Boolean(info.foregroundSenseEnabled));
      setAlwaysOnTop(info.alwaysOnTop);
    });
    const offFocus = subscribeDesktopQuickFocus(() => {
      setPetMode(false);
      setMiniMode(true);
      setAlwaysOnTop(true);
      setSidebarOpen(false);
      window.setTimeout(() => composerInputRef.current?.focus(), 60);
    });
    const offScreenshot = subscribeDesktopQuickScreenshot((imgUri) => {
      setPetMode(false);
      setMiniMode(true);
      setAlwaysOnTop(true);
      setSidebarOpen(false);
      addComposerImages([imgUri]);
      window.setTimeout(() => composerInputRef.current?.focus(), 80);
    });
    const offPet = subscribeDesktopPetMode((nextPet, nextDisplay) => {
      setPetMode(nextPet);
      if (nextPet) {
        if (nextDisplay === 'head' || nextDisplay === 'expanded' || nextDisplay === 'medallion') {
          setPetDisplayMode(nextDisplay);
        } else {
          setPetDisplayMode('medallion');
        }
        setMiniMode(false);
        setSidebarOpen(false);
      }
    });
    const offCare = subscribeDesktopCareNudge((nudge) => {
      setPrivateMessages((prev) => [
        ...prev,
        {
          id: `care_${Date.now()}`,
          role: 'assistant',
          text: `**${nudge.title}**\n${nudge.body}`,
          createdAt: Date.now(),
        },
      ]);
    });
    return () => {
      offFocus();
      offScreenshot();
      offPet();
      offCare();
    };
  }, []);

  const refreshStyles = useCallback(async () => {
    try {
      const res = await apiRequest<{ activePresetId?: string; presets?: StylePreset[] }>('/api/v1/runtime/style-presets');
      setStylePresets(Array.isArray(res.presets) ? res.presets : []);
      if (res.activePresetId) setActiveStyleId(res.activePresetId);
    } catch {
      // Optional during initial load.
    }
  }, []);

  const refreshVoices = useCallback(async (pid: string, signal?: AbortSignal) => {
    try {
      const res = await apiRequest<{
        voices?: Array<{ id: string; name: string }>;
        fishVoices?: Array<{ id: string; name: string }>;
        fishConfigured?: boolean;
        grokVoices?: Array<{ id: string; name: string }>;
        grokConfigured?: boolean;
        geminiVoices?: Array<{ id: string; name: string }>;
        geminiConfigured?: boolean;
        active?: { voiceId?: string; engine?: string };
      }>(`/api/v1/voice/voices?personaId=${encodeURIComponent(pid || DEFAULT_AVATAR_PERSONA_ID)}`, {
        signal,
      });
      if (signal?.aborted) return;
      if (Array.isArray(res.voices)) setVoiceOptions(res.voices);
      if (Array.isArray(res.fishVoices)) setFishVoiceOptions(res.fishVoices);
      setFishTtsConfigured(Boolean(res.fishConfigured));
      if (Array.isArray(res.grokVoices)) setGrokVoiceOptions(res.grokVoices);
      setGrokTtsConfigured(Boolean(res.grokConfigured));
      if (Array.isArray(res.geminiVoices)) setGeminiVoiceOptions(res.geminiVoices);
      setGeminiTtsConfigured(Boolean(res.geminiConfigured));
      if (res.active?.voiceId) setSelectedVoiceId(res.active.voiceId);
      if (res.active?.engine) setSelectedVoiceEngine(res.active.engine);
    } catch {
      // Non-blocking.
    }
  }, []);

  const refreshState = useCallback(async (pid: string, sid: string, signal?: AbortSignal) => {
    try {
      const qs = new URLSearchParams();
      if (pid) qs.set('personaId', pid);
      if (sid) qs.set('sessionId', sid);
      const st = await apiRequest<CompanionStateInfo>(`/api/v1/companion/state?${qs.toString()}`, {
        signal,
      });
      if (signal?.aborted) return;
      setCompanionState({
        mood: st.mood || '',
        moodLabel: st.moodLabel || '平静在线',
        timeOfDay: st.timeOfDay || '',
        memoryCount: typeof st.memoryCount === 'number' ? st.memoryCount : 0,
      });
    } catch {
      // Non-blocking.
    }
  }, []);

  const {
    sessions,
    activeSessionId,
    sessionQuery,
    setSessionQuery,
    loadSessionsList,
    openSession,
    createNewSession,
    toggleSessionPin,
    renameSessionItem,
    deleteSessionItem,
  } = useCompanionSessions({
    personaId,
    activeStyleId,
    bubbleMode,
    autoTts,
    setPersonaId,
    setBubbleMode,
    setAutoTts,
    setMessages: setPrivateMessages,
    setError,
  });

  useEffect(() => {
    void refreshStyles();
    void loadSessionsList().then((list) => {
      if (list.length > 0 && !activeSessionId) {
        void openSession(list[0].id);
      }
    });
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    void refreshState(personaId, activeSessionId, controller.signal);
    return () => {
      controller.abort();
    };
  }, [personaId, activeSessionId, refreshState]);

  useEffect(() => {
    const controller = new AbortController();
    void refreshVoices(personaId, controller.signal);
    return () => {
      controller.abort();
    };
  }, [personaId, refreshVoices]);

  useEffect(() => {
    const onNewSess = () => {
      void createNewSession();
    };
    window.addEventListener('erdai:new-session-shortcut', onNewSess);
    return () => window.removeEventListener('erdai:new-session-shortcut', onNewSess);
  }, [createNewSession]);

  // 会话级草稿自动防丢（sessionStorage）
  const partyKey = partyMode ? [...partyPersonaIds].sort() : null;
  const trackingScope = JSON.stringify([activeSessionId, personaId, partyKey]);
  const [room, setRoom] = useState<{ scope: string; messages: ChatMessage[] }>({ scope: '', messages: [] });
  const messages = partyMode ? (room.scope === trackingScope ? room.messages : []) : privateMessages;
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const setMessages = useCallback<typeof setPrivateMessages>((update) => {
    if (!partyMode) { setPrivateMessages(update); return; }
    setRoom(prev => prev.scope !== trackingScope ? prev : {
      scope: trackingScope, messages: typeof update === 'function' ? update(prev.messages) : update,
    });
  }, [partyMode, trackingScope]);
  const roomQuery = new URLSearchParams({ personaId });
  partyKey?.forEach(id => roomQuery.append('party', id));
  const roomPath = partyMode && activeSessionId ? `/api/v1/chat/sessions/${encodeURIComponent(activeSessionId)}?${roomQuery}` : '';
  useLayoutEffect(() => {
    setRoom({ scope: trackingScope, messages: [] });
    if (!roomPath) return;
    const controller = new AbortController();
    type Stored = Pick<ChatMessage, 'id' | 'role' | 'images' | 'partyReplies'> & { content: string; createdAt: string };
    void apiRequest<{ messages: Stored[] }>(roomPath, { signal: controller.signal }).then(({ messages: rows }) => {
      if (controller.signal.aborted) return;
      const history = rows.map(({ content, createdAt, ...rest }) => ({ ...rest, text: content, createdAt: Date.parse(createdAt) }));
      setRoom(prev => prev.scope === trackingScope ? { scope: trackingScope, messages: [...history, ...prev.messages] } : prev);
    }).catch(() => { if (!controller.signal.aborted) setError('加载圆桌记录失败，请重新打开圆桌。'); });
    return () => { controller.abort(); };
  }, [roomPath, trackingScope]);
  useEffect(()=>{setTracked(current=>current?.scope===trackingScope?current:undefined);setOpenWorkId('');},[trackingScope]);
  const trackWork = useCallback((id: string) => {
    setTracked({ scope: trackingScope, id });
    setOpenWorkId('');
    setWorkspaceTab('chat');
  }, [trackingScope]);
  const privateDraftKey = `erdai:chat-draft:v1:${activeSessionId || personaId || 'new'}`;
  const draftStorageKey = partyMode ? `nisoo:party-draft:${trackingScope}` : privateDraftKey;
  draftStorageKeyRef.current = draftStorageKey;
  const currentScope = useRef(trackingScope);
  useLayoutEffect(() => {
    currentScope.current = trackingScope;
  }, [trackingScope]);

  useEffect(() => {
    const grew = messages.length > prevMsgCountRef.current;
    prevMsgCountRef.current = messages.length;
    if (nearBottom) {
      if (!autoScrollRafRef.current) {
        autoScrollRafRef.current = window.requestAnimationFrame(() => {
          autoScrollRafRef.current = 0;
          listBottomRef.current?.scrollIntoView({
            behavior: sending || prefersReducedMotion ? 'auto' : 'smooth',
            block: 'end',
          });
        });
      }
      setShowJumpToLatest(false);
      setHasUnreadBelow(false);
    } else if (messages.length > 0) {
      setShowJumpToLatest(true);
      if (grew) setHasUnreadBelow(true);
    }
    return () => {
      if (autoScrollRafRef.current) {
        window.cancelAnimationFrame(autoScrollRafRef.current);
        autoScrollRafRef.current = 0;
      }
    };
  }, [messages, nearBottom, prefersReducedMotion, sending]);

  useEffect(() => {
    sendingRef.current = sending;
  }, [sending]);

  const handleSessionsRefresh = useCallback(() => {
    void loadSessionsList(sessionQuery);
  }, [loadSessionsList, sessionQuery]);

  const handleAvatarUpdated = useCallback(
    (payload: { personaId?: string }) => {
      if (!payload.personaId || payload.personaId === personaId) {
        visualCardRefreshRef.current();
        setInspectorRefreshKey((k) => k + 1);
      }
    },
    [personaId],
  );

  const handleVoiceModeChanged = useCallback(
    (payload: { sessionId?: string; personaId?: string; enabled?: boolean }) => {
      if (typeof payload.enabled === 'boolean') {
        const matchesSession = !payload.sessionId || !activeSessionId || payload.sessionId === activeSessionId;
        const matchesPersona = !payload.personaId || payload.personaId === personaId;
        if (matchesSession && matchesPersona) {
          setAutoTts(payload.enabled);
        }
      }
      void loadSessionsList(sessionQuery);
    },
    [activeSessionId, loadSessionsList, personaId, sessionQuery],
  );

  const {
    upstreamNotice,
    dismissUpstreamNotice,
    pendingApproval,
    dismissPendingApproval,
    latestBubble,
    dismissLatestBubble,
  } = useCompanionEvents({
    personaId,
    personaName: currentPersona?.name,
    activeSessionId,
    setMessages: setPrivateMessages,
    onSessionsChanged: handleSessionsRefresh,
    onAvatarUpdated: handleAvatarUpdated,
    onVoiceModeChanged: handleVoiceModeChanged,
  });

  const {
    listening,
    recordingAudio,
    speakingMsgId,
    callMode,
    callModeRef,
    vadHint,
    speechSupported,
    recorderSupported,
    enqueueTtsText,
    stopAudioPlayback,
    speakMessage,
    toggleVoiceInput,
    toggleAudioRecording,
    toggleCallMode,
    resumeCallAfterRound,
  } = useVoiceCall({
    personaId,
    selectedVoiceId,
    selectedVoiceEngine,
    sendingRef,
    setInput: setComposerDraft,
    setError,
    setAutoTts,
    onSendTranscript: (txt) => sendMessageRef.current(txt),
  });

  const handleStyleChange = useCallback(async (presetId: string) => {
    if (!presetId || switchingStyle) return;
    setSwitchingStyle(true);
    setError('');
    try {
      const res = await apiRequest<{ activePresetId?: string }>('/api/v1/runtime/style-presets/apply', {
        method: 'POST',
        body: JSON.stringify({ presetId }),
      });
      setActiveStyleId(res.activePresetId || presetId);
      if (activeSessionId) {
        await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(activeSessionId)}`, {
          method: 'PUT',
          body: JSON.stringify({ styleId: presetId }),
        });
      }
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '说话风格切换失败');
    } finally {
      setSwitchingStyle(false);
    }
  }, [activeSessionId, switchingStyle]);

  const handleFileChange = useCallback((files: FileList | null) => {
    if (!files || !files.length) return;
    Array.from(files).slice(0, 4).forEach((file) => {
      if (file.type.startsWith('image/')) {
        const reader = new FileReader();
        reader.onload = () => {
          if (typeof reader.result === 'string') {
            addComposerImages([reader.result]);
          }
        };
        reader.readAsDataURL(file);
        return;
      }
      const textExt = /\.(txt|md|markdown|json|csv|ts|tsx|js|jsx|py|go|yml|yaml|log|sql|xml|html|css)$/i;
      if ((file.type.startsWith('text/') || textExt.test(file.name)) && file.size <= 128 * 1024) {
        const reader = new FileReader();
        reader.onload = () => {
          if (typeof reader.result === 'string') {
            const snippet = reader.result.trim().slice(0, 6000);
            if (snippet) {
              setComposerDraft((prev) => `${prev ? `${prev}\n\n` : ''}[文件 ${file.name}]\n\`\`\`\n${snippet}\n\`\`\``);
            }
          }
        };
        reader.readAsText(file);
      }
    });
  }, [addComposerImages, setComposerDraft]);

  const handleVoiceChange = useCallback(async (nextValue: string) => {
    let engine = 'edge';
    let voiceId = nextValue;
    if (nextValue === 'browser') {
      engine = 'browser';
      voiceId = selectedVoiceId;
    } else if (nextValue.startsWith('fish:')) {
      engine = 'fish';
      voiceId = nextValue.slice('fish:'.length);
    } else if (nextValue.startsWith('gemini:')) {
      engine = 'gemini';
      voiceId = nextValue.slice('gemini:'.length);
    } else if (nextValue.startsWith('grok:')) {
      engine = 'grok';
      voiceId = nextValue.slice('grok:'.length);
    } else if (nextValue.startsWith('auto:')) {
      engine = 'auto';
      voiceId = nextValue.slice('auto:'.length);
    }
    setSelectedVoiceEngine(engine);
    if (engine !== 'browser') setSelectedVoiceId(voiceId);
    try {
      await apiRequest('/api/v1/voice/voices', {
        method: 'PUT',
        body: JSON.stringify({
          personaId,
          engine,
          voiceId,
        }),
      });
    } catch {
      // Non-blocking.
    }
  }, [personaId, selectedVoiceId]);

  const stopGeneration = useCallback(() => {
    abortRef.current?.abort();
    abortRef.current = null;
    stopAudioPlayback();
    setSending(false);
    setMessages((prev) => prev.map((m) => (m.statusText ? { ...m, statusText: undefined } : m)));
  }, [setMessages, stopAudioPlayback]);

  const streamRound = useCallback(async (
    nextHistory: ChatMessage[],
    imagesForLastUser: string[],
    ensuredSessionId: string,
    draftBackup?: { text: string; images: string[] },
  ) => {
    const assistantMsgId = `a_${Date.now()}`;
    const placeholder: ChatMessage = {
      id: assistantMsgId,
      role: 'assistant',
      text: '',
      statusText: '正在思考…',
      createdAt: Date.now(),
    };
    setMessages([...nextHistory, placeholder]);
    setSending(true);
    setError('');
    if (callModeRef.current || autoTts) {
      stopAudioPlayback();
    }

    const controller = new AbortController();
    abortRef.current = controller;
    let completedAssistantMsg: ChatMessage | null = null;
    let accumulatedText = '';
    let spokenOffset = 0;
    let receivedTerminalEvent = false;
    const coalescer = createStreamDeltaCoalescer((pending) => {
      setMessages((prev) =>
        updateTailMessage(prev, assistantMsgId, (m) => ({
          ...m,
          statusText: undefined,
          text: m.text + pending,
        })),
      );
    });

    const flushTtsSentences = (flushTail: boolean) => {
      if (!autoTts && !callModeRef.current) return;
      const pendingSlice = accumulatedText.slice(spokenOffset);
      if (!pendingSlice) return;
      if (flushTail) {
        spokenOffset = accumulatedText.length;
        enqueueTtsText(pendingSlice, assistantMsgId);
        return;
      }
      const match = pendingSlice.match(/^([\s\S]*?[。！？!?；;\n])/);
      if (match && match[1]) {
        const sentence = match[1];
        spokenOffset += sentence.length;
        if (sentence.trim().length >= 2) {
          enqueueTtsText(sentence, assistantMsgId);
        }
      }
    };

    try {
      const lastUserId = nextHistory[nextHistory.length - 1]?.id;
      const recentForAPI = nextHistory.slice(partyMode ? -1 : -8).map((item) => {
        const tonePrefix =
          item.id === lastUserId && replyToneMode === 'concise'
            ? '（请用1~2句简短直给重点回答）\n'
            : item.id === lastUserId && replyToneMode === 'deep'
              ? '（请展开细节、思路和具体建议详细聊）\n'
              : '';
        if (item.id === lastUserId && item.images && item.images.length > 0) {
          const parts: Array<Record<string, unknown>> = [];
          if (item.text) parts.push({ type: 'text', text: tonePrefix + item.text });
          item.images.forEach((url) => parts.push({ type: 'image_url', image_url: { url } }));
          return { role: item.role, content: parts };
        }
        return { role: item.role, content: tonePrefix + (item.text || '（图片消息）') };
      });

      const response = await fetch(resolveApiUrl('/api/v1/mobile/chat/stream'), {
        method: 'POST',
        signal: controller.signal,
        headers: buildClientAuthHeaders({
          accept: 'text/event-stream',
          'content-type': 'application/json',
        }),
        body: JSON.stringify({
          personaId,
          styleId: activeStyleId || undefined,
          sessionId: ensuredSessionId,
          bubbleMode,
          partyPersonaIds: partyMode ? partyPersonaIds : undefined,
          messages: recentForAPI,
          images: imagesForLastUser,
        }),
      });

      if (!response.ok || !response.body) {
        const errPayload = (await response.json().catch(() => null)) as { error?: { message?: string } } | null;
        throw new Error(errPayload?.error?.message || `发送失败 (${response.status})`);
      }

      const reader = response.body.getReader();
      const decoder = new TextDecoder();
      let buffer = '';

      const handleEvent = (eventName: string, rawData: string) => {
        let parsed: Record<string, unknown> = {};
        try {
          parsed = JSON.parse(rawData) as Record<string, unknown>;
        } catch {
          return;
        }
        if (eventName === 'status') {
          const msg = typeof parsed.message === 'string'
            ? parsed.message
            : typeof parsed.status === 'string'
              ? parsed.status
              : '思考中…';
          setMessages((prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, statusText: msg })));
        } else if (eventName === 'delta') {
          const delta = typeof parsed.delta === 'string' ? parsed.delta : '';
          if (delta) {
            accumulatedText += delta;
            flushTtsSentences(false);
            coalescer.push(delta);
          }
        } else if (eventName === 'done') {
          coalescer.flush();
          receivedTerminalEvent = true;
          const finalText = typeof parsed.reply === 'string' ? parsed.reply : '';
          const finalInnerThought = typeof parsed.innerThought === 'string' ? parsed.innerThought.trim() : '';
          const finalSegments = Array.isArray(parsed.segments) ? (parsed.segments as string[]) : undefined;
          const finalAttachments = Array.isArray(parsed.attachments)
            ? (parsed.attachments as ChatAttachment[])
            : undefined;
          const partyReplies = Array.isArray(parsed.partyReplies)
            ? (parsed.partyReplies as PartyTurnReply[])
            : undefined;
          const autoCaptured = parsed.autoCaptured && typeof parsed.autoCaptured === 'object'
            ? (parsed.autoCaptured as ChatAutoCapture)
            : undefined;
          const webRead = parsed.webRead && typeof parsed.webRead === 'object'
            ? (parsed.webRead as WebReadMeta)
            : undefined;
          const moodLabel = typeof parsed.moodLabel === 'string' ? parsed.moodLabel : '';
          if (autoCaptured?.memory) {
            const memSummary = autoCaptured.memory.title || autoCaptured.memory.content;
            void notifyDesktop('阿栖记下啦', memSummary);
            toast.notify({
              title: '已自动记入长期记忆',
              description: memSummary.slice(0, 64),
              tone: 'success',
              duration: 3600,
            });
          }
          const nextAssistant: ChatMessage = {
            id: assistantMsgId,
            role: 'assistant',
            text: finalText || accumulatedText || '（已收到）',
            mood: moodLabel || undefined,
            innerThought: finalInnerThought || undefined,
            segments: finalSegments,
            attachments: finalAttachments,
            autoCaptured,
            partyReplies,
            webRead,
            createdAt: Date.now(),
          };
          completedAssistantMsg = nextAssistant;
          setMessages((prev) =>
            updateTailMessage(prev, assistantMsgId, (m) => ({
              ...m,
              text: finalText || m.text || nextAssistant.text,
              mood: nextAssistant.mood,
              innerThought: finalInnerThought || m.innerThought,
              segments: finalSegments,
              attachments: finalAttachments,
              autoCaptured,
              partyReplies: partyReplies || m.partyReplies,
              webRead,
              usedMemories: Array.isArray(parsed.usedMemories) ? (parsed.usedMemories as UsedMemoryRef[]) : m.usedMemories,
              statusText: undefined,
            })),
          );
          if (moodLabel) {
            setCompanionState((prev) => ({ ...prev, moodLabel }));
          }
          if (finalText.length > accumulatedText.length) {
            accumulatedText = finalText;
          }
          if (partyReplies && partyReplies.length > 0 && (autoTts || callModeRef.current)) {
            partyReplies.forEach((turn) => {
              enqueueTtsText(turn.text, assistantMsgId, { personaId: turn.personaId, voiceId: turn.voiceId });
            });
          } else {
            flushTtsSentences(true);
          }
          void refreshState(personaId, ensuredSessionId);
          void loadSessionsList(sessionQuery);
          if (finalAttachments?.some((att) => att.avatarApplied)) {
            visualCardRefreshRef.current();
            setInspectorRefreshKey((k) => k + 1);
          }
        } else if (eventName === 'error') {
          coalescer.flush();
          receivedTerminalEvent = true;
          const msg = typeof parsed.message === 'string' ? parsed.message : '生成异常';
          throw new Error(msg);
        }
      };

      while (true) {
        const { value, done } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const blocks = buffer.split(/\r?\n\r?\n/);
        buffer = blocks.pop() || '';
        for (const block of blocks) {
          let evName = 'message';
          const dataLines: string[] = [];
          for (const line of block.split(/\r?\n/)) {
            if (line.startsWith('event:')) evName = line.slice(6).trim();
            else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
          }
          if (dataLines.length) handleEvent(evName, dataLines.join('\n'));
        }
      }

      coalescer.flush();

      if (!receivedTerminalEvent && !controller.signal.aborted) {
        const partial = accumulatedText.trim();
        setMessages((prev) =>
          updateTailMessage(prev, assistantMsgId, (m) => ({
            ...m,
            statusText: undefined,
            text: partial
              ? `${partial}\n\n> 连接提前中断，你可以点击下方「重说」继续。`
              : '连接意外中断，未能收到完整回复，请重试。',
          })),
        );
        setError('流式传输在完成前断开，请重试或继续。');
      }

      if (completedAssistantMsg) {
        void notifyDesktop(currentPersona?.name || '阿栖回复了你', (completedAssistantMsg as ChatMessage).text.slice(0, 72));
      }
    } catch (cause) {
      coalescer.cancel();
      if ((cause as { name?: string })?.name === 'AbortError') {
        setMessages((prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, statusText: undefined })));
      } else {
        setError(cause instanceof Error ? cause.message : '对话请求失败，请检查模型配置后重试。');
        if (draftBackup && currentScope.current === JSON.stringify([ensuredSessionId, personaId, partyMode ? [...partyPersonaIds].sort() : null])) {
          composerHostRef.current?.restoreDraftIfEmpty(draftBackup);
        }
        setMessages((prev) => prev.filter((m) => m.id !== assistantMsgId || Boolean(m.text)));
      }
    } finally {
      coalescer.cancel();
      abortRef.current = null;
      setSending(false);
      resumeCallAfterRound();
    }
  }, [activeStyleId, autoTts, bubbleMode, callModeRef, currentPersona?.name, enqueueTtsText, loadSessionsList, partyMode, partyPersonaIds, setMessages, personaId, refreshState, replyToneMode, resumeCallAfterRound, sessionQuery, stopAudioPlayback]);

  const sendMessage = useCallback(async (
    overrideText?: string,
    overrideImages?: string[],
    opts?: { rawText?: string; restoreOnError?: boolean },
  ) => {
    const trimmed = (overrideText ?? '').trim();
    const rawTrimmed = (opts?.rawText ?? trimmed).trim();
    const imagesToSend = overrideImages ?? [];
    if (!trimmed && !imagesToSend.length) return;

    // Meta Muse 非阻塞连续对话：正在回复时直接压入待发队列，不锁死思维流
    if (sendingRef.current) {
      setQueuedMessages((prev) => [
        ...prev,
        { scope: trackingScope, id: `q_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`, text: trimmed, images: imagesToSend },
      ]);
      toast.notify({ title: '已加入待发队列，上轮回复后自动发出', tone: 'info', duration: 1800 });
      return;
    }

    if (partyMode && !activeSessionId) { setError('请先选择一个会话再开启圆桌。'); return; }
    let sid = activeSessionId;
    if (!sid) {
      sid = await createNewSession(personaId);
    }

    const userMsg: ChatMessage = {
      id: `u_${Date.now()}`,
      role: 'user',
      text: trimmed,
      images: imagesToSend.length ? imagesToSend : undefined,
      createdAt: Date.now(),
    };
    const nextHistory = [...messagesRef.current, userMsg];
    if (nativeAssistant !== 'default') {
      const controller = new AbortController();
      abortRef.current = controller;
      setSending(true);
      setError('');
      setMessages(nextHistory);
      let nativeCoalescer: ReturnType<typeof createStreamDeltaCoalescer> | null = null;
      try {
        const prevThread = nativeThreads[nativeAssistant] || '';
        const otherAgent = nativeAssistant === 'codex' ? 'dsh' : 'codex';
        const handoffFrom = !prevThread ? (nativeThreads[otherAgent] || '') : '';
        const assistantMsgId = `native_${Date.now()}`;
        const resp = await fetch(resolveApiUrl('/api/v1/chat/native-turn'), {
          method: 'POST',
          signal: controller.signal,
          credentials: 'same-origin',
          headers: buildClientAuthHeaders({
            'Content-Type': 'application/json',
            Accept: 'text/event-stream, application/json',
          }),
          body: JSON.stringify({
            sessionId: sid,
            agent: nativeAssistant,
            question: trimmed,
            projectId: activeProjectId,
            includeProjectRules,
            includeConfirmedResults: includeProjectRules,
            threadId: prevThread,
            handoffFromThread: handoffFrom,
          }),
        });
        const ct = resp.headers.get('content-type') || '';
        if (!resp.ok) {
          let errMsg = `原生助手请求失败（HTTP ${resp.status}）`;
          try {
            const payload = await resp.json() as { error?: { message?: string } };
            if (payload?.error?.message) errMsg = payload.error.message;
          } catch {
            // ignore non-json error body
          }
          throw new Error(errMsg);
        }
        if (ct.includes('text/event-stream') && resp.body) {
          let streamedText = '';
          let doneRes: {
            agent?: string;
            state?: string;
            thread?: string;
            reply?: string;
            receipt?: ExecutionReceiptItem;
          } | null = null;
          setMessages((prev) => [
            ...prev,
            { id: assistantMsgId, role: 'assistant', text: '', createdAt: Date.now() },
          ]);
          nativeCoalescer = createStreamDeltaCoalescer((pending) => {
            streamedText += pending;
            const latest = streamedText;
            setMessages((prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, text: latest })));
          });
          const reader = resp.body.getReader();
          const decoder = new TextDecoder();
          let buf = '';
          const processFrame = (rawFrame: string) => {
            let evName = 'message';
            const dataLines: string[] = [];
            for (const line of rawFrame.split(/\r?\n/)) {
              if (line.startsWith('event:')) evName = line.slice(6).trim();
              else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
            }
            if (!dataLines.length) return;
            const parsed = JSON.parse(dataLines.join('\n')) as Record<string, unknown>;
            if (evName === 'delta') {
              const chunk = String(parsed.text || '');
              if (chunk) {
                nativeCoalescer?.push(chunk);
              }
            } else if (evName === 'receipt' && parsed.id) {
              const item = parsed as unknown as ExecutionReceiptItem;
              setSessionReceipts((prev) => [item, ...prev.filter((x) => x.id !== item.id)]);
            } else if (evName === 'done') {
              nativeCoalescer?.flush();
              doneRes = parsed as unknown as typeof doneRes;
            } else if (evName === 'error') {
              nativeCoalescer?.flush();
              throw new Error(String(parsed.message || '原生助手调用失败，已保留原草稿'));
            }
          };
          while (true) {
            const { value, done } = await reader.read();
            if (done) break;
            buf += decoder.decode(value, { stream: true });
            let sep = buf.indexOf('\n\n');
            while (sep >= 0) {
              const chunk = buf.slice(0, sep).trim();
              buf = buf.slice(sep + 2);
              if (chunk) processFrame(chunk);
              sep = buf.indexOf('\n\n');
            }
          }
          if (buf.trim()) processFrame(buf.trim());
          nativeCoalescer.flush();
          const finalRes = doneRes as { thread?: string; reply?: string; state?: string; receipt?: ExecutionReceiptItem } | null;
          if (finalRes?.thread) {
            setNativeThreads((prev) => ({ ...prev, [nativeAssistant]: finalRes.thread! }));
          }
          if (finalRes?.receipt) {
            setSessionReceipts((prev) => [finalRes.receipt!, ...prev.filter((x) => x.id !== finalRes.receipt!.id)]);
          }
          const finalText = finalRes?.reply || streamedText || `[${nativeAssistant.toUpperCase()} 状态：${finalRes?.state || 'completed'}]`;
          setMessages((prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, text: finalText })));
        } else {
          const envelope = await resp.json() as {
            data?: {
              agent: string;
              state: string;
              thread: string;
              turn: string;
              reply: string;
              receipt?: ExecutionReceiptItem;
            };
          };
          const res = envelope.data;
          if (res?.thread) {
            setNativeThreads((prev) => ({ ...prev, [nativeAssistant]: res.thread }));
          }
          if (res?.receipt) {
            setSessionReceipts((prev) => [res.receipt!, ...prev.filter((x) => x.id !== res.receipt!.id)]);
          }
          setMessages((prev) => [
            ...prev,
            {
              id: assistantMsgId,
              role: 'assistant',
              text: res?.reply || `[${nativeAssistant.toUpperCase()} 状态：${res?.state || 'unknown'}]`,
              createdAt: Date.now(),
            },
          ]);
        }
      } catch (err) {
        nativeCoalescer?.cancel();
        if ((err as { name?: string })?.name !== 'AbortError') {
          if (opts?.restoreOnError) {
            composerHostRef.current?.restoreDraftIfEmpty({ text: rawTrimmed, images: imagesToSend });
          }
          setError(err instanceof Error ? err.message : '原生助手调用失败，已保留原草稿');
        }
      } finally {
        nativeCoalescer?.cancel();
        abortRef.current = null;
        setSending(false);
      }
      return;
    }
    await streamRound(
      nextHistory,
      imagesToSend,
      sid,
      opts?.restoreOnError ? { text: rawTrimmed, images: imagesToSend } : undefined,
    );
  }, [activeProjectId, activeSessionId, createNewSession, includeProjectRules, nativeAssistant, nativeThreads, trackingScope, partyMode, personaId, setMessages, streamRound]);

  const handleSubmitComposerDraft = useCallback(
    (payload: ComposerSubmitPayload) =>
      sendMessage(payload.text, payload.images, {
        rawText: payload.rawText,
        restoreOnError: true,
      }),
    [sendMessage],
  );

  useEffect(() => {
    if (sending || queuedMessages.length === 0) return;
    const nextItem = queuedMessages.find(q => q.scope === trackingScope);
    if (nextItem) {
      setQueuedMessages(prev => prev.filter(q => q.id !== nextItem.id));
      void sendMessage(nextItem.text || '请帮我看一下这张图片', nextItem.images);
    }
  }, [queuedMessages, trackingScope, sendMessage, sending]);

  const queuedPromptPreviews = useMemo<QueuedPromptPreview[]>(
    () => queuedMessages.filter(q => q.scope === trackingScope).map((q) => ({ id: q.id, text: q.text, imageCount: q.images.length || undefined })),
    [queuedMessages, trackingScope],
  );

  const handleRemoveQueued = useCallback((id: string) => {
    setQueuedMessages((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const handleEditQueued = useCallback((id: string) => {
    setQueuedMessages((prev) => {
      const target = prev.find((item) => item.id === id);
      if (target) {
        setComposerDraft((cur) => (cur.trim() ? `${cur}\n${target.text}` : target.text));
        if (target.images.length) {
          addComposerImages(target.images);
        }
        composerHostRef.current?.focus();
      }
      return prev.filter((item) => item.id !== id);
    });
  }, [addComposerImages, setComposerDraft]);

  const handleOpenSideChat = useCallback((msg: ChatMessage) => {
    const clean = stripMoodTag(msg.text || '');
    if (!clean) return;
    setSideChatAnchor({ id: msg.id, role: msg.role, text: clean });
  }, []);

  const handleCloseSideChat = useCallback(() => {
    setSideChatAnchor(null);
  }, []);

  const handleBringSideChatToMain = useCallback((summary: string) => {
    composerHostRef.current?.setQuote(summary);
    composerHostRef.current?.focus();
  }, []);

  const regenerateLast = useCallback(async () => {
    const list = messagesRef.current;
    if (sendingRef.current || !list.length) return;
    let trimIdx = list.length - 1;
    while (trimIdx >= 0 && list[trimIdx].role === 'assistant') {
      trimIdx -= 1;
    }
    if (trimIdx < 0) return;
    const baseHistory = list.slice(0, trimIdx + 1);
    const lastUserImages = baseHistory[baseHistory.length - 1]?.images || [];
    await streamRound(baseHistory, lastUserImages, activeSessionId);
  }, [activeSessionId, streamRound]);

  const copyMessage = useCallback((msg: ChatMessage) => {
    const finish = () => {
      setCopiedMsgId(msg.id);
      if (copiedMsgTimerRef.current !== null) {
        window.clearTimeout(copiedMsgTimerRef.current);
      }
      copiedMsgTimerRef.current = window.setTimeout(() => {
        copiedMsgTimerRef.current = null;
        setCopiedMsgId('');
      }, 1500);
    };
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(msg.text).then(finish).catch(() => {
        if (copyTextFallback(msg.text)) finish();
      });
      return;
    }
    if (copyTextFallback(msg.text)) finish();
  }, []);

  const saveMessageToMemory = useCallback(async (msg: ChatMessage): Promise<boolean> => {
    const cleanLine = msg.text.replace(/\s+/g, ' ').trim();
    if (!cleanLine) return false;
    const title = cleanLine.slice(0, 22) + (cleanLine.length > 22 ? '…' : '');
    try {
      await apiRequest('/api/v1/relationship/memories', {
        method: 'POST',
        body: JSON.stringify({
          personaId,
          category: 'shared_moment',
          title,
          content: cleanLine.slice(0, 600),
          importance: 4,
          pinned: false,
        }),
      });
      await refreshState(personaId, activeSessionId);
      toast.notify({ title: '已记入长期记忆', description: title, tone: 'success', duration: 2800 });
      return true;
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '记入长期记忆失败');
      return false;
    }
  }, [activeSessionId, personaId, refreshState]);

  const togglePartyPersona = useCallback((id: string) => {
    setPartyPersonaIds((prev) => {
      if (prev.includes(id)) {
        if (prev.length <= 2) return prev;
        return prev.filter((item) => item !== id);
      }
      if (prev.length >= 4) {
        return [...prev.slice(1), id];
      }
      return [...prev, id];
    });
  }, []);

  const insertPartyMention = useCallback((name: string) => {
    setComposerDraft((prev) => `${prev ? `${prev} ` : ''}@${name} `);
    composerHostRef.current?.focus();
  }, [setComposerDraft]);

  const saveWebToKnowledge = useCallback(async (url: string): Promise<string | null> => {
    try {
      const res = await apiRequest<{ savedDocId?: string }>('/api/v1/reader/extract', {
        method: 'POST',
        body: JSON.stringify({ url, saveToKnowledge: true }),
      });
      toast.notify({ title: '已存入知识库', description: '后续对话可直接检索这篇网页内容', tone: 'success', duration: 2800 });
      return res.savedDocId || 'saved';
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '保存网页到知识库失败');
      return null;
    }
  }, []);

  const saveMessageToSpace = useCallback(async (msg: ChatMessage): Promise<boolean> => {
    const cleanText = msg.text.trim();
    if (!cleanText) return false;
    const firstLine = cleanText.split('\n')[0].replace(/[#*`>]/g, '').trim();
    const title = firstLine.slice(0, 28) + (firstLine.length > 28 ? '…' : '');
    try {
      await apiRequest('/api/v1/workbench/notes', {
        method: 'POST',
        body: JSON.stringify({
          title: title || '对话灵感记录',
          content: cleanText,
          tags: ['对话沉淀', currentPersona?.name || personaId],
        }),
      });
      toast.notify({ title: '已存入个人空间笔记', description: title || '对话灵感记录', tone: 'success', duration: 2800 });
      return true;
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '存入个人空间失败');
      return false;
    }
  }, [currentPersona?.name, personaId]);

  const handleToggleMini = useCallback(async () => {
    const next = await setDesktopMiniMode(!miniMode);
    setMiniMode(next);
    if (next) {
      setPetMode(false);
      setSidebarOpen(false);
    }
  }, [miniMode]);

  const handleTogglePet = useCallback(async () => {
    const next = await setDesktopPetMode(!petMode);
    setPetMode(next);
    if (next) {
      setMiniMode(false);
      setSidebarOpen(false);
    }
  }, [petMode]);

  const handleTogglePinWindow = useCallback(async () => {
    const next = await toggleDesktopAlwaysOnTop();
    setAlwaysOnTop(next);
  }, []);

  const handleToggleStartInPetMode = useCallback(async (enabled: boolean) => {
    const next = await setDesktopStartInPetMode(enabled);
    setStartInPetMode(Boolean(next.startInPetMode));
  }, []);

  const handlePasteClipboard = useCallback(async () => {
    const imgUri = await readDesktopClipboardImage();
    if (imgUri) {
      addComposerImages([imgUri]);
      return;
    }
    const text = await readDesktopClipboardText();
    if (text.trim()) {
      setComposerDraft((prev) => (prev ? `${prev}\n${text.trim()}` : text.trim()));
    } else {
      setError('剪贴板里还没有截图或文字内容');
    }
  }, [addComposerImages, setComposerDraft]);

  const handleCaptureScreen = useCallback(async () => {
    const imgUri = await captureDesktopScreen();
    if (imgUri) {
      addComposerImages([imgUri]);
      composerHostRef.current?.focus();
    } else {
      setError('未能截取桌面画面，可在桌面端使用截屏直问');
    }
  }, [addComposerImages]);

  useEffect(() => {
    sendMessageRef.current = sendMessage;
  });

  const handleQuickFillPrompt = useCallback((prefix: string, selectPrefix = true) => {
    setWorkspaceTab('chat');
    setComposerDraft(prefix);
    window.setTimeout(() => {
      const el = composerInputRef.current;
      if (!el) return;
      el.focus();
      if (selectPrefix) {
        el.setSelectionRange(0, prefix.length);
      } else {
        el.setSelectionRange(prefix.length, prefix.length);
      }
    }, 50);
  }, [setComposerDraft]);

  useEffect(() => {
    const controller = new AbortController();
    void apiRequest<{ items: WorkspaceProject[] }>('/api/v1/projects', {
      signal: controller.signal,
    })
      .then((res) => {
        if (!controller.signal.aborted) setProjects(res.items || []);
      })
      .catch(() => {});
    return () => {
      controller.abort();
    };
  }, []);

  useEffect(() => {
    setCompletionBannerDismissed(false);
    if (!activeSessionId) {
      setSessionReceipts([]);
      setSessionDelegations([]);
      return;
    }
    const controller = new AbortController();
    void apiRequest<{ items: ExecutionReceiptItem[] }>(
      `/api/v1/execution-receipts?sessionId=${encodeURIComponent(activeSessionId)}`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) setSessionReceipts(res.items || []);
      })
      .catch(() => {});
    void apiRequest<{ items: SwarmDelegationItem[] }>(
      `/api/v1/swarm/delegations?sessionId=${encodeURIComponent(activeSessionId)}`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) setSessionDelegations(res.items || []);
      })
      .catch(() => {});
    return () => {
      controller.abort();
    };
  }, [activeSessionId]);

  useEffect(() => {
    if (sending || !activeSessionId) return;
    const controller = new AbortController();
    void apiRequest<{ items: SwarmDelegationItem[] }>(
      `/api/v1/swarm/delegations?sessionId=${encodeURIComponent(activeSessionId)}`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) setSessionDelegations(res.items || []);
      })
      .catch(() => {});
    return () => {
      controller.abort();
    };
  }, [sending, activeSessionId]);

  const hasRunningDelegation = sessionDelegations.some(
    (d) => d.state === 'running' || d.state === 'queued',
  );
  useEffect(() => {
    if (!hasRunningDelegation || !activeSessionId) return;
    const timer = window.setInterval(() => {
      void apiRequest<{ items: SwarmDelegationItem[] }>(
        `/api/v1/swarm/delegations?sessionId=${encodeURIComponent(activeSessionId)}`,
      )
        .then((res) => setSessionDelegations(res.items || []))
        .catch(() => {});
    }, 5000);
    return () => window.clearInterval(timer);
  }, [hasRunningDelegation, activeSessionId]);

  const companionTaskPhase = useMemo(
    () => deriveCompanionTaskPhase(sessionDelegations, sessionReceipts),
    [sessionDelegations, sessionReceipts],
  );

  const handleQuickSwitchPersona = useCallback(async (nextPersonaId: string, stayHome = false) => {
    setPersonaMenuOpen(false);
    if (nextPersonaId === '__direct__') {
      if (!stayHome) setWorkspaceTab('chat');
      setPersonaId('__direct__');
      toast.notify({ title: '已切换为无角色直聊模式', tone: 'info', duration: 2200 });
      window.setTimeout(() => composerInputRef.current?.focus(), 60);
      return;
    }
    if (!nextPersonaId || nextPersonaId === personaId) return;
    if (!stayHome) setWorkspaceTab('chat');
    setPersonaId(nextPersonaId);
    const targetName = personas.find((p) => p.id === nextPersonaId)?.name || nextPersonaId;
    const existingSession = sessions.find((s) => s.personaId === nextPersonaId);
    if (existingSession) {
      await openSession(existingSession.id);
    } else {
      await createNewSession(nextPersonaId);
    }
    toast.notify({ title: `已切换至 ${targetName}`, tone: 'info', duration: 2200 });
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [createNewSession, openSession, personaId, personas, sessions]);

  const handleCreateWork = useCallback((msg: ChatMessage) => {
    setOpenWorkId('');
    setWorkSeed({ text: stripMoodTag(msg.text).trim(), source: msg.id });
    setWorkspaceTab('goals');
  }, []);

  const handleQuoteMessage = useCallback((msg: ChatMessage) => {
    const clean = stripMoodTag(msg.text).replace(/\s+/g, ' ').trim();
    if (!clean) return;
    composerHostRef.current?.setQuote(clean.length > 110 ? `${clean.slice(0, 110)}…` : clean);
    composerHostRef.current?.focus();
  }, []);

  const handleEditUserMessage = useCallback((msg: ChatMessage) => {
    if (!msg.text) return;
    setComposerDraft(msg.text);
    composerHostRef.current?.focus({ start: msg.text.length, end: msg.text.length });
  }, [setComposerDraft]);

  const handleRecallLastUserMessage = useCallback((): string | null => {
    const list = messagesRef.current;
    for (let i = list.length - 1; i >= 0; i -= 1) {
      if (list[i].role === 'user' && list[i].text.trim()) {
        return list[i].text;
      }
    }
    return null;
  }, []);

  const slashCommands = useMemo<SlashCommandItem[]>(
    () => [
      { id: 'switch-persona', trigger: '/switch', label: '快速切换伴侣角色', description: '一键切换其他角色或打开角色库', group: '角色' },
      { id: 'call', trigger: '/call', label: '全双工语音通话', description: '立即接通或挂断实时语音通话', group: '语音' },
      { id: 'toggle-tts', trigger: '/tts', label: '开关自动语音朗读', description: '让每条新回复自动用角色声线播报', group: '语音' },
      { id: 'retry', trigger: '/retry', label: '重新生成上一条回复', description: '不满意上一句回答？让伴侣重说一次', group: '对话' },
      { id: 'wardrobe', trigger: '/skin', label: '换肤与动态形象工坊', description: '切换皮肤预设、动态着色器、壁纸与 8 态视频', group: '外观' },
      { id: 'rename', trigger: '/name', label: '修改伴侣名称', description: '预填对话指令，直接输入新名字', group: '角色' },
      { id: 'avatar', trigger: '/avatar', label: '更改虚拟形象', description: '用一句话描述或调整当前伴侣形象', group: '角色' },
      { id: 'voice', trigger: '/voice', label: '更换语音音色', description: '快速切换声线或微调语音风格', group: '角色' },
      { id: 'new-chat', trigger: '/new', label: '开启新对话', description: '创建一个干净的主题对话会话', group: '工作区' },
      { id: 'goals', trigger: '/goals', label: '打开事务与提醒', description: '查看正在追踪的目标、待办与定期提醒', group: '工作区' },
      { id: 'space', trigger: '/space', label: '打开动态与空间', description: '查看最近动态、个人空间笔记与沉淀知识', group: '工作区' },
      { id: 'memories', trigger: '/memory', label: '查看长期记忆', description: '查阅和编辑伴侣记忆与关系图谱', group: '工作区' },
      { id: 'admin', trigger: '/admin', label: '打开控制中心', description: '进入模型路由、渠道接入与系统设置', group: '系统' },
    ],
    [],
  );

  const handleSlashCommand = useCallback(
    (id: string) => {
      switch (id) {
        case 'switch-persona':
          if (personas.length > 1) {
            setPersonaMenuOpen(true);
          } else {
            setPersonaGalleryOpen(true);
          }
          break;
        case 'call':
          toggleCallMode();
          break;
        case 'toggle-tts':
          setAutoTts((v) => {
            const next = !v;
            toast.notify({ title: next ? '已开启自动语音朗读' : '已关闭自动语音朗读', tone: 'info', duration: 2200 });
            return next;
          });
          break;
        case 'retry':
          void regenerateLast();
          break;
        case 'wardrobe':
          setWorkshop('wardrobe');
          break;
        case 'rename':
          handleQuickFillPrompt('把你的名称改为 ');
          break;
        case 'avatar':
          handleQuickFillPrompt('把虚拟形象改成 ');
          break;
        case 'voice':
          handleQuickFillPrompt('把你的语音换成 ');
          break;
        case 'new-chat':
          setWorkspaceTab('chat');
          void createNewSession();
          break;
        case 'goals':
          setWorkspaceTab('goals');
          break;
        case 'space':
          setWorkspaceTab('space');
          break;
        case 'memories':
          setMemoryDrawerOpen(true);
          break;
        case 'admin':
          onOpenAdmin();
          break;
      }
    },
    [createNewSession, handleQuickFillPrompt, onOpenAdmin, personas.length, regenerateLast, toggleCallMode],
  );

  const commandEntries = useMemo<ChatCommandEntry[]>(() => {
    const list: ChatCommandEntry[] = [
      {
        id: 'new-session',
        group: '常用操作',
        label: '开启新对话',
        keywords: 'new chat session conversation 新建 对话 聊天 开新窗口',
        shortcut: ['Alt', 'N'],
      },
      {
        id: 'search-chat',
        group: '常用操作',
        label: '搜索当前对话消息',
        keywords: 'search find filter message 搜索 查找 筛选 消息',
        shortcut: ['/'],
      },
      {
        id: 'undo-last',
        group: '常用操作',
        label: '撤销上次操作',
        keywords: 'undo rollback revert 撤销 撤回 恢复',
        shortcut: ['Ctrl', 'Z'],
      },
      {
        id: 'retry-last',
        group: '常用操作',
        label: '重新生成上一条回复',
        keywords: 'retry regenerate redo 重说 重试 重新生成',
      },
      {
        id: 'export-md',
        group: '常用操作',
        label: '导出当前对话为 Markdown',
        keywords: 'export markdown md backup 导出 备份 记录',
      },
      {
        id: 'tab-chat',
        group: '工作区',
        label: '切到协作对话',
        keywords: 'chat dialogue conversation 对话 聊天 主舱',
      },
      {
        id: 'tab-goals',
        group: '工作区',
        label: '打开事务与提醒',
        keywords: 'goals tasks work todo reminders 事务 目标 待办 提醒',
      },
      {
        id: 'tab-space',
        group: '工作区',
        label: '打开资料与项目规则',
        keywords: 'space docs rules materials knowledge 资料 空间 知识库 规则',
      },
      {
        id: 'tab-homestead',
        group: '工作区',
        label: '打开 3D 家园',
        keywords: 'homestead home room 3d 家园 房间 小屋',
      },
      {
        id: 'tab-presence',
        group: '工作区',
        label: '切到全屏陪伴舞台',
        keywords: 'presence stage immersive 沉浸 舞台 全屏',
      },
      {
        id: 'toggle-sidebar',
        group: '工作区',
        label: sidebarOpen ? '收起历史对话面板' : '展开历史对话面板',
        keywords: 'sidebar drawer history 历史 对话 侧栏 面板',
      },
      {
        id: 'toggle-color-scheme',
        group: '外观风格',
        label: isDark ? '切换为浅色模式' : '切换为暗色模式',
        keywords: 'theme dark light mode color 明暗 浅色 暗色 深色 夜间 主题',
      },
      ...DEFAULT_BUNDLES.map((bundle) => ({
        id: `bundle:${bundle.id}`,
        group: '外观风格',
        label: `套用风格 · ${bundle.label}`,
        keywords: `style bundle theme preset ${bundle.id} ${bundle.label} ${bundle.description || ''} 风格 外观 主题 皮肤`,
      })),
      {
        id: 'persona-gallery',
        group: '伴侣与工具',
        label: '打开角色库与 6 维工坊',
        keywords: 'persona workshop gallery create 角色 创意工坊 工坊 人设',
      },
      {
        id: 'wardrobe',
        group: '伴侣与工具',
        label: '打开皮肤与 Live2D 形象',
        keywords: 'wardrobe skin live2d avatar wallpaper 壁纸 皮肤 形象 换装',
      },
      {
        id: 'memories',
        group: '伴侣与工具',
        label: '打开长期记忆与日记',
        keywords: 'memory diary relationship 记忆 日记 关系 档案',
      },
      {
        id: 'reminders',
        group: '伴侣与工具',
        label: '管理定时提醒',
        keywords: 'reminder alarm schedule 定时 提醒 闹钟',
      },
      {
        id: 'vault',
        group: '伴侣与工具',
        label: '打开隐私与密钥保险柜',
        keywords: 'vault secret key password 保险柜 密钥 凭据 隐私',
      },
      {
        id: 'connectors',
        group: '伴侣与工具',
        label: '管理工具与 MCP 连接器',
        keywords: 'mcp connector tools skill 工具 连接器 扩展',
      },
      {
        id: 'call',
        group: '伴侣与工具',
        label: callMode ? '挂断语音通话' : '开启全双工语音通话',
        keywords: 'voice call phone talk 语音 通话 电话',
      },
      {
        id: 'toggle-autotts',
        group: '伴侣与工具',
        label: autoTts ? '关闭自动语音朗读' : '开启自动语音朗读',
        keywords: 'tts speak audio voice 朗读 播报 语音',
      },
      ...personas
        .filter((p) => p.id !== personaId)
        .map((p) => ({
          id: `persona:${p.id}`,
          group: '角色切换',
          label: `切换角色 · ${p.name || p.id}`,
          keywords: `persona switch role character ${p.name || ''} ${p.id} 切换 角色 伙伴`,
        })),
    ];
    if (desktopMode) {
      list.push({
        id: 'pet',
        group: '伴侣与工具',
        label: '收起为右下角桌面宠物',
        keywords: 'pet desktop mini 桌宠 桌面宠物',
      });
    }
    list.push(
      {
        id: 'prefs',
        group: '伴侣与工具',
        label: '打开偏好与主题设置',
        keywords: 'settings prefs preferences config 设置 偏好 配置 模型 声音',
        shortcut: ['Ctrl', ','],
      },
      {
        id: 'admin',
        group: '伴侣与工具',
        label: '打开管理控制中心',
        keywords: 'admin console control dashboard 控制台 管理 后台',
      },
    );
    return list;
  }, [autoTts, callMode, desktopMode, isDark, personaId, personas, sidebarOpen]);

  const filteredCommands = useMemo(() => {
    const q = commandQuery.trim();
    if (!q) return commandEntries;
    const ql = q.toLowerCase();
    return commandEntries
      .map((entry) => {
        const hay = `${entry.label} ${entry.keywords} ${entry.group}`;
        const exact = hay.toLowerCase().includes(ql) ? 2 : 0;
        const fuzzy = scoreFuzzyMatch(q, hay);
        return { entry, score: exact + fuzzy };
      })
      .filter((row) => row.score > 0.25)
      .sort((a, b) => b.score - a.score)
      .slice(0, 24)
      .map((row) => row.entry);
  }, [commandEntries, commandQuery]);

  const commandSuggestions = useMemo(() => {
    const q = commandQuery.trim();
    if (!q || filteredCommands.length > 0) return [];
    const fuzzy = findZeroResultSuggestions(q, commandEntries, {
      limit: 4,
      getText: (entry) => `${entry.label} ${entry.keywords}`,
    });
    return fuzzy.length ? fuzzy : commandEntries.slice(0, 4);
  }, [commandEntries, commandQuery, filteredCommands.length]);

  const handleCommandSelect = useCallback(
    (id: string) => {
      setCommandOpen(false);
      if (id.startsWith('persona:')) {
        void handleQuickSwitchPersona(id.slice('persona:'.length));
        return;
      }
      if (id.startsWith('bundle:')) {
        const bundleId = id.slice('bundle:'.length);
        const found = DEFAULT_BUNDLES.find((b) => b.id === bundleId);
        if (found) {
          applyBundle(found);
          toast.notify({ tone: 'success', title: `已切换风格：${found.label}`, duration: 2400 });
        }
        return;
      }
      switch (id) {
        case 'new-session':
          switchWorkspaceTab('chat');
          void createNewSession();
          break;
        case 'search-chat':
          switchWorkspaceTab('chat');
          setSearchOpen(true);
          break;
        case 'undo-last': {
          const undone = triggerLatestUndo();
          if (!undone) {
            toast.notify({ tone: 'info', title: '当前没有可撤销的操作', duration: 2000 });
          }
          break;
        }
        case 'toggle-color-scheme':
          toggleColorScheme();
          break;
        case 'persona-gallery':
          setPersonaGalleryOpen(true);
          break;
        case 'wardrobe':
          setWorkshop('wardrobe');
          break;
        case 'toggle-sidebar':
          switchWorkspaceTab('chat');
          setSidebarOpen((v) => !v);
          break;
        case 'tab-presence':
          switchWorkspaceTab('presence');
          break;
        case 'tab-homestead':
          setSidebarOpen(false);
          switchWorkspaceTab('homestead');
          break;
        case 'tab-chat':
          switchWorkspaceTab('chat');
          break;
        case 'tab-goals':
          switchWorkspaceTab('goals');
          break;
        case 'tab-space':
          switchWorkspaceTab('space');
          break;
        case 'toggle-autotts':
          setAutoTts((v) => {
            const next = !v;
            toast.notify({ title: next ? '已开启自动语音朗读' : '已关闭自动语音朗读', tone: 'info', duration: 2200 });
            return next;
          });
          break;
        case 'retry-last':
          void regenerateLast();
          break;
        case 'memories':
          setMemoryDrawerOpen(true);
          break;
        case 'reminders':
          setRemindersOpen(true);
          break;
        case 'vault':
          setSettingsTab('vault');
          setPrefsOpen(true);
          break;
        case 'connectors':
          setSettingsTab('connectors');
          setPrefsOpen(true);
          break;
        case 'call':
          toggleCallMode();
          break;
        case 'export-md':
          window.dispatchEvent(new CustomEvent('erdai:export-md-shortcut'));
          break;
        case 'pet':
          void handleTogglePet();
          break;
        case 'prefs':
          setSettingsTab('general');
          setPrefsOpen(true);
          break;
        case 'admin':
          onOpenAdmin();
          break;
      }
    },
    [
      applyBundle,
      createNewSession,
      handleQuickSwitchPersona,
      handleTogglePet,
      onOpenAdmin,
      regenerateLast,
      setPersonaGalleryOpen,
      switchWorkspaceTab,
      toast,
      toggleCallMode,
      toggleColorScheme,
    ],
  );

  const handleExportMarkdown = useCallback(() => {
    const list = messagesRef.current;
    if (!list.length) {
      setError('当前对话还没有消息可以导出');
      return;
    }
    const activeSess = sessions.find((s) => s.id === activeSessionId);
    const title = partyMode ? '圆桌讨论记录' : activeSess?.title?.trim() || currentPersona?.name || '对话记录';
    const lines = [
      `# ${title}`,
      '',
      `> 导出时间：${new Date().toLocaleString('zh-CN')} · 共 ${list.length} 条消息`,
      '',
    ];
    for (const msg of list) {
      const who = msg.role === 'user' ? '我' : partyMode ? '圆桌' : (currentPersona?.name || '助手');
      const when = new Date(msg.createdAt).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
      lines.push(`### ${who} · ${when}`, '', msg.text || '（图片/附件消息）', '');
    }
    const blob = new Blob([lines.join('\n')], { type: 'text/markdown;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${title.replace(/[\\/:*?"<>|]/g, '_')}.md`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1500);
    toast.notify({ title: '已导出 Markdown 记录', description: `${title}.md`, tone: 'success', duration: 2600 });
  }, [activeSessionId, currentPersona?.name, partyMode, sessions]);

  useEffect(() => {
    const onExport = () => handleExportMarkdown();
    window.addEventListener('erdai:export-md-shortcut', onExport);
    return () => window.removeEventListener('erdai:export-md-shortcut', onExport);
  }, [handleExportMarkdown]);

  const personaQuickPrompts = useMemo(
    () => buildPersonaQuickPrompts(currentPersona?.name),
    [currentPersona?.name],
  );

  const handleQuickApproval = useCallback(async (allow: boolean) => {
    if (!pendingApproval?.jobId) {
      dismissPendingApproval();
      return;
    }
    setApprovingQuick(true);
    try {
      await apiRequest('/api/v1/workbench/bridge-approve', {
        method: 'POST',
        body: JSON.stringify({
          jobId: pendingApproval.jobId,
          allow,
          note: allow ? '在场舞台批准执行' : '在场舞台驳回',
        }),
      });
      dismissPendingApproval();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '审批操作失败');
    } finally {
      setApprovingQuick(false);
    }
  }, [dismissPendingApproval, pendingApproval?.jobId]);

  const filteredMessages = useMemo(() => {
    const q = msgQuery.trim().toLowerCase();
    if (!q) return messages;
    return messages.filter((m) => (m.text || '').toLowerCase().includes(q));
  }, [messages, msgQuery]);

  const lastAssistant = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'assistant') return messages[i];
    }
    return null;
  }, [messages]);
  const livePresence = useMemo(
    () =>
      resolvePresenceState({
        hasPendingApproval: Boolean(pendingApproval),
        isSpeaking: Boolean(speakingMsgId),
        isListening: listening || recordingAudio,
        statusText: lastAssistant?.statusText,
        sending,
        moodLabel: companionState.moodLabel,
        moodCode: companionState.mood,
      }),
    [companionState.mood, companionState.moodLabel, lastAssistant?.statusText, listening, pendingApproval, recordingAudio, sending, speakingMsgId],
  );

  const visualCard = usePersonaVisualCard(personaId, currentPersona, livePresence.state);
  visualCardRefreshRef.current = visualCard.refresh;
  const isDefaultCompanion = !personaId || personaId === DEFAULT_COMPANION_PERSONA_ID;
  const resolvedAvatarVideoUrl = useMemo(() => {
    if (visualCard.liveMediaIsVideo && visualCard.liveMediaUrl) {
      return visualCard.liveMediaUrl;
    }
    const packStates = visualCard.pack?.mode === 'states' ? visualCard.pack.states : undefined;
    const stateCandidate = resolveStateMediaURL(packStates, livePresence.state);
    if (stateCandidate && isVideoMediaURL(stateCandidate)) {
      return stateCandidate;
    }
    if (visualCard.videoReferences[0]?.contentUrl) {
      return visualCard.videoReferences[0].contentUrl;
    }
    if (
      isDefaultCompanion ||
      (!visualCard.primaryImageUrl && !currentPersona?.avatarDataUri && !visualCard.liveMediaUrl)
    ) {
      return DEFAULT_COMPANION_VIDEO_URL;
    }
    return '';
  }, [
    currentPersona?.avatarDataUri,
    isDefaultCompanion,
    livePresence.state,
    visualCard.liveMediaIsVideo,
    visualCard.liveMediaUrl,
    visualCard.pack,
    visualCard.primaryImageUrl,
    visualCard.videoReferences,
  ]);
  const resolvedAvatarImageUrl =
    visualCard.primaryImageUrl ||
    (!visualCard.liveMediaIsVideo && visualCard.liveMediaUrl) ||
    currentPersona?.avatarDataUri ||
    (isDefaultCompanion || !resolvedAvatarVideoUrl ? DEFAULT_COMPANION_POSTER_URL : '');

  // 她嘴边的气泡：只冒真消息——主动关怀/提醒/任务事件（latestBubble）、
  // 刚送达的主动关怀消息（care_）、处理中的真实状态句；不编造状态文案。
  const presenceBubble = useMemo<PresenceBubble | null>(() => {
    if (latestBubble) {
      return {
        key: `evt:${latestBubble.title}:${latestBubble.text}:${messages.length}`,
        title: latestBubble.title,
        text: latestBubble.text,
      };
    }
    if (
      lastAssistant &&
      lastAssistant.id.startsWith('care_') &&
      Date.now() - lastAssistant.createdAt < 120000
    ) {
      return {
        key: lastAssistant.id,
        title: lastAssistant.mood || '主动关怀',
        text: lastAssistant.text.replace(/\*\*/g, '').slice(0, 120),
      };
    }
    if (sending && lastAssistant?.statusText) {
      return { key: `status:${lastAssistant.statusText}`, text: lastAssistant.statusText, sticky: true };
    }
    return null;
  }, [latestBubble, lastAssistant, messages.length, sending]);

  // 底部浮岛高度实测：消息区底部留白与她的位置都按真实高度走，岛变高不遮最后一条
  useEffect(() => {
    const dock = chatComposerDockRef.current;
    const view = chatViewRef.current;
    if (!dock || !view || workspaceTab !== 'chat') return;
    const apply = () => {
      view.style.setProperty('--nisoo-island-h', `${Math.ceil(dock.getBoundingClientRect().height)}px`);
    };
    apply();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(apply);
    ro.observe(dock);
    return () => ro.disconnect();
  }, [workspaceTab]);

  const activeStyleName = useMemo(
    () => stylePresets.find((s) => s.id === activeStyleId)?.name || '默认口吻',
    [activeStyleId, stylePresets],
  );

  const voiceName = useMemo(() => {
    const found =
      fishVoiceOptions.find((v) => v.id === selectedVoiceId) ||
      voiceOptions.find((v) => v.id === selectedVoiceId) ||
      grokVoiceOptions.find((v) => v.id === selectedVoiceId) ||
      geminiVoiceOptions.find((v) => v.id === selectedVoiceId);
    return found?.name || selectedVoiceId;
  }, [fishVoiceOptions, geminiVoiceOptions, grokVoiceOptions, selectedVoiceId, voiceOptions]);

  const headerWorkspaceTitle =
    workspaceTab === 'homestead'
      ? '家园 · 创意工坊'
      : workspaceTab === 'goals'
        ? '事务与提醒'
        : workspaceTab === 'space'
          ? '动态与空间'
          : workspaceTab === 'presence'
            ? '陪伴舞台'
            : workspaceTab === 'partners'
              ? '伙伴'
              : '对话';

  const handleOverviewSynced = useCallback((_count: number, approvals: number) => {
    setPendingApprovalCount(approvals);
  }, []);

  // 稳定化传给 React.memo 子组件的回调，防止输入打字触发整页重渲染
  const handleRailSelectChat = useCallback(() => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
  }, []);

  const handleOpenRoleLibrary = useCallback(() => {
    setSidebarOpen(false);
    setPersonaGalleryOpen(true);
  }, []);

  const handleRailToggleSearch = useCallback(() => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    setSearchOpen((v) => !v);
  }, []);

  useEffect(() => { setPlacement(null); }, [workspaceTab, personaId, homeRevision]);
  const handleSelectChatTab = useCallback(() => switchWorkspaceTab('chat'), [switchWorkspaceTab]);
  const handleSelectHomesteadTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('homestead');
  }, [switchWorkspaceTab]);
  const handleSelectSpaceTab = useCallback(() => switchWorkspaceTab('space'), [switchWorkspaceTab]);
  const handleSelectGoalsTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('goals');
  }, [switchWorkspaceTab]);
  const handleSelectPartnersTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('partners');
  }, [switchWorkspaceTab]);

  const handleCreateNewSessionAndChat = useCallback(() => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    void createNewSession();
  }, [createNewSession]);

  const handleTogglePetSafe = useCallback(() => {
    void handleTogglePet();
  }, [handleTogglePet]);

  const handleOpenSettingsTab = useCallback((tab: SettingsSectionId = 'general') => {
    setSidebarOpen(false);
    setSettingsTab(tab);
    setPrefsOpen(true);
  }, []);

  const handleOpenGeneralSettings = useCallback(() => {
    handleOpenSettingsTab('general');
  }, [handleOpenSettingsTab]);

  const handleOpenToolsSettings = useCallback(() => {
    handleOpenSettingsTab('connectors');
  }, [handleOpenSettingsTab]);

  const handleCollapseDesktopSidebar = useCallback(() => {
    setDesktopSidebarExpanded(false);
  }, []);

  const handleExpandDesktopSidebar = useCallback(() => {
    setSidebarOpen(false);
    setDesktopSidebarExpanded(true);
  }, []);

  const handleToggleHistorySidebar = useCallback(() => {
    setWorkspaceTab('chat');
    setSidebarOpen((open) => !open);
  }, []);

  const handleCloseSidebar = useCallback(() => {
    setSidebarOpen(false);
  }, []);

  const handleFocusProjectPrompt = useCallback(() => {
    setWorkspaceTab('chat');
    window.setTimeout(() => {
      composerInputRef.current?.focus();
    }, 40);
  }, []);

  const handleOpenHomeWorkshop = useCallback(() => {
    setWorkshop('home');
  }, []);

  const handleSelectHomesteadPersona = useCallback(
    (pid: string) => {
      void handleQuickSwitchPersona(pid, true);
    },
    [handleQuickSwitchPersona],
  );

  const handleOpenTrackedWork = useCallback(() => {
    if (!tracked?.id) return;
    setOpenWorkId(tracked.id);
    setWorkSeed(undefined);
    setWorkspaceTab('goals');
  }, [tracked?.id]);

  const handleDismissTrackedWork = useCallback(() => {
    setTracked(undefined);
  }, []);

  const handleReceiptUpdated = useCallback((updated: ExecutionReceiptItem) => {
    setSessionReceipts((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
  }, []);

  const handleConsumeWorkSeed = useCallback(() => {
    setWorkSeed(undefined);
  }, []);

  const handleReferenceWork = useCallback(
    (text: string, id: string) => {
      if (partyMode || currentScope.current !== trackingScope) return;
      trackWork(id);
      setComposerDraft((current) => (current ? `${current}\n${text}` : text));
    },
    [partyMode, setComposerDraft, trackWork, trackingScope],
  );

  const composerSetupHint = useMemo(
    () =>
      needsSetupBanner
        ? {
            onOpenSetup: () => setQuickSetupOpen(true),
            onDismiss: () => setSetupBannerDismissed(true),
          }
        : null,
    [needsSetupBanner],
  );

  const activeProjectName = useMemo(
    () => projects.find((p) => p.id === activeProjectId)?.name,
    [activeProjectId, projects],
  );

  const handleOpenShortcuts = useCallback(() => setShortcutsOpen(true), []);

  const handleScrollNearBottomChange = useCallback((nb: boolean) => {
    setNearBottom(nb);
    if (nb) {
      setShowJumpToLatest(false);
      setHasUnreadBelow(false);
    }
  }, []);

  const handleJumpToLatest = useCallback(() => {
    setNearBottom(true);
    setShowJumpToLatest(false);
    setHasUnreadBelow(false);
    listBottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, []);

  const handleSendPrompt = useCallback((prompt: string) => sendMessage(prompt), [sendMessage]);
  const handleGoalsDiscussInChat = useCallback((promptText: string) => handleQuickFillPrompt(promptText, false), [handleQuickFillPrompt]);
  const handleSpaceDiscussInChat = useCallback((promptText: string) => {
    setComposerDraft(promptText);
    setWorkspaceTab('chat');
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [setComposerDraft]);

  const handleCloseInspector = useCallback(() => setInspectorOpen(false), []);
  const handleOpenWardrobe = useCallback(() => setWorkshop('wardrobe'), []);
  const handleOpenShareModal = useCallback((focusUrl?: string) => {
    setShareFocusMediaUrl(typeof focusUrl === 'string' ? focusUrl : '');
    setShareModalOpen(true);
  }, []);
  const handleOpenShareModalPlain = useCallback(() => {
    setShareFocusMediaUrl('');
    setShareModalOpen(true);
  }, []);
  const handleStartVoiceCall = useCallback(() => {
    if (!callModeRef.current) {
      toggleCallMode();
    }
  }, [callModeRef, toggleCallMode]);
  const handleApplyAvatarAttachment = useCallback(
    async (att: ChatAttachment, msg: ChatMessage) => {
      try {
        await applyAvatarMedia({
          personaId,
          candidateId: att.avatarCandidateId,
          storageName: att.name,
          mediaUrl: att.url,
          slot: 'idle',
          label: att.avatarLabel || att.name,
        });
        setMessages((prev) =>
          prev.map((m) =>
            m.id === msg.id
              ? {
                  ...m,
                  attachments: m.attachments?.map((item) =>
                    item === att ||
                    (att.avatarCandidateId && item.avatarCandidateId === att.avatarCandidateId) ||
                    (att.url && item.url === att.url)
                      ? { ...item, avatarApplied: true }
                      : item,
                  ),
                }
              : m,
          ),
        );
        visualCardRefreshRef.current();
        setInspectorRefreshKey((k) => k + 1);
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : '换上新形象失败');
      }
    },
    [personaId, setMessages],
  );
  const handleOpenReminders = useCallback(() => setRemindersOpen(true), []);
  const handleOpenMemories = useCallback(() => setMemoryDrawerOpen(true), []);
  const handleOpenStyleStudio = useCallback(() => {
    setSettingsTab('models');
    setPrefsOpen(true);
  }, []);
  const handleTogglePartyMode = useCallback(async () => {
    if (sending) { setError('请等待当前回复结束再切换圆桌。'); return; }
    if (!partyMode && !activeSessionId && !await createNewSession(personaId)) {
      setError('创建会话失败，请重试。'); return;
    }
    setPartyMode(!partyMode);
  }, [sending, partyMode, activeSessionId, createNewSession, personaId]);
  const handleOpenQuickSetup = useCallback(() => {
    if (data.installation?.lifecycle === 'setup_required') {
      setFirstLaunchOpen(true);
    } else {
      setQuickSetupOpen(true);
    }
  }, [data.installation?.lifecycle]);
  const handleOpenConnectorsSettings = useCallback(() => {
    setSettingsTab('connectors');
    setPrefsOpen(true);
  }, []);
  const handlePersonaUpdated = useCallback(() => {
    void onRefresh?.();
  }, [onRefresh]);
  const handlePersonaActivated = useCallback(
    async ({ personaId: nextPersonaId, persona, isNew }: PersonaGalleryActivatedPayload) => {
      if (!nextPersonaId) return;
      if (persona?.id) {
        setExtraPersonas((prev) => [
          ...prev.filter((item) => item.id !== persona.id),
          persona,
        ]);
      }
      setPersonaGalleryOpen(false);
      setWorkspaceTab('chat');
      setPersonaId(nextPersonaId);
      if (isNew) {
        await createNewSession(nextPersonaId);
      } else {
        const existingSession = sessions.find((s) => s.personaId === nextPersonaId);
        if (existingSession) {
          await openSession(existingSession.id);
        } else {
          await createNewSession(nextPersonaId);
        }
      }
      await Promise.allSettled([
        onRefresh?.(),
        loadSessionsList(sessionQuery),
        refreshVoices(nextPersonaId),
      ]);
      visualCardRefreshRef.current();
      setInspectorRefreshKey((k) => k + 1);
    },
    [createNewSession, loadSessionsList, onRefresh, openSession, refreshVoices, sessionQuery, sessions],
  );

  const handleSheetClose = useCallback(() => setMobileSheetOpen(false), []);
  const handleSheetOpenWardrobe = useCallback(() => {
    setMobileSheetOpen(false);
    setWorkshop('wardrobe');
  }, []);
  const handleSheetOpenShareModal = useCallback(() => {
    setMobileSheetOpen(false);
    setShareFocusMediaUrl('');
    setShareModalOpen(true);
  }, []);
  const handleSheetOpenReminders = useCallback(() => {
    setMobileSheetOpen(false);
    setRemindersOpen(true);
  }, []);
  const handleSheetOpenMemories = useCallback(() => {
    setMobileSheetOpen(false);
    setMemoryDrawerOpen(true);
  }, []);
  const handleSheetOpenStyleStudio = useCallback(() => {
    setMobileSheetOpen(false);
    setSettingsTab('models');
    setPrefsOpen(true);
  }, []);
  const handleSheetOpenSpace = useCallback(() => {
    setMobileSheetOpen(false);
    setWorkspaceTab('space');
  }, []);
  const handleSheetOpenConnectors = useCallback(() => {
    setMobileSheetOpen(false);
    setSettingsTab('connectors');
    setPrefsOpen(true);
  }, []);
  const handleSheetPersonaUpdated = useCallback(() => {
    setMobileSheetOpen(false);
    void onRefresh?.();
  }, [onRefresh]);
  const handleSheetQuickFillPrompt = useCallback((prefix: string) => {
    setMobileSheetOpen(false);
    handleQuickFillPrompt(prefix);
  }, [handleQuickFillPrompt]);

  const partyCandidates = [
    ...personas.map((p) => ({ id: p.id, name: p.name || p.id })),
    ...(personas.length < 2 ? BUILTIN_PARTY_OPTIONS : []),
  ];

  const composerMentionOptions = useMemo<ComposerMentionOption[]>(() => {
    const personaOpts: ComposerMentionOption[] = personas.map((p) => ({
      id: `p:${p.id}`,
      label: p.name || p.id,
      hint: p.id === personaId ? '当前陪伴中' : (p.description || '点击点名或切聊').slice(0, 22),
      kind: 'persona',
      insertText: `@${p.name || p.id} `,
      onSelect: !partyMode && p.id !== personaId ? () => void handleQuickSwitchPersona(p.id) : undefined,
    }));
    return [
      ...personaOpts,
      {
        id: 'ctx:memory',
        label: '日记记忆',
        hint: '提醒她结合记住的忌口、习惯与偏好回复',
        kind: 'memory',
        insertText: '（结合日记里记住我的习惯与忌口）',
      },
      {
        id: 'ctx:remember',
        label: '帮我记下来',
        hint: '把接下来这句话直接记入长期日记',
        kind: 'action',
        insertText: '帮我记进日记：',
      },
      {
        id: 'ctx:party',
        label: partyMode ? '退出多角色群聊' : '拉多角色小群聊',
        hint: '让多位陪伴角色同台接梗互怼',
        kind: 'action',
        insertText: '',
        onSelect: handleTogglePartyMode,
      },
    ];
  }, [handleQuickSwitchPersona, handleTogglePartyMode, partyMode, personaId, personas]);

  if (petMode) {
    return (
      <UiTheme theme={designTheme}>
        <PetModeOverlayHost
          personaId={personaId}
          personaName={currentPersona?.name || '阿栖'}
          moodLabel={companionState.moodLabel}
          moodCode={companionState.mood}
          displayMode={petDisplayMode}
          isSpeaking={Boolean(speakingMsgId)}
          isListening={listening || recordingAudio}
          statusText={lastAssistant?.statusText}
          fallbackVideoUrl={visualCard.liveMediaIsVideo ? visualCard.liveMediaUrl : ''}
          fallbackImageUrl={resolvedAvatarImageUrl}
          foregroundSenseEnabled={foregroundSenseEnabled}
          latestBubble={latestBubble}
          pendingApproval={pendingApproval}
          sending={sending}
          onDisplayModeChange={(nextMode) => setPetDisplayMode(nextMode)}
          onDismissBubble={dismissLatestBubble}
          onApproveDismiss={dismissPendingApproval}
          onSendQuickMessage={(txt) => sendMessage(txt)}
          onDropFiles={(files) => {
            handleFileChange(files);
            setWorkspaceTab('presence');
          }}
          onExpandWorkspace={() => {
            setPetMode(false);
            setPetDisplayMode('medallion');
          }}
        />
      </UiTheme>
    );
  }

  const showFirstLaunchSetup =
    firstLaunchOpen || (data.installation?.lifecycle === 'setup_required' && !firstLaunchDismissed);

  if (showFirstLaunchSetup) {
    return (
      <UiTheme theme={designTheme} className="admin-ui-theme-root">
        <Suspense fallback={null}>
          <FirstLaunchSetupPage
            needsModelSetup={data.installation?.lifecycle === 'setup_required'}
            onCompleted={async () => {
              try {
                window.localStorage.setItem('nisoo.firstLaunch.dismissed.v1', '1');
              } catch {
                // ignore storage errors
              }
              setFirstLaunchDismissed(true);
              setFirstLaunchOpen(false);
              await refreshStyles();
              await onRefresh?.();
            }}
            onSkip={() => {
              try {
                window.localStorage.setItem('nisoo.firstLaunch.dismissed.v1', '1');
              } catch {
                // ignore storage errors
              }
              setFirstLaunchDismissed(true);
              setFirstLaunchOpen(false);
            }}
          />
        </Suspense>
      </UiTheme>
    );
  }

  return (
    <UiTheme
      theme={designTheme}
      className={`erdai-agent-studio muse-studio${dragActive ? ' is-drag-active' : ''}${miniMode ? ' is-mini-mode' : ''}${customWallpaperUrl ? ' has-custom-wallpaper' : ''}`}
      style={customAccentColor ? ({ '--ui-accent': customAccentColor, '--cyan': customAccentColor, '--accent': customAccentColor } as CSSProperties) : undefined}
      onDragOver={(e) => {
        e.preventDefault();
        if (!dragActive) setDragActive(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget.contains(e.relatedTarget as Node | null)) return;
        setDragActive(false);
      }}
      onDrop={(e) => {
        e.preventDefault();
        setDragActive(false);
        handleFileChange(e.dataTransfer?.files || null);
      }}
    >
      {customWallpaperUrl ? (
        <div
          className="erdai-studio-wallpaper"
          aria-hidden="true"
          style={{ opacity: wallpaperOpacity, filter: wallpaperBlur > 0 ? `blur(${wallpaperBlur}px)` : undefined }}
        >
          {isVideoMediaURL(customWallpaperUrl) ? (
            <PausedLoopVideo src={customWallpaperUrl} disabled={prefersReducedMotion} />
          ) : (
            <img src={customWallpaperUrl} alt="" />
          )}
        </div>
      ) : null}
      {(() => {
        const prefBackdrop = avatarPack?.skin?.backdropKind || '';
        if (!prefBackdrop || prefBackdrop === 'none' || prefBackdrop === 'auto') return null;
        const activeKind = prefBackdrop as 'fluid' | 'fluted-glass' | 'rays' | 'nebula' | 'particles' | 'grid';
        return (
          <UiBackdrop
            kind={activeKind}
            color={customAccentColor || '#38bdf8'}
            intensity={designTheme.mode === 'dark' ? 0.32 : 0.16}
            speed={0.28}
            className="erdai-studio-backdrop"
          />
        );
      })()}

      <a className="erdai-skip-link" href="#muse-main-composer">跳至对话输入</a>
      <div className="muse-shell">
        {/* 1. 左侧统一工作区侧栏（宽屏默认展开，参考 Quire / Voxwell；可一键收起为 56px 图标轨） */}
        {!isMobileViewport && !miniMode ? (
          desktopSidebarExpanded ? (
            <MuseUnifiedSidebar
              workspaceTab={workspaceTab}
              searchOpen={searchOpen}
              pendingApprovalCount={pendingApproval ? pendingApprovalCount + 1 : pendingApprovalCount}
              desktopMode={desktopMode}
              sending={sending}
              isSpeaking={Boolean(speakingMsgId)}
              sessions={sessions}
              activeSessionId={activeSessionId}
              sessionQuery={sessionQuery}
              projects={projects}
              activeProjectId={activeProjectId}
              personas={personas}
              activePersonaId={personaId}
              activePersonaName={personaId === '__direct__' ? '直接对话' : (currentPersona?.name || DEFAULT_COMPANION_NAME)}
              activePersonaAvatarUrl={resolvedAvatarImageUrl}
              nativeAssistant={nativeAssistant}
              includeProjectRules={includeProjectRules}
              onCollapse={handleCollapseDesktopSidebar}
              onSelectChat={handleRailSelectChat}
              onSelectGoals={handleSelectGoalsTab}
              onSelectSpace={handleSelectSpaceTab}
              onSelectPartners={handleSelectPartnersTab}
              onToggleSearch={handleRailToggleSearch}
              onCreateNewSession={handleCreateNewSessionAndChat}
              onQueryChange={setSessionQuery}
              onOpenSession={openSession}
              onTogglePin={toggleSessionPin}
              onRenameSession={renameSessionItem}
              onDeleteSession={deleteSessionItem}
              onSelectProject={setActiveProjectId}
              onFocusProjectPrompt={handleFocusProjectPrompt}
              onSwitchPersona={handleQuickSwitchPersona}
              onOpenRoleGallery={handleOpenRoleLibrary}
              onChangeNativeAssistant={setNativeAssistant}
              onToggleIncludeProjectRules={setIncludeProjectRules}
              onOpenToolsSettings={handleOpenToolsSettings}
              onTogglePetMode={desktopMode ? handleTogglePetSafe : undefined}
              onOpenSettings={handleOpenGeneralSettings}
            />
          ) : (
            <MuseIconRail
              workspaceTab={workspaceTab}
              sessionsDrawerOpen={sidebarOpen}
              searchOpen={searchOpen}
              onExpandSidebar={handleExpandDesktopSidebar}
              onHistory={handleToggleHistorySidebar}
              onPersonas={handleOpenRoleLibrary}
              pendingApprovalCount={pendingApproval ? pendingApprovalCount + 1 : pendingApprovalCount}
              desktopMode={desktopMode}
              sending={sending}
              onSelectChat={handleRailSelectChat}
              onSelectSpace={handleSelectSpaceTab}
              onToggleSearch={handleRailToggleSearch}
              onSelectGoals={handleSelectGoalsTab}
              onSelectPartners={handleSelectPartnersTab}
              onCreateNewSession={handleCreateNewSessionAndChat}
              onTogglePetMode={desktopMode ? handleTogglePetSafe : undefined}
              onOpenSettings={handleOpenGeneralSettings}
            />
          )
        ) : null}

        {/* 2. 桌面端收起为图标轨时，按需滑出的轻量历史会话面板 */}
        {!isMobileViewport && !miniMode && !desktopSidebarExpanded && sidebarOpen ? (
          <div className="muse-sessions-flyout">
            <ChatSidebar
              sessions={sessions}
              activeSessionId={activeSessionId}
              sessionQuery={sessionQuery}
              sending={sending}
              desktopMode={desktopMode}
              onCollapse={handleCloseSidebar}
              onQueryChange={setSessionQuery}
              onCreateNewSession={createNewSession}
              onOpenSession={openSession}
              onTogglePin={toggleSessionPin}
              onRenameSession={renameSessionItem}
              onDeleteSession={deleteSessionItem}
            />
          </div>
        ) : null}

        {/* 3. 中央高留白对话与内容工作区 */}
        <div className="muse-center-pane">
          {workspaceTab === 'homestead' ? (desktopMode && (
            <header className="homestead-window-bar is-desktop-drag" onDoubleClick={(event) => {
              if (!(event.target as HTMLElement).closest('button')) void toggleMaximiseDesktopWindow();
            }}>
              <DesktopWindowControls compact={miniMode} hideMaximise={miniMode} />
            </header>
          )) : (
          <header
            className={`muse-floating-header${desktopMode ? ' is-desktop-drag' : ''}`}
            onDoubleClick={(e) => {
              if (!desktopMode) return;
              if ((e.target as HTMLElement)?.closest('button,select,input,a,nav,[role="button"]')) return;
              void toggleMaximiseDesktopWindow();
            }}
          >
            <div className="muse-header-left">
              {!miniMode && isMobileViewport ? (
                <button
                  type="button"
                  className={`muse-mobile-nav-trigger${sidebarOpen ? ' is-open' : ''}`}
                  onClick={() => setSidebarOpen((open) => !open)}
                  aria-label={sidebarOpen ? '关闭导航与历史对话' : '导航与历史对话'}
                  aria-expanded={sidebarOpen}
                  aria-controls="muse-mobile-nav-dialog"
                >
                  {sidebarOpen ? <X size={18} /> : <Menu size={18} />}
                </button>
              ) : null}
              {!miniMode ? (
                <>
                  <div className="muse-workspace-label" aria-label={headerWorkspaceTitle}>
                    <span>{headerWorkspaceTitle}</span>
                  </div>

                  {projects.length > 0 ? (
                    <select
                      className="nisoo-topbar-project-select"
                      aria-label="选择当前项目"
                      value={activeProjectId}
                      onChange={(e) => setActiveProjectId(e.target.value)}
                    >
                      {projects.map((proj) => (
                        <option key={proj.id} value={proj.id}>{proj.name}</option>
                      ))}
                    </select>
                  ) : null}

                  <div className="muse-persona-quick-wrap" ref={personaMenuWrapRef}>
                    <button
                      type="button"
                      ref={personaMenuTriggerRef}
                      className={`muse-persona-quick-pill${personaMenuOpen ? ' is-open' : ''}`}
                      onClick={() => setPersonaMenuOpen((v) => !v)}
                      title="点击一键切换伴侣角色或无角色直聊"
                      aria-label="快速切换伴侣角色"
                      aria-haspopup="menu"
                      aria-expanded={personaMenuOpen}
                    >
                      <span className="muse-mini-avatar">
                        {personaId === '__direct__' ? (
                          <span>直</span>
                        ) : resolvedAvatarImageUrl ? (
                          <img src={resolvedAvatarImageUrl} alt="" />
                        ) : resolvedAvatarVideoUrl ? (
                          <PausedLoopVideo src={resolvedAvatarVideoUrl} disabled={prefersReducedMotion} />
                        ) : (
                          <img src={DEFAULT_COMPANION_POSTER_URL} alt="" />
                        )}
                      </span>
                      <span className="muse-mini-name">
                        {personaId === '__direct__' ? '直接对话' : (currentPersona?.name || DEFAULT_COMPANION_NAME)}
                      </span>
                      <ChevronDown size={13} className="muse-persona-quick-caret" aria-hidden="true" />
                    </button>

                    {personaMenuOpen ? (
                      <div
                        className="muse-persona-quick-menu"
                        role="menu"
                        aria-label="伴侣角色速切列表"
                        onKeyDown={(event) => {
                          const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('[role="menuitemradio"], [role="menuitemcheckbox"], [role="menuitem"]'));
                          const current = items.indexOf(document.activeElement as HTMLElement);
                          if (event.key === 'Tab') {
                            setPersonaMenuOpen(false);
                            return;
                          }
                          if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Home' || event.key === 'End') {
                            event.preventDefault();
                            const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 : (current + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
                            items[next]?.focus();
                          }
                        }}
                      >
                        <div className="muse-persona-quick-head">
                          <span>切换伴侣角色</span>
                          <small>{personas.length} 位可用</small>
                        </div>
                        <div className="muse-persona-quick-list">
                          {personas.map((p) => {
                            const active = p.id === personaId;
                            return (
                              <button
                                key={p.id}
                                type="button"
                                role="menuitemradio"
                                aria-checked={active}
                                className={`muse-persona-quick-item${active ? ' is-active' : ''}`}
                                onClick={() => void handleQuickSwitchPersona(p.id)}
                              >
                                <span className="muse-mini-avatar">
                                  {p.avatarDataUri ? (
                                    <img src={p.avatarDataUri} alt="" />
                                  ) : p.id === DEFAULT_COMPANION_PERSONA_ID ? (
                                    <img src={DEFAULT_COMPANION_POSTER_URL} alt="" />
                                  ) : (
                                    <span>{(p.name || p.id).trim().slice(0, 1) || '角'}</span>
                                  )}
                                </span>
                                <span className="muse-persona-quick-meta">
                                  <strong>{p.name || p.id}</strong>
                                  {p.description ? <small>{p.description}</small> : null}
                                </span>
                                {active ? <Check size={14} className="muse-persona-quick-check" /> : null}
                              </button>
                            );
                          })}
                        </div>
                        <div className="muse-persona-quick-foot">
                          <button type="button" role="menuitemcheckbox" aria-checked={personaId === '__direct__'} onClick={() => void handleQuickSwitchPersona(personaId === '__direct__' ? (personas[0]?.id || DEFAULT_COMPANION_PERSONA_ID) : '__direct__')}>
                            <MessageCircle size={13} /> {personaId === '__direct__' ? '切回角色陪伴' : '直接对话（无角色）'}
                          </button>
                          <button type="button" role="menuitemcheckbox" aria-checked={partyMode} onClick={() => { void handleTogglePartyMode(); setPersonaMenuOpen(false); composerInputRef.current?.focus(); }}>
                            <Users size={13} /> {partyMode ? '关闭圆桌群聊' : '开启圆桌群聊'}
                          </button>
                          <button
                            type="button"
                            role="menuitemcheckbox"
                            aria-checked={(!isCompactInspectorViewport && inspectorOpen) || (isCompactInspectorViewport && mobileSheetOpen)}
                            aria-label="打开角色资料面板"
                            title="展开 / 收起角色资料与任务面板"
                            onClick={() => {
                              setPersonaMenuOpen(false);
                              if (isCompactInspectorViewport) setMobileSheetOpen((v) => !v);
                              else setInspectorOpen((v) => !v);
                            }}
                          >
                            <PanelRight size={13} /> 她的面板（资料与任务）
                          </button>
                        </div>
                      </div>
                    ) : null}
                  </div>

                  {personas.length > 1 ? (
                    <div className="nisoo-frequent-roles" aria-label="常用角色快捷切换">
                      {personas.slice(0, 4).map((p) => (
                        <button
                          key={p.id}
                          type="button"
                          className={`nisoo-role-avatar-chip${p.id === personaId ? ' is-active' : ''}`}
                          onClick={() => void handleQuickSwitchPersona(p.id)}
                          title={`快速切换至 ${p.name || p.id}`}
                          aria-label={`切换到 ${p.name || p.id}`}
                        >
                          {p.avatarDataUri ? (
                            <img src={p.avatarDataUri} alt="" />
                          ) : (
                            <span>{(p.name || p.id).slice(0, 1)}</span>
                          )}
                        </button>
                      ))}
                    </div>
                  ) : null}

                </>
              ) : (
                <button
                  type="button"
                  className="muse-pill-btn"
                  onClick={() => void handleToggleMini()}
                  title="还原完整窗口"
                >
                  <span>{currentPersona?.name || '阿栖'}</span>
                </button>
              )}
            </div>

            <div className="muse-header-right">
              {/* 形态切换分段：家园 / 沉浸 / 通话是同一种陪伴的三种形态，
                  不是三个并列功能入口；顶栏只留上下文 + 形态 + 状态。 */}
              <div className="nisoo-mode-switch" role="group" aria-label="陪伴形态切换">
                <button
                  type="button"
                  className="muse-pill-btn nisoo-mode-btn"
                  onClick={handleSelectHomesteadTab}
                  aria-label="家园"
                  title="进入角色家园"
                >
                  <Home size={14} />
                  <span>家园</span>
                </button>
                <button
                  type="button"
                  className={`muse-pill-btn nisoo-mode-btn${workspaceTab === 'presence' ? ' is-active' : ''}`}
                  onClick={() => switchWorkspaceTab((cur) => (cur === 'presence' ? 'chat' : 'presence'))}
                  title={workspaceTab === 'presence' ? '回到对话列表' : '切换沉浸式全屏陪聊舞台'}
                  aria-label="沉浸陪聊舞台"
                  aria-pressed={workspaceTab === 'presence'}
                >
                  <Sparkles size={14} />
                  <span>{workspaceTab === 'presence' ? '对话' : '沉浸'}</span>
                </button>
                <button
                  type="button"
                  className={`muse-pill-btn nisoo-mode-btn${callMode ? ' is-call-active' : ''}`}
                  onClick={toggleCallMode}
                  title={callMode ? '挂断全双工语音通话' : '开启全双工语音通话'}
                  aria-label={callMode ? '挂断通话' : '语音通话'}
                  aria-pressed={callMode}
                >
                  {callMode ? <PhoneOff size={14} /> : <Phone size={14} />}
                  <span>{callMode ? '挂断' : '通话'}</span>
                </button>
              </div>

              <button
                type="button"
                className="muse-pill-btn muse-ledger-header-btn"
                onClick={() => setMemoryDrawerOpen(true)}
                title="打开日记：查看和编辑她记住的事、对你的印象、每日日记与主动关怀"
                aria-label="打开记忆与日记"
              >
                <BookHeart size={14} />
                <span>日记</span>
                {companionState.memoryCount > 0 ? (
                  <em className="muse-pill-count">{companionState.memoryCount}</em>
                ) : null}
              </button>

              <span className="nisoo-header-status">
              <UiAppearancePicker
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
                align="end"
                onModeChange={setMode}
                onBundleSelect={applyBundle}
                onDesignChange={setDesign}
                onPaletteChange={setPalette}
                onFontChange={setFont}
                onFontSizeChange={setFontSize}
                onDensityChange={setDensity}
                onReset={resetAppearance}
                trigger={
                  <button
                    type="button"
                    className="muse-icon-circle-sm muse-theme-icon-btn nisoo-appearance-btn"
                    title="外观与主题中心"
                    aria-label="外观与主题中心"
                  >
                    <Palette size={14} />
                  </button>
                }
              />

              <button
                type="button"
                className="muse-icon-circle-sm muse-theme-icon-btn"
                onClick={toggleColorScheme}
                title={isDark ? '切换为浅色主题' : '切换为暗色主题'}
                aria-label={isDark ? '切换为浅色主题' : '切换为暗色主题'}
                aria-pressed={isDark}
              >
                {isDark ? <Sun size={14} /> : <Moon size={14} />}
              </button>
              </span>

              {desktopMode ? <DesktopWindowControls compact={miniMode} hideMaximise={miniMode} /> : null}
            </div>
          </header>
          )}

          {(partyMode || searchOpen || upstreamNotice) && workspaceTab !== 'space' && workspaceTab !== 'homestead' ? (
            <div className="erdai-subbars">
              {partyMode ? (
                <div className="assistant-party-bar" aria-label="圆桌角色同台选择栏">
                  <span className="assistant-party-label"><Users size={13} /> 多人小群聊 ({partyPersonaIds.length}/4)：</span>
                  <div className="assistant-party-chips">
                    {partyCandidates.map((cand) => {
                      const selected = partyPersonaIds.includes(cand.id);
                      const shortName = cand.name.split('·')[0].trim();
                      return (
                        <div key={cand.id} className="assistant-party-chip-group">
                          <button
                            type="button"
                            className={`assistant-pill-toggle ${selected ? 'is-on' : ''}`}
                            disabled={sending || (selected && partyPersonaIds.length <= 2)}
                            onClick={() => togglePartyPersona(cand.id)}
                          >
                            {selected ? <Check size={12} strokeWidth={2.4} /> : <Plus size={12} strokeWidth={2.2} />} {cand.name}
                          </button>
                          {selected ? (
                            <button
                              type="button"
                              className="assistant-mention-btn"
                              onClick={() => insertPartyMention(shortName)}
                              title={`点名 @${shortName}`}
                            >
                              @{shortName}
                            </button>
                          ) : null}
                        </div>
                      );
                    })}
                  </div>
                </div>
              ) : null}

              {searchOpen ? (
                <div className="assistant-search-bar">
                  <Search size={14} />
                  <input
                    ref={searchInputRef}
                    type="search"
                    value={msgQuery}
                    onChange={(e) => setMsgQuery(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.nativeEvent.isComposing || e.keyCode === 229) return;
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        setMsgQuery('');
                        setSearchOpen(false);
                        composerInputRef.current?.focus();
                      }
                    }}
                    placeholder="在当前对话中查找关键词…"
                    aria-label="查找当前对话消息"
                  />
                  {msgQuery.trim() ? <span className="studio-badge">命中 {filteredMessages.length} 条</span> : null}
                  <UiShortcutKey keys={['Esc']} />
                  <button type="button" onClick={() => { setMsgQuery(''); setSearchOpen(false); }} aria-label="关闭搜索">
                    <X size={14} />
                  </button>
                </div>
              ) : null}

              {upstreamNotice ? (
                <UiAlert
                  tone="warning"
                  title={upstreamNotice.title}
                  description={upstreamNotice.text}
                  className="erdai-card-breath is-breath-alert"
                  action={<UiButton size="sm" variant="ghost" onClick={dismissUpstreamNotice}>知道了</UiButton>}
                />
              ) : null}


            </div>
          ) : null}

          <div className="erdai-studio-main">
            {workspaceTab === 'homestead' ? (
              <section key="homestead" className="erdai-homestead-view erdai-view-enter" aria-label="角色家园与创意工坊" style={{ height: '100%', minHeight: 0 }}>
                <Suspense fallback={<div className="erdai-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <HomesteadView
                    key={homeRevision}
                    initialItem={placement?.persona === personaId ? placement.item : ''}
                    onOpenWorkshop={handleOpenHomeWorkshop}
                    personaId={personaId}
                    personas={personas}
                    currentPersona={currentPersona}
                    fallbackImageUrl={resolvedAvatarImageUrl}
                    videoUrl={avatarPack?.personaId===personaId && avatarPack.mode==='states' && /\.(mp4|webm|mov)(\?|$)/i.test(avatarPack.states.idle) ? avatarPack.states.idle : undefined}
                    live2d={avatarPack?.personaId===personaId && avatarPack.mode==='live2d' && avatarPack.live2d?.hasCubismCore ? avatarPack.live2d : undefined}
                    onSelectPersona={handleSelectHomesteadPersona}
                    onBackToChat={handleSelectChatTab}
                  />
                </Suspense>
              </section>
            ) : null}

            {workspaceTab === 'presence' ? (
              <section key="presence" className="erdai-presence-view erdai-view-enter" aria-label="阿栖在场陪伴舞台">
                <div className="erdai-presence-stage-area">
                  <Suspense fallback={<div className="erdai-stage-loading-skeleton"><UiSkeleton lines={4} /></div>}>
                    <PresenceCharacterStage
                      personaId={personaId}
                      personaName={currentPersona?.name || '阿栖'}
                      moodLabel={companionState.moodLabel}
                      moodCode={companionState.mood}
                      isSpeaking={Boolean(speakingMsgId)}
                      isListening={listening || recordingAudio}
                      statusText={lastAssistant?.statusText}
                      sending={sending}
                      hasPendingApproval={Boolean(pendingApproval) || companionTaskPhase.pendingApprovalCount > 0}
                      hasPendingDecision={companionTaskPhase.pendingDecisionCount > 0}
                      activeDelegationCount={companionTaskPhase.activeCount}
                      batchCompleted={companionTaskPhase.batchCompleted && !completionBannerDismissed}
                      fallbackVideoUrl={visualCard.liveMediaIsVideo ? visualCard.liveMediaUrl : ''}
                      fallbackImageUrl={resolvedAvatarImageUrl}
                      draggableResizable
                      roamEnabled
                      defaultSize={276}
                      persistKey="erdai:avatar-stage-box:v1"
                      onDropFiles={handleFileChange}
                    />
                  </Suspense>

                  <div className="erdai-presence-hud">
                    <CompanionTaskBanner
                      delegations={sessionDelegations}
                      receipts={sessionReceipts}
                      completionDismissed={completionBannerDismissed}
                      onJumpToReceipts={() => setWorkspaceTab('chat')}
                      onDismissCompletion={() => setCompletionBannerDismissed(true)}
                    />
                    {pendingApproval ? (
                      <UiApprovalCard
                        title={pendingApproval.title}
                        description={pendingApproval.text}
                        risk="medium"
                        status="pending"
                        approveLabel="批准执行"
                        rejectLabel="暂不执行"
                        busy={approvingQuick}
                        onApprove={() => void handleQuickApproval(true)}
                        onReject={() => void handleQuickApproval(false)}
                        className="muse-approval-card erdai-card-breath is-breath-attention"
                      />
                    ) : sending && lastAssistant?.statusText ? (
                      <UiToolActivity
                        title={lastAssistant.statusText}
                        status="running"
                        description="阿栖正在处理你的请求，结果会实时呈现。"
                        className="erdai-card-breath is-breath-working"
                        onCancel={stopGeneration}
                      />
                    ) : lastAssistant && lastAssistant.text ? (
                      <div className="erdai-live-subtitle erdai-card-breath is-breath-live">
                        <div className="erdai-live-subtitle-head">
                          <strong>{currentPersona?.name || '阿栖'}</strong>
                          <div className="erdai-live-subtitle-ops">
                            <button
                              type="button"
                              onClick={() => void speakMessage(lastAssistant)}
                              title="用角色声线朗读"
                            >
                              <Volume2 size={13} /> 朗读
                            </button>
                            <button
                              type="button"
                              onClick={() => void saveMessageToSpace(lastAssistant)}
                              title="沉淀到我的空间笔记"
                            >
                              <BookmarkPlus size={13} /> 存空间
                            </button>
                            <button
                              type="button"
                              onClick={() => setWorkspaceTab('chat')}
                              title="切换协作对话查看完整上下文"
                            >
                              对话流 ({messages.length}) <ArrowRight size={12} />
                            </button>
                          </div>
                        </div>
                        <p>{stripMoodTag(lastAssistant.text)}</p>
                      </div>
                    ) : (
                      <div className="erdai-presence-greeting">
                        <h2>{currentPersona?.name || '阿栖'}已就位，随时陪聊或替你处理本机任务</h2>
                        <p>可点右侧形象卡编辑按钮更换 8 态视频 / Web Live2D 形象，或直接把图片、代码拖给我。</p>
                      </div>
                    )}
                  </div>
                </div>

                <div className="erdai-presence-composer-dock">
                  <ChatComposerHost
                    ref={composerHostRef}
                    draftStorageKey={draftStorageKey}
                    trackingScope={trackingScope}
                    minimal
                    error={error}
                    sending={sending}
                    desktopMode={desktopMode}
                    speechSupported={speechSupported}
                    listening={listening}
                    recorderSupported={recorderSupported}
                    recordingAudio={recordingAudio}
                    callMode={callMode}
                    vadHint={vadHint}
                    contextLabel={partyMode ? `圆桌同台 · ${partyPersonaIds.length} 位角色` : undefined}
                    onRecallLastUserMessage={handleRecallLastUserMessage}
                    slashCommands={slashCommands}
                    onSlashCommand={handleSlashCommand}
                    fileInputRef={fileInputRef}
                    composerInputRef={composerInputRef}
                    onFileChange={handleFileChange}
                    onPasteClipboard={handlePasteClipboard}
                    onCaptureScreen={handleCaptureScreen}
                    onToggleVoiceInput={toggleVoiceInput}
                    onToggleAudioRecording={toggleAudioRecording}
                    onToggleCallMode={toggleCallMode}
                    onSubmitDraft={handleSubmitComposerDraft}
                    onStopGeneration={stopGeneration}
                  />
                </div>
              </section>
            ) : null}

            {workspaceTab === 'chat' ? (
              <section
                key="chat"
                ref={chatViewRef}
                data-stage-bounds
                className={`erdai-chat-view erdai-view-enter${sideChatAnchor ? ' has-sidechat' : ''}${chatDragOver ? ' is-dragover' : ''}`}
                aria-label="协作对话工作台"
                onDragEnter={(e) => {
                  if (!Array.from(e.dataTransfer?.types || []).includes('Files')) return;
                  e.preventDefault();
                  chatDragCounterRef.current += 1;
                  setChatDragOver(true);
                }}
                onDragOver={(e) => {
                  if (!Array.from(e.dataTransfer?.types || []).includes('Files')) return;
                  e.preventDefault();
                }}
                onDragLeave={(e) => {
                  if (!Array.from(e.dataTransfer?.types || []).includes('Files')) return;
                  e.preventDefault();
                  chatDragCounterRef.current = Math.max(0, chatDragCounterRef.current - 1);
                  if (chatDragCounterRef.current === 0) setChatDragOver(false);
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  chatDragCounterRef.current = 0;
                  setChatDragOver(false);
                  if (e.dataTransfer?.files?.length) {
                    handleFileChange(e.dataTransfer.files);
                  }
                }}
              >
                {chatDragOver ? (
                  <div className="muse-chat-dropzone-overlay" aria-live="polite">
                    <div className="muse-chat-dropzone-card">
                      <Upload size={26} strokeWidth={1.8} />
                      <strong>松手即可发给{currentPersona?.name || DEFAULT_COMPANION_NAME}</strong>
                      <span>支持图片、代码或文本文件，自动挂入输入栏</span>
                    </div>
                  </div>
                ) : null}
                <div className="erdai-chat-column">
                  <ChatMessageList
                    trackedWorkId={
                      tracked && tracked.scope === trackingScope && !partyMode && !miniMode && !callMode
                        ? tracked.id
                        : undefined
                    }
                    onOpenTrackedWork={handleOpenTrackedWork}
                    onDismissTrackedWork={handleDismissTrackedWork}
                    messages={filteredMessages}
                    bubbleMode={bubbleMode}
                    sending={sending}
                    speakingMsgId={speakingMsgId}
                    copiedMsgId={copiedMsgId}
                    quickPrompts={personaQuickPrompts}
                    personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
                    personaAvatarUrl={resolvedAvatarImageUrl}
                    personaAvatarVideoUrl={resolvedAvatarVideoUrl}
                    presenceState={livePresence.state}
                    presenceAccent={livePresence.accent}
                    presenceLabel={livePresence.label}
                    personaDescription={currentPersona?.description}
                    personaFirstMessage={currentPersona?.firstMessage}
                    moodLabel={companionState.moodLabel}
                    callMode={callMode}
                    vadHint={vadHint}
                    onToggleCallMode={toggleCallMode}
                    onOpenWardrobe={handleOpenWardrobe}
                    onOpenSideChat={handleOpenSideChat}
                    pendingApproval={pendingApproval}
                    approvingQuick={approvingQuick}
                    onQuickApprove={handleQuickApproval}
                    listBottomRef={listBottomRef}
                    onSendPrompt={handleSendPrompt}
                    onSpeakMessage={speakMessage}
                    onCopyMessage={copyMessage}
                    onRegenerateLast={regenerateLast}
                    onEditUserMessage={handleEditUserMessage}
                    onCreateWork={handleCreateWork}
                    onQuoteMessage={handleQuoteMessage}
                    onSaveToMemory={saveMessageToMemory}
                    onSaveToSpace={saveMessageToSpace}
                    onOpenSpaceDrawer={handleSelectSpaceTab}
                    onOpenHomestead={handleSelectHomesteadTab}
                    needsModelSetup={data.installation?.lifecycle === 'setup_required'}
                    onScrollNearBottomChange={handleScrollNearBottomChange}
                    showJumpToLatest={showJumpToLatest}
                    hasUnreadBelow={hasUnreadBelow}
                    onJumpToLatest={handleJumpToLatest}
                    onPreviewArtifact={setActiveArtifact}
                    onSaveWebToKnowledge={saveWebToKnowledge}
                    onApplyAvatarAttachment={handleApplyAvatarAttachment}
                    onShareAvatar={handleOpenShareModal}
                    onStartVoiceCall={handleStartVoiceCall}
                    receipts={sessionReceipts}
                    onReceiptUpdated={handleReceiptUpdated}
                    onOpenMemoryDetail={setActiveMemoryDetail}
                  />

                  <div ref={chatComposerDockRef} className="erdai-chat-composer-dock muse-composer-dock is-meta-floating">
                    <ChatComposerHost
                      ref={composerHostRef}
                      draftStorageKey={draftStorageKey}
                      trackingScope={trackingScope}
                      minimal
                      error={error}
                      sending={sending}
                      desktopMode={desktopMode}
                      speechSupported={speechSupported}
                      listening={listening}
                      recorderSupported={recorderSupported}
                      recordingAudio={recordingAudio}
                      callMode={callMode}
                      vadHint={vadHint}
                      contextLabel={partyMode ? `圆桌同台 · ${partyPersonaIds.length} 位角色` : undefined}
                      onRecallLastUserMessage={handleRecallLastUserMessage}
                      queuedPrompts={queuedPromptPreviews}
                      onRemoveQueued={handleRemoveQueued}
                      onEditQueued={handleEditQueued}
                      replyToneMode={replyToneMode}
                      onChangeReplyToneMode={setReplyToneMode}
                      nativeAssistant={nativeAssistant}
                      onChangeNativeAssistant={setNativeAssistant}
                      activeProjectName={activeProjectName}
                      includeProjectRules={includeProjectRules}
                      onToggleProjectRules={setIncludeProjectRules}
                      setupHint={composerSetupHint}
                      slashCommands={slashCommands}
                      onSlashCommand={handleSlashCommand}
                      mentionOptions={composerMentionOptions}
                      fileInputRef={fileInputRef}
                      composerInputRef={composerInputRef}
                      onFileChange={handleFileChange}
                      onPasteClipboard={handlePasteClipboard}
                      onCaptureScreen={handleCaptureScreen}
                      onToggleVoiceInput={toggleVoiceInput}
                      onToggleAudioRecording={toggleAudioRecording}
                      onToggleCallMode={toggleCallMode}
                      onSubmitDraft={handleSubmitComposerDraft}
                      onStopGeneration={stopGeneration}
                      onRetryError={messages.length > 0 ? () => { setError(''); void regenerateLast(); } : undefined}
                      onDismissError={() => setError('')}
                    />
                  </div>
                </div>

                {messages.length > 0 && !miniMode && !callMode && !partyMode ? (
                  <ChatPresenceDock
                    personaId={personaId}
                    personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
                    moodLabel={companionState.moodLabel}
                    moodCode={companionState.mood}
                    isSpeaking={Boolean(speakingMsgId)}
                    isListening={listening || recordingAudio}
                    statusText={lastAssistant?.statusText}
                    sending={sending}
                    hasPendingApproval={Boolean(pendingApproval) || companionTaskPhase.pendingApprovalCount > 0}
                    fallbackVideoUrl={visualCard.liveMediaIsVideo ? visualCard.liveMediaUrl : ''}
                    fallbackImageUrl={resolvedAvatarImageUrl}
                    bubble={presenceBubble}
                    onBubbleDismiss={dismissLatestBubble}
                    compactViewport={isMobileViewport}
                  />
                ) : null}

                {sideChatAnchor ? (
                  <Suspense fallback={null}>
                    <SideChatDrawer
                      anchor={sideChatAnchor}
                      personaId={personaId}
                      personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
                      personaAvatarUrl={resolvedAvatarImageUrl}
                      styleId={activeStyleId}
                      onClose={handleCloseSideChat}
                      onBringToMain={handleBringSideChatToMain}
                    />
                  </Suspense>
                ) : null}
              </section>
            ) : null}

            {workspaceTab === 'goals' ? (
              <section key="goals" className="erdai-goals-view erdai-view-enter" aria-label="目标与追踪">
                <Suspense fallback={<div className="erdai-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <MuseGoalsView
                    workSeed={workSeed}
                    onConsumeSeed={handleConsumeWorkSeed}
                    openWorkId={openWorkId}
                    onTrack={partyMode ? undefined : trackWork}
                    onReference={handleReferenceWork}
                    personaId={personaId}
                    personaName={currentPersona?.name || '阿栖'}
                    onDiscussInChat={handleGoalsDiscussInChat}
                    onOpenReminders={handleOpenReminders}
                    onOpenSpaceGoals={handleSelectSpaceTab}
                  />
                </Suspense>
              </section>
            ) : null}

            {workspaceTab === 'partners' ? (
              <section key="partners" className="erdai-partners-view erdai-view-enter" aria-label="伙伴" style={{ height: '100%', minHeight: 0 }}>
                <Suspense fallback={<div className="erdai-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <PartnerWallView
                    personaId={personaId}
                    personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
                    personaAvatarUrl={resolvedAvatarImageUrl}
                  />
                </Suspense>
              </section>
            ) : null}

            {workspaceTab === 'space' ? (
              <section key="space" className="erdai-space-view erdai-view-enter" aria-label="资料中心">
                <Suspense fallback={<div className="erdai-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <MaterialsHubView
                    activeProjectId={activeProjectId}
                    personaId={personaId}
                    onSelectProject={setActiveProjectId}
                    onCloseToChat={handleSelectChatTab}
                    onDiscussInChat={handleSpaceDiscussInChat}
                    onOpenQuickSetup={handleOpenQuickSetup}
                    onOverviewSynced={handleOverviewSynced}
                  />
                </Suspense>
              </section>
            ) : null}
          </div>

          {activeMemoryDetail ? (
            <Suspense fallback={null}>
              <MemoryDetailDialog
                target={activeMemoryDetail}
                onClose={() => setActiveMemoryDetail(null)}
                onMutated={() => void refreshState(personaId, activeSessionId)}
              />
            </Suspense>
          ) : null}

          {isMobileViewport && !miniMode && workspaceTab !== 'homestead' ? (
            <nav ref={mobileTabbarRef} className="muse-mobile-tabbar" aria-label="移动端伴侣导航">
              <button type="button" className={`muse-mobile-tabbar-btn${workspaceTab==='chat'?' is-active':''}`} aria-current={workspaceTab==='chat'?'page':undefined} onClick={() => switchWorkspaceTab('chat')}>
                <MessageCircle size={18} />
                <span>对话</span>
              </button>
              <button
                type="button"
                className={`muse-mobile-tabbar-btn${workspaceTab === 'goals' ? ' is-active' : ''}`}
                aria-current={workspaceTab === 'goals' ? 'page' : undefined}
                aria-label="事务与提醒"
                onClick={() => switchWorkspaceTab('goals')}
              >
                <Bell size={18} />
                <span>事务</span>
              </button>
              <button
                type="button"
                className={`muse-mobile-tabbar-btn${workspaceTab === 'space' ? ' is-active' : ''}`}
                aria-current={workspaceTab === 'space' ? 'page' : undefined}
                aria-label="资料"
                onClick={() => switchWorkspaceTab('space')}
              >
                <FolderOpen size={18} />
                <span>资料</span>
              </button>
              <button
                type="button"
                className={`muse-mobile-tabbar-btn${workspaceTab === 'partners' ? ' is-active' : ''}`}
                aria-current={workspaceTab === 'partners' ? 'page' : undefined}
                aria-label="伙伴"
                onClick={() => switchWorkspaceTab('partners')}
              >
                <Users size={18} />
                <span>伙伴</span>
              </button>
            </nav>
          ) : null}

          {dragActive ? (
            <div className="muse-drop-overlay" aria-hidden="true">
              <div className="muse-drop-card">
                <Upload size={26} strokeWidth={1.8} />
                <strong>松手发送给 {currentPersona?.name || '阿栖'}</strong>
                <span>支持直接拖入图片、截图、代码或文本文档</span>
              </div>
            </div>
          ) : null}
        </div>

        {/* 4. 桌面端右侧角色形象卡与任务面板 */}
        {!isCompactInspectorViewport && !miniMode && inspectorOpen ? (
          <Suspense fallback={null}>
            <PersonaInspectorPanel
              variant="sidebar"
              personaId={personaId}
              currentPersona={currentPersona}
              visualCard={visualCard}
              presence={livePresence}
              sending={sending}
              connected={!error}
              isSpeaking={Boolean(speakingMsgId)}
              isListening={listening || recordingAudio}
              memoryCount={companionState.memoryCount}
              messageCount={messages.length}
              activeStyleName={activeStyleName}
              voiceName={voiceName}
              refreshKey={inspectorRefreshKey}
              activeTab={inspectorTab}
              onTabChange={setInspectorTab}
              onClose={handleCloseInspector}
              onOpenWardrobe={handleOpenWardrobe}
              onOpenReminders={handleOpenReminders}
              onOpenMemories={handleOpenMemories}
              onOpenStyleStudio={handleOpenStyleStudio}
              onOpenSpace={handleSelectSpaceTab}
              onOpenPreferences={handleOpenConnectorsSettings}
              onOpenShareModal={handleOpenShareModalPlain}
              onPersonaUpdated={handlePersonaUpdated}
              onQuickFillPrompt={handleQuickFillPrompt}
            />
          </Suspense>
        ) : null}
      </div>

      {/* 手机端原生 <dialog> 左侧导航与会话抽屉 */}
      {isMobileViewport ? (
        <MuseNavDrawerDialog
          open={sidebarOpen}
          onOpenChange={setSidebarOpen}
          sessions={sessions}
          activeSessionId={activeSessionId}
          sessionQuery={sessionQuery}
          workspaceTab={workspaceTab}
          sending={sending}
          onQueryChange={setSessionQuery}
          onCreateNewSession={createNewSession}
          onOpenSession={openSession}
          onTogglePin={toggleSessionPin}
          onDeleteSession={deleteSessionItem}
          onSelectWorkspaceTab={setWorkspaceTab}
          onPersonas={handleOpenRoleLibrary}
          onOpenPreferences={handleOpenGeneralSettings}
        />
      ) : null}

      {/* 手机/窄屏原生 <dialog> 底部 Bottom Sheet 角色形象卡 */}
      {isCompactInspectorViewport && !miniMode ? (
        <MuseBottomSheetDialog
          open={mobileSheetOpen}
          onOpenChange={setMobileSheetOpen}
          ariaLabel={`${currentPersona?.name || DEFAULT_COMPANION_NAME} 角色形象卡`}
        >
          {mobileSheetOpen ? (
            <Suspense fallback={null}>
              <PersonaInspectorPanel
                variant="sheet"
                personaId={personaId}
                currentPersona={currentPersona}
                visualCard={visualCard}
                presence={livePresence}
                sending={sending}
                connected={!error}
                isSpeaking={Boolean(speakingMsgId)}
                isListening={listening || recordingAudio}
                memoryCount={companionState.memoryCount}
                messageCount={messages.length}
                activeStyleName={activeStyleName}
                voiceName={voiceName}
                refreshKey={inspectorRefreshKey}
                activeTab={inspectorTab}
                onTabChange={setInspectorTab}
                onClose={handleSheetClose}
                onOpenWardrobe={handleSheetOpenWardrobe}
                onOpenReminders={handleSheetOpenReminders}
                onOpenMemories={handleSheetOpenMemories}
                onOpenStyleStudio={handleSheetOpenStyleStudio}
                onOpenSpace={handleSheetOpenSpace}
                onOpenPreferences={handleSheetOpenConnectors}
                onOpenShareModal={handleSheetOpenShareModal}
                onPersonaUpdated={handleSheetPersonaUpdated}
                onQuickFillPrompt={handleSheetQuickFillPrompt}
              />
            </Suspense>
          ) : null}
        </MuseBottomSheetDialog>
      ) : null}

      {activeArtifact ? (
        <Suspense fallback={null}>
          <ArtifactStageDrawer
            item={activeArtifact}
            onClose={() => setActiveArtifact(null)}
          />
        </Suspense>
      ) : null}

      {shareModalOpen ? (
        <Suspense fallback={null}>
          <AvatarShareModal
            open={shareModalOpen}
            onOpenChange={setShareModalOpen}
            personaId={personaId}
            personaName={currentPersona?.name || '阿栖'}
            personaDescription={currentPersona?.description}
            activeStyleName={activeStyleName}
            voiceName={voiceName}
            visualCard={visualCard}
            focusMediaUrl={shareFocusMediaUrl}
            onStartCall={handleStartVoiceCall}
            onOpenWardrobe={handleOpenWardrobe}
            onAvatarApplied={() => {
              visualCardRefreshRef.current();
              setInspectorRefreshKey((k) => k + 1);
            }}
          />
        </Suspense>
      ) : null}

      {workshop ? (
        <Suspense fallback={null}>
          <PersonaGalleryModal
            open
            initialSection={workshop === 'live2d' ? 'wardrobe' : workshop}
            onOpenChange={setPersonaGalleryOpen}
            activePersonaId={personaId}
            localPersonas={personas}
            onPersonaActivated={handlePersonaActivated}
            onAssetsChanged={pid => {
              if (pid === personaId) void fetchAvatarPack(pid).then(emitAvatarPackUpdated).catch(() => visualCard.refresh());
              setInspectorRefreshKey(k => k + 1);
              void onRefresh?.();
            }}
            wardrobe={<Suspense fallback={<UiSkeleton lines={4}/>}>
              <AvatarWardrobeDrawer open initialTab={workshop==='live2d'?'engines':'skin'} onOpenChange={setPersonaGalleryOpen} personaId={personaId}
                personaName={currentPersona?.name || '阿栖'} onPreviewStartup={() => setStartupOpen(true)}/>
            </Suspense>}
            home={<Suspense fallback={<UiSkeleton lines={4}/>}>
              <HomesteadView personaId={personaId} personas={personas} currentPersona={currentPersona}
                onSelectPersona={handleSelectHomesteadPersona}
                onBackToChat={() => setWorkshop(null)}
                onPlace={item => {
                  setPlacement({persona: personaId, item});
                  setHomeRevision(v => v + 1);
                  setWorkshop(null);
                  handleSelectHomesteadTab();
                }}/>
            </Suspense>}
          />
        </Suspense>
      ) : null}

      {startupOpen ? (
        <Suspense fallback={null}>
          <StartupSplashOverlay
            open={startupOpen}
            personaName={currentPersona?.name || '阿栖'}
            startupUrl={avatarPack?.states?.startup}
            muted={avatarPack?.skin?.startupMuted ?? true}
            maxSec={avatarPack?.skin?.startupMaxSec || 5}
            accentColor={customAccentColor || undefined}
            onDone={() => setStartupOpen(false)}
          />
        </Suspense>
      ) : null}

      {prefsOpen ? (
        <Suspense fallback={null}>
          <MuseSettingsModal
            open={prefsOpen}
            initialTab={settingsTab}
            onOpenChange={setPrefsOpen}
            personaId={personaId}
            personaName={currentPersona?.name || '阿栖'}
            libraryId={visualCard.library?.id}
            connected={!error}
            activeThemeId={activeThemeId}
            onThemeChange={setTheme}
            bubbleAccentId={bubbleAccentId}
            bubbleAccents={bubbleAccents}
            onBubbleAccentChange={setBubbleAccent}
            bubbleMode={bubbleMode}
            setBubbleMode={setBubbleMode}
            stylePresets={stylePresets}
            activeStyleId={activeStyleId}
            switchingStyle={switchingStyle}
            onStyleChange={handleStyleChange}
            onStyleChanged={(id) => {
              setActiveStyleId(id);
              void refreshStyles();
            }}
            voiceOptions={voiceOptions}
            fishVoiceOptions={fishVoiceOptions}
            fishTtsConfigured={fishTtsConfigured}
            grokVoiceOptions={grokVoiceOptions}
            grokTtsConfigured={grokTtsConfigured}
            geminiVoiceOptions={geminiVoiceOptions}
            geminiTtsConfigured={geminiTtsConfigured}
            selectedVoiceEngine={selectedVoiceEngine}
            selectedVoiceId={selectedVoiceId}
            onVoiceChange={handleVoiceChange}
            autoTts={autoTts}
            setAutoTts={setAutoTts}
            desktopMode={desktopMode}
            startInPetMode={startInPetMode}
            onToggleStartInPetMode={handleToggleStartInPetMode}
            alwaysOnTop={alwaysOnTop}
            onTogglePinWindow={handleTogglePinWindow}
            onOpenQuickSetup={() => setQuickSetupOpen(true)}
            onOpenWardrobe={() => setWorkshop('live2d')}
            onOpenShortcuts={handleOpenShortcuts}
            onDesktopInfoChange={(next) => {
              setDesktopMode(next.desktop);
              setMiniMode(next.miniMode);
              setPetMode(Boolean(next.petMode));
              setStartInPetMode(Boolean(next.startInPetMode));
              setForegroundSenseEnabled(Boolean(next.foregroundSenseEnabled));
              setAlwaysOnTop(next.alwaysOnTop);
            }}
            onDataImported={async () => {
              await Promise.all([
                refreshStyles(),
                refreshVoices(personaId),
                refreshState(personaId, activeSessionId),
                loadSessionsList(sessionQuery),
              ]);
              await onRefresh?.();
            }}
            onExportMarkdown={handleExportMarkdown}
            onOpenAdmin={onOpenAdmin}
            onLogout={onLogout}
            onVisualAssetUploaded={() => {
              visualCard.refresh();
              setInspectorRefreshKey((k) => k + 1);
            }}
          />
        </Suspense>
      ) : null}

      <dialog
        ref={shortcutsDialogRef}
        className="muse-shortcut-dialog"
        aria-label="键盘快捷键"
      >
        {shortcutsOpen ? (
          <div className="muse-shortcut-card">
            <div className="muse-shortcut-head">
              <strong>键盘快捷键</strong>
              <button
                type="button"
                className="muse-icon-circle-sm"
                onClick={() => setShortcutsOpen(false)}
                aria-label="关闭快捷键"
                autoFocus
              >
                <X size={15} />
              </button>
            </div>
            <div className="muse-shortcut-list">
              <div><span>打开全局快捷命令 / 切角色</span><UiShortcutKey keys={['Ctrl', 'K']} /></div>
              <div><span>唤醒斜杠指令</span><UiShortcutKey keys={['/']} /></div>
              <div><span>新建对话</span><UiShortcutKey keys={['Alt', 'N']} /></div>
              <div><span>对话内查找关键词</span><UiShortcutKey keys={['Ctrl', 'Shift', 'F']} /></div>
              <div><span>空输入框回编上一句</span><UiShortcutKey keys={['↑']} /></div>
              <div><span>打开设置弹窗</span><UiShortcutKey keys={['Ctrl', ',']} /></div>
              <div><span>打开快捷键说明</span><UiShortcutKey keys={['Ctrl', '/']} /></div>
              <div><span>发送消息 / Shift+Enter 换行</span><UiShortcutKey keys={['Enter']} /></div>
              {desktopMode ? (
                <>
                  <div><span>全局呼出迷你窗</span><UiShortcutKey keys={['Alt', 'Space']} /></div>
                  <div><span>全局截屏直问</span><UiShortcutKey keys={['Alt', 'Shift', 'S']} /></div>
                </>
              ) : null}
            </div>
          </div>
        ) : null}
      </dialog>

      {memoryDrawerOpen ? (
        <Suspense fallback={null}>
          <RelationshipMemoryDrawer
            open={memoryDrawerOpen}
            onOpenChange={(next) => {
              setMemoryDrawerOpen(next);
              if (!next) setInspectorRefreshKey((k) => k + 1);
            }}
            personaId={personaId}
            personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
            sessionId={activeSessionId}
            onCountChange={(count) => setCompanionState((prev) => ({ ...prev, memoryCount: count }))}
            onProactiveSent={(payload) => {
              if (payload.sessionId && payload.sessionId !== activeSessionId) {
                void openSession(payload.sessionId);
              } else {
                setMessages((prev) => [
                  ...prev,
                  {
                    id: `care_${Date.now()}`,
                    role: 'assistant',
                    text: payload.text,
                    mood: payload.slotLabel || '主动关怀',
                    innerThought: payload.innerThought,
                    createdAt: Date.now(),
                  },
                ]);
              }
              void loadSessionsList(sessionQuery);
              setMemoryDrawerOpen(false);
              setWorkspaceTab('chat');
            }}
          />
        </Suspense>
      ) : null}

      {quickSetupOpen ? (
        <Suspense fallback={null}>
          <FirstLaunchSetupPage
            mode="dialog"
            initialView="local"
            open={quickSetupOpen}
            onOpenChange={setQuickSetupOpen}
            onCompleted={async () => {
              await refreshStyles();
              await onRefresh?.();
            }}
          />
        </Suspense>
      ) : null}

      {remindersOpen ? (
        <Suspense fallback={null}>
          <RemindersDialog
            open={remindersOpen}
            onOpenChange={(next) => {
              setRemindersOpen(next);
              if (!next) setInspectorRefreshKey((k) => k + 1);
            }}
            personaId={personaId}
            sessionId={activeSessionId}
          />
        </Suspense>
      ) : null}

      <UiDialog
        open={commandOpen}
        onOpenChange={setCommandOpen}
        title="快捷命令"
        description=""
      >
        <div style={{ display: 'grid', gap: 10 }}>
          <input
            ref={commandInputRef}
            type="search"
            className="ui-input"
            aria-label="搜索命令"
            placeholder="输入意图、工作区或风格，如：设置 / 黑金 / 家园…"
            value={commandQuery}
            onChange={(ev) => setCommandQuery(ev.target.value)}
            onKeyDown={(ev) => {
              if (ev.nativeEvent.isComposing || ev.keyCode === 229) return;
              if (ev.key === 'Escape' && commandQuery) {
                ev.preventDefault();
                ev.stopPropagation();
                setCommandQuery('');
                return;
              }
              if (!filteredCommands.length) return;
              if (ev.key === 'ArrowDown') {
                ev.preventDefault();
                setCommandIndex((prev) => (prev + 1) % filteredCommands.length);
              } else if (ev.key === 'ArrowUp') {
                ev.preventDefault();
                setCommandIndex((prev) => (prev - 1 + filteredCommands.length) % filteredCommands.length);
              } else if (ev.key === 'Enter') {
                ev.preventDefault();
                const picked = filteredCommands[commandIndex] || filteredCommands[0];
                if (picked) handleCommandSelect(picked.id);
              }
            }}
          />
          {filteredCommands.length ? (
            <div
              className="ui-command-list"
              role="listbox"
              aria-label="命令结果"
              style={{ maxHeight: '56vh', overflowY: 'auto' }}
            >
              {filteredCommands.map((entry, idx) => {
                const prevGroup = idx > 0 ? filteredCommands[idx - 1].group : '';
                return (
                  <div key={entry.id}>
                    {entry.group !== prevGroup ? (
                      <div
                        aria-hidden="true"
                        style={{
                          fontSize: 11,
                          fontWeight: 600,
                          color: 'var(--ui-muted)',
                          padding: '8px 10px 4px',
                          letterSpacing: '0.02em',
                        }}
                      >
                        {entry.group}
                      </div>
                    ) : null}
                    <button
                      type="button"
                      role="option"
                      aria-selected={commandIndex === idx}
                      data-highlighted={commandIndex === idx || undefined}
                      className="ui-menu-item"
                      onMouseEnter={() => setCommandIndex(idx)}
                      onClick={() => handleCommandSelect(entry.id)}
                    >
                      <span>{entry.label}</span>
                      {entry.shortcut ? <UiShortcutKey keys={entry.shortcut} /> : null}
                    </button>
                  </div>
                );
              })}
            </div>
          ) : (
            <UiEmptyState
              illustration="search"
              title={`没有匹配“${commandQuery}”的命令`}
              description="可直接执行下方推荐操作或清空筛选。"
            >
              <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, justifyContent: 'center' }}>
                {commandSuggestions.map((entry) => (
                  <UiButton
                    key={`cmd-sug-${entry.id}`}
                    size="sm"
                    variant="outline"
                    onClick={() => handleCommandSelect(entry.id)}
                  >
                    {entry.label}
                  </UiButton>
                ))}
                <UiButton
                  size="sm"
                  variant="primary"
                  onClick={() => {
                    setCommandQuery('');
                    commandInputRef.current?.focus();
                  }}
                >
                  清空筛选
                </UiButton>
              </div>
            </UiEmptyState>
          )}
        </div>
      </UiDialog>
    </UiTheme>
  );
}
