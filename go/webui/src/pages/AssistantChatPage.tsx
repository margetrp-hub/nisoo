import {
  createRovingTabindex,
  findZeroResultSuggestions,
  scoreFuzzyMatch,
  startSafeViewTransition,
  trackDualSpringIndicator,
} from '@ai-design-system/effects';
import {
  DEFAULT_BUNDLES,
  UiApprovalCard,
  UiBackdrop,
  UiButton,
  UiDialog,
  UiEmptyState,
  UiFamilyDrawer,
  UiPaneResizer,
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
  BookmarkPlus,
  Check,
  ChevronDown,
  FolderOpen,
  KanbanSquare,
  Menu,
  MessageCircle,
  Phone,
  Plus,
  Search,
  Settings,
  Shield,
  Sparkles,
  Upload,
  UserPlus,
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
import { BUILTIN_PARTY_OPTIONS, type MuseWorkspaceTab, type NisooShellMode } from '../components/chat/types';
import { ChatMessageList, type ChatCheckpointInfo } from '../components/chat/ChatMessageList';
import { NisooUnifiedSidebar, type SideChatBranchRecord } from '../components/chat/NisooUnifiedSidebar';
import { NisooDarkRail, type RailSeatItem } from '../components/chat/NisooDarkRail';
import { FloatingCompanionCard, type FloatingTurnAnchor } from '../components/chat/FloatingCompanionCard';
import { ChatPresenceDock, type PresenceBubble } from '../components/chat/ChatPresenceDock';
import { NisooRightBoardPanel } from '../components/chat/NisooRightBoardPanel';
import { ProactiveBriefingPanel } from '../components/chat/ProactiveBriefingPanel';
import { multiSessionStore, useMultiSessionStatuses } from '../components/chat/multiSessionStore';
import { MuseBottomSheetDialog, MuseNavDrawerDialog } from '../components/chat/NisooMobileDialogs';
import type { InspectorTabId } from '../components/chat/PersonaInspectorPanel';
import { type ExecutionReceiptItem } from '../components/chat/ExecutionReceiptCards';
import {
  CompanionTaskBanner,
  deriveCompanionTaskPhase,
  type SwarmDelegationItem,
} from '../components/chat/CompanionTaskBanner';
import type { MaterialsHubTab, WorkspaceProject } from '../components/MaterialsHubView';
import type { MemoryDetailTarget } from '../components/MemoryDetailDialog';
import type { UsedMemoryRef } from '../components/chat/types';
import { useSpeakingLevel } from '../components/chat/speakingLevelStore';
import { createStreamDeltaCoalescer } from '../components/chat/streamCoalescer';
import { usePersonaVisualCard } from '../components/chat/usePersonaVisualCard';
import { useCompanionEvents } from '../components/chat/useCompanionEvents';
import { useCompanionSessions } from '../components/chat/useCompanionSessions';
import { useVoiceCall } from '../components/chat/useVoiceCall';
import { resolveDayCycle } from '../components/chat/voiceSentenceEmotion';
import { EXPRESSIONS_UPDATED_EVENT } from '../components/stage/ExpressionPackStudio';
import { DesktopWindowControls } from '../components/DesktopWindowControls';
import { triggerLatestUndo } from '../components/ui';
import type { SettingsSectionId } from '../components/NisooSettingsModal';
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
const DEFAULT_COMPANION_NAME = 'Nisoo';
const DEFAULT_COMPANION_VIDEO_URL = '/avatars/default-idle.mp4';
const DEFAULT_COMPANION_POSTER_URL = '/avatars/default-poster.jpg';

const NisooSettingsModal = lazy(() =>
  import('../components/NisooSettingsModal').then((m) => ({ default: m.NisooSettingsModal })),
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
const NisooGoalsView = lazy(() =>
  import('../components/chat/NisooGoalsView').then((m) => ({ default: m.NisooGoalsView })),
);
const PersonaInspectorPanel = lazy(() =>
  import('../components/chat/PersonaInspectorPanel').then((m) => ({ default: m.PersonaInspectorPanel })),
);
const MaterialsHubView = lazy(() =>
  import('../components/MaterialsHubView').then((m) => ({ default: m.MaterialsHubView })),
);
const PartnersHubView = lazy(() =>
  import('../components/PartnersHubView').then((m) => ({ default: m.PartnersHubView })),
);
const ProjectDocSidePanel = lazy(() =>
  import('../components/chat/ProjectDocSidePanel').then((m) => ({ default: m.ProjectDocSidePanel })),
);
import type { ProjectDocTarget } from '../components/chat/ProjectDocSidePanel';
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
import type { DesktopAutonomyMode } from '@ai-design-system/tokens/desktop-shell';
import {
  captureDesktopScreen,
  isDesktopQueryOrRuntime,
  isMacOSDesktop,
  notifyDesktop,
  readDesktopClipboardImage,
  readDesktopClipboardText,
  setDesktopMiniMode,
  setDesktopPetMode,
  setDesktopStartInPetMode,
  showDesktopWindowSystemMenu,
  toggleDesktopAlwaysOnTop,
  toggleMaximiseDesktopWindow,
} from '../lib/desktopBridge';
import {
  useChatDesktopShellBridge,
  useChatGlobalShortcuts,
} from '../components/chat/useChatDesktopAndShortcuts';
import { useUiTheme } from '../theme';
import { partnerPresenceState } from '../components/PartnerAvatar';
import '../styles/workspace-layers.css';

import {
  PausedLoopVideo,
  buildPersonaQuickPrompts,
  buildWorkspaceCommandEntries,
  copyTextFallback,
  stripMoodTag,
  updateTailMessage,
  type ChatCommandEntry,
  type WorkspaceTab,
} from '../components/chat/chatPageHelpers';
import { ChatWorkspaceHeader } from '../components/chat/ChatWorkspaceHeader';
import { CommandPaletteDialog, ShortcutsHintDialog } from '../components/chat/CommandPaletteDialog';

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
  initialSettingsSection,
  onConsumeInitialSettingsSection,
  onLogout,
  onRefresh,
}: {
  data: DashboardData;
  activeInstanceId: string;
  initialSettingsSection?: SettingsSectionId | null;
  onConsumeInitialSettingsSection?: () => void;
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
    const firstForeground = personas.find((p) => p.foregroundActive !== false && p.lifecycleTier !== 'archived');
    // No personas[0] fallback: the list includes archived built-ins (aqi),
    // and picking the first row resurrects the retired hardcoded default.
    // Empty means "no companion yet" and the UI shows the invite/import state.
    return data.config.activePersonaId || activeInstancePersona || firstForeground?.id || DEFAULT_COMPANION_PERSONA_ID;
  }, [activeInstanceId, data.agentInstances.items, data.config.activePersonaId, personas]);

  const {
    activeThemeId,
    designSystemTheme: designTheme,
    isDark,
    setTheme,
    applyBundle,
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
  const [shellMode, setShellMode] = useState<NisooShellMode>(() => {
    try {
      const saved = window.localStorage.getItem('nisoo:shell-mode:v1');
      return saved === 'work' ? 'work' : 'chat';
    } catch {
      return 'chat';
    }
  });
  const [workAutonomyMode, setWorkAutonomyMode] = useState<DesktopAutonomyMode>(() => {
    try {
      const saved = window.localStorage.getItem('nisoo:work-autonomy:v1');
      if (saved === 'auto' || saved === 'solo' || saved === 'approve') return saved;
    } catch {
      // ignore storage errors
    }
    return 'approve';
  });
  const handleChangeWorkAutonomyMode = useCallback((next: DesktopAutonomyMode) => {
    setWorkAutonomyMode(next);
    try {
      window.localStorage.setItem('nisoo:work-autonomy:v1', next);
    } catch {
      // ignore storage errors
    }
    void apiRequest('/api/v1/companion/ui-preferences', {
      method: 'PUT',
      body: JSON.stringify({ workAutonomyMode: next }),
    }).catch(() => {});
  }, []);
  const [defaultChatModelLabel, setDefaultChatModelLabel] = useState('');
  const [workspaceTab, setWorkspaceTab] = useState<WorkspaceTab>(() => {
    try {
      const saved = window.localStorage.getItem('nisoo:workspace-tab:v1');
      if (saved === 'chat' || saved === 'space' || saved === 'partners' || saved === 'agents' || saved === 'goals') {
        return saved;
      }
    } catch {
      // ignore
    }
    return 'chat';
  });
  const switchWorkspaceTab = useCallback((next: SetStateAction<WorkspaceTab>) => {
    startSafeViewTransition(() => {
      setWorkspaceTab((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        try {
          if (resolved === 'chat' || resolved === 'space' || resolved === 'partners' || resolved === 'agents' || resolved === 'goals') {
            window.localStorage.setItem('nisoo:workspace-tab:v1', resolved);
          }
        } catch {
          // ignore
        }
        return resolved;
      });
    });
  }, []);
  const handleChangeShellMode = useCallback((next: NisooShellMode) => {
    try {
      window.localStorage.setItem('nisoo:shell-mode:v1', next);
    } catch {
      // ignore storage errors
    }
    void apiRequest('/api/v1/companion/ui-preferences', {
      method: 'PUT',
      body: JSON.stringify({ shellMode: next }),
    }).catch(() => {});
    startSafeViewTransition(() => {
      setShellMode(next);
      if (next === 'work') {
        setInspectorOpen(false);
        setWorkspaceTab((cur) => (cur === 'homestead' || cur === 'presence' ? 'chat' : cur));
      }
    });
  }, []);
  const [sidebarOpen, setSidebarOpen] = useState(false);
  const [desktopSidebarExpanded, setDesktopSidebarExpanded] = useState(() => {
    try {
      const saved = window.localStorage.getItem('nisoo:sidebar-expanded:v1');
      if (saved === '1') return true;
      if (saved === '0') return false;
    } catch {
      // ignore
    }
    return typeof window !== 'undefined' ? window.innerWidth >= 1080 : true;
  });
  const [leftSidebarWidth, setLeftSidebarWidth] = useState<number>(() => {
    try {
      const saved = Number(window.localStorage.getItem('nisoo:left-width:v1'));
      if (Number.isFinite(saved) && saved >= 200 && saved <= 420) return saved;
    } catch {
      // ignore
    }
    return 248;
  });
  const [rightInspectorWidth, setRightInspectorWidth] = useState<number>(() => {
    try {
      const saved = Number(window.localStorage.getItem('nisoo:right-width:v1'));
      if (Number.isFinite(saved) && saved >= 260 && saved <= 620) return saved;
    } catch {
      // ignore
    }
    return 320;
  });
  const [inspectorOpen, setInspectorOpen] = useState(() => {
    try {
      return window.localStorage.getItem('nisoo:inspector-open:v1') === '1';
    } catch {
      return false;
    }
  });
  const [floatingCardCollapsed, setFloatingCardCollapsed] = useState(false);
  const [rightBoardView, setRightBoardView] = useState<'board' | 'persona'>(() => {
    try {
      return window.localStorage.getItem('nisoo:right-board-view:v1') === 'persona' ? 'persona' : 'board';
    } catch {
      return 'board';
    }
  });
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
  const [activeTurnMode, setActiveTurnMode] = useState<'work' | 'chitchat'>('work');
  const [projects, setProjects] = useState<WorkspaceProject[]>([]);
  const [activeProjectId, setActiveProjectId] = useState('default');
  const [draftProjectId, setDraftProjectId] = useState('');
  const [presenceBubbleDismissedKey, setPresenceBubbleDismissedKey] = useState('');
  const [nativeAssistant, setNativeAssistant] = useState<string>('default');
  const [includeProjectRules, setIncludeProjectRules] = useState(true);
  const [nativeThreads, setNativeThreads] = useState<Record<string, string>>({});
  const [sessionReceipts, setSessionReceipts] = useState<ExecutionReceiptItem[]>([]);
  const [sessionDelegations, setSessionDelegations] = useState<SwarmDelegationItem[]>([]);
  const [completionBannerDismissed, setCompletionBannerDismissed] = useState(false);
  const [activeMemoryDetail, setActiveMemoryDetail] = useState<MemoryDetailTarget | null>(null);
  const [sideChatAnchor, setSideChatAnchor] = useState<SideChatAnchor | null>(null);
  const [sideChatBranches, setSideChatBranches] = useState<SideChatBranchRecord[]>(() => {
    try {
      const raw = window.sessionStorage.getItem('nisoo:sidechat-branches:v1');
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) return parsed.slice(0, 12);
      }
    } catch {
      // ignore
    }
    return [];
  });
  const [chatDragOver, setChatDragOver] = useState(false);
  const chatDragCounterRef = useRef(0);
  const [personaMenuOpen, setPersonaMenuOpen] = useState(false);
  const [hasUnreadBelow, setHasUnreadBelow] = useState(false);
  const [sendingLocal, setSendingLocal] = useState(false);
  const [error, setError] = useState('');
  const multiSessionStatuses = useMultiSessionStatuses();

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
  useEffect(() => {
    if (initialSettingsSection) {
      setSettingsTab(initialSettingsSection);
      setPrefsOpen(true);
      onConsumeInitialSettingsSection?.();
    }
  }, [initialSettingsSection, onConsumeInitialSettingsSection]);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [commandOpen, setCommandOpen] = useState(false);
  const [commandQuery, setCommandQuery] = useState('');
  const [commandIndex, setCommandIndex] = useState(0);
  const commandInputRef = useRef<HTMLInputElement | null>(null);
  const [workshop, setWorkshop] = useState<'puppet' | 'archetypes' | 'home' | 'wardrobe' | 'live2d' | null>(null);
  const [placement, setPlacement] = useState<{persona: string; item: string} | null>(null);
  const [homeRevision, setHomeRevision] = useState(0);
  const setPersonaGalleryOpen = useCallback((value: boolean) => setWorkshop(value ? 'puppet' : null), []);
  const [shareModalOpen, setShareModalOpen] = useState(false);
  const [shareFocusMediaUrl, setShareFocusMediaUrl] = useState('');
  const [avatarPack, setAvatarPack] = useState<AvatarPackInfo | null>(null);
  const [expressionItems, setExpressionItems] = useState<Record<string, string>>({});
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
  const [artifactHistory, setArtifactHistory] = useState<ArtifactPreviewItem[]>([]);
  const [activeArtifact, setActiveArtifact] = useState<ArtifactPreviewItem | null>(null);
  const handlePreviewArtifact = useCallback((item: ArtifactPreviewItem) => {
    setArtifactHistory((prev) => {
      const exists = prev.some(
        (it) => it.language === item.language && it.code === item.code && it.title === item.title,
      );
      if (exists) return prev;
      return [...prev.slice(-19), item];
    });
    setActiveArtifact(item);
  }, []);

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
  const chatColumnRef = useRef<HTMLDivElement | null>(null);
  const [composerDockEl, setComposerDockEl] = useState<HTMLDivElement | null>(null);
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
      const prev = window.localStorage.getItem(key) || window.sessionStorage.getItem(key) || '';
      const resolved = typeof next === 'function' ? next(prev) : next;
      if (resolved.trim()) window.localStorage.setItem(key, resolved);
      else {
        window.localStorage.removeItem(key);
        window.sessionStorage.removeItem(key);
      }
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

  const clearComposerQuote = useCallback(() => {
    composerHostRef.current?.clearQuote();
  }, []);

  useChatGlobalShortcuts({
    switchWorkspaceTab,
    setCommandOpen,
    setMobileSheetOpen,
    setInspectorOpen,
    setSidebarOpen,
    setDesktopSidebarExpanded,
    setSettingsTab,
    setPrefsOpen,
    setShortcutsOpen,
    setWorkspaceTab,
    setSearchOpen,
    setMsgQuery,
    searchInputRef,
    composerInputRef,
    clearComposerQuote,
  });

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
    const mqMobile = window.matchMedia('(max-width: 767px)');
    const mqCompact = window.matchMedia('(max-width: 1079px)');
    const mqSidebarCollapse = window.matchMedia('(max-width: 1039px)');
    const syncViewport = () => {
      setIsMobileViewport(mqMobile.matches);
      setIsCompactInspectorViewport(mqCompact.matches);
      if (mqSidebarCollapse.matches) {
        setDesktopSidebarExpanded(false);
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

  useChatDesktopShellBridge({
    setDesktopMode,
    setMiniMode,
    setPetMode,
    setPetDisplayMode,
    setStartInPetMode,
    setForegroundSenseEnabled,
    setAlwaysOnTop,
    setSidebarOpen,
    addComposerImages,
    composerInputRef,
    setPrivateMessages,
  });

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
    startDraftSession,
    createNewSession,
    promoteEphemeralSession,
    handoffSessionDeliverable,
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

  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const partyModeRef = useRef(partyMode);
  partyModeRef.current = partyMode;
  const [readyNativeAssistants, setReadyNativeAssistants] = useState<Array<{ id: string; label: string; hint?: string }>>([]);

  const activeSessionRuntime = activeSessionId ? multiSessionStatuses[activeSessionId] : undefined;
  const sending = Boolean(
    sendingLocal ||
      activeSessionRuntime?.status === 'streaming' ||
      activeSessionRuntime?.status === 'waiting_approval',
  );

  const handleChangeNativeAssistant = useCallback((nextAgent: string) => {
    setNativeAssistant(nextAgent);
    if (activeSessionIdRef.current) {
      multiSessionStore.setSessionMeta(activeSessionIdRef.current, { agent: nextAgent });
    }
  }, []);

  useEffect(() => {
    if (!activeSessionId) return;
    const matchedSession = sessions.find((s) => s.id === activeSessionId);
    setActiveTurnMode(matchedSession?.mode === 'chitchat' ? 'chitchat' : 'work');
    const savedAgent = multiSessionStore.getAgent(activeSessionId) || matchedSession?.engineId || 'default';
    setNativeAssistant(savedAgent || 'default');
    const savedThreads = multiSessionStore.getThreads(activeSessionId);
    if (matchedSession?.engineId && matchedSession?.nativeThreadId && !savedThreads[matchedSession.engineId]) {
      savedThreads[matchedSession.engineId] = matchedSession.nativeThreadId;
      multiSessionStore.setSessionMeta(activeSessionId, {
        agent: matchedSession.engineId,
        threadAgent: matchedSession.engineId,
        threadId: matchedSession.nativeThreadId,
      });
    }
    if (Object.keys(savedThreads).length > 0) {
      setNativeThreads(savedThreads);
    } else {
      setNativeThreads({});
    }
  }, [activeSessionId, sessions]);

  useEffect(() => {
    const controller = new AbortController();
    void apiRequest<{ items?: Array<{ id?: string; model?: string; enabled?: boolean; capabilities?: string[]; priority?: number }> }>(
      '/api/v1/model-endpoints',
      { signal: controller.signal },
    )
      .then((res) => {
        if (controller.signal.aborted || !Array.isArray(res.items)) return;
        const chatEps = res.items
          .filter((ep) => ep.enabled !== false && (!ep.capabilities || ep.capabilities.includes('chat')))
          .sort((a, b) => (b.priority ?? 0) - (a.priority ?? 0));
        const top = chatEps[0] || res.items[0];
        const label = (top?.model || top?.id || '').trim();
        if (label) setDefaultChatModelLabel(label);
      })
      .catch(() => {});
    return () => controller.abort();
  }, []);

  useEffect(() => {
    try {
      window.localStorage.setItem('nisoo:sidebar-expanded:v1', desktopSidebarExpanded ? '1' : '0');
      window.localStorage.setItem('nisoo:inspector-open:v1', inspectorOpen ? '1' : '0');
      window.localStorage.setItem('nisoo:right-board-view:v1', rightBoardView);
    } catch {
      // ignore
    }
  }, [desktopSidebarExpanded, inspectorOpen, rightBoardView]);

  useEffect(() => {
    if (activeSessionId && !activeSessionId.startsWith('draft:')) {
      try {
        window.localStorage.setItem('nisoo:active-session:v1', activeSessionId);
      } catch {
        // ignore
      }
    }
  }, [activeSessionId]);

  useEffect(() => {
    void refreshStyles();
    void loadSessionsList().then((list) => {
      if (list.length > 0 && !activeSessionId) {
        let savedId = '';
        try {
          savedId = window.localStorage.getItem('nisoo:active-session:v1') || '';
        } catch {
          savedId = '';
        }
        const preferred = (savedId && list.find((s) => s.id === savedId)) || list[0];
        if (preferred) void openSession(preferred.id);
      }
    });
    // Hydrate persisted SQLite side-chat branches (survives restarts & brain_sync)
    void apiRequest<{
      items?: Array<{
        id: string;
        sessionId: string;
        sessionTitle: string;
        anchorRole: 'user' | 'assistant';
        anchorText: string;
        updatedAt: string;
      }>;
    }>('/api/v1/companion/side-chats')
      .then((res) => {
        if (!Array.isArray(res?.items) || res.items.length === 0) return;
        const hydrated: SideChatBranchRecord[] = res.items.slice(0, 20).map((it) => ({
          id: it.id,
          sessionId: it.sessionId,
          sessionTitle: it.sessionTitle || '日常陪伴',
          role: it.anchorRole === 'user' ? 'user' : 'assistant',
          anchorText: it.anchorText || '',
          updatedAt: Date.parse(it.updatedAt) || Date.now(),
        }));
        setSideChatBranches(hydrated);
      })
      .catch(() => {});
    // Hydrate cross-device UI preferences on fresh devices
    void apiRequest<{ preferences?: Record<string, unknown> }>('/api/v1/companion/ui-preferences')
      .then((res) => {
        const prefs = res?.preferences;
        if (!prefs || typeof prefs !== 'object') return;
        if (!window.localStorage.getItem('nisoo:shell-mode:v1') && (prefs.shellMode === 'work' || prefs.shellMode === 'chat')) {
          setShellMode(prefs.shellMode);
        }
        if (
          !window.localStorage.getItem('nisoo:work-autonomy:v1') &&
          (prefs.workAutonomyMode === 'auto' || prefs.workAutonomyMode === 'solo' || prefs.workAutonomyMode === 'approve')
        ) {
          setWorkAutonomyMode(prefs.workAutonomyMode);
        }
      })
      .catch(() => {});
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
      setNativeAssistant('default');
      setDraftProjectId('');
      startDraftSession(personaId && personaId !== '__direct__' ? personaId : defaultPersonaId);
    };
    window.addEventListener('nisoo:new-session-shortcut', onNewSess);
    return () => window.removeEventListener('nisoo:new-session-shortcut', onNewSess);
  }, [defaultPersonaId, personaId, startDraftSession]);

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
  const privateDraftKey = `nisoo:chat-draft:v1:${activeSessionId || personaId || 'new'}`;
  const draftStorageKey = partyMode ? `nisoo:party-draft:${trackingScope}` : privateDraftKey;
  draftStorageKeyRef.current = draftStorageKey;
  const currentScope = useRef(trackingScope);
  useLayoutEffect(() => {
    currentScope.current = trackingScope;
  }, [trackingScope]);

  const scrollMessagesToBottom = useCallback((behavior: ScrollBehavior) => {
    const scroller = listBottomRef.current?.closest('.assistant-chat-messages');
    if (scroller instanceof HTMLElement) {
      scroller.scrollTo({ top: scroller.scrollHeight, behavior });
      return;
    }
    listBottomRef.current?.scrollIntoView({ behavior, block: 'end' });
  }, []);

  useEffect(() => {
    const dock = composerDockEl;
    const col = chatColumnRef.current;
    if (!dock || !col) return;
    const syncIslandHeight = () => {
      const h = Math.ceil(dock.getBoundingClientRect().height);
      if (h > 0) col.style.setProperty('--nisoo-island-h', `${h}px`);
    };
    syncIslandHeight();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(syncIslandHeight);
    ro.observe(dock);
    return () => ro.disconnect();
  }, [composerDockEl, workspaceTab]);

  useEffect(() => {
    const grew = messages.length > prevMsgCountRef.current;
    prevMsgCountRef.current = messages.length;
    if (nearBottom) {
      if (!autoScrollRafRef.current) {
        autoScrollRafRef.current = window.requestAnimationFrame(() => {
          autoScrollRafRef.current = 0;
          scrollMessagesToBottom(sending || prefersReducedMotion ? 'auto' : 'smooth');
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
  }, [messages, nearBottom, prefersReducedMotion, scrollMessagesToBottom, sending]);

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

  const handleWorkUpdated = useCallback(
    (payload: { type: string; title?: string; text?: string }) => {
      setInspectorRefreshKey((k) => k + 1);
      if (payload.type === 'approval_required') {
        toast.notify({
          title: payload.title || '有操作等待确认',
          description: (payload.text || '请在右侧看板查看并批准或拒绝。').slice(0, 80),
          tone: 'warning',
          duration: 4200,
        });
      }
    },
    [toast],
  );

  const handleToggleTurnMode = useCallback(async () => {
    const nextMode: 'work' | 'chitchat' = activeTurnMode === 'chitchat' ? 'work' : 'chitchat';
    setActiveTurnMode(nextMode);
    if (activeSessionId) {
      try {
        await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(activeSessionId)}`, {
          method: 'PUT',
          body: JSON.stringify({ mode: nextMode }),
        });
        void loadSessionsList(sessionQuery);
      } catch {
        // Keep local toggle active; next send will also pass mode explicitly.
      }
    }
    toast.notify({
      title: nextMode === 'chitchat' ? '已切到闲聊模式' : '已切到干活模式',
      description: nextMode === 'chitchat' ? '偏重伙伴人设与陪伴交流' : '直给结论，工具与派活通道全开',
      tone: 'info',
      duration: 2400,
    });
  }, [activeSessionId, activeTurnMode, loadSessionsList, sessionQuery, toast]);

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
    onWorkUpdated: handleWorkUpdated,
  });

  useEffect(() => {
    const controller = new AbortController();
    const targetPid = personaId || DEFAULT_AVATAR_PERSONA_ID;
    void apiRequest<{ items?: Record<string, string> }>(
      `/api/v1/companion/expressions?personaId=${encodeURIComponent(targetPid)}`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) {
          setExpressionItems(res.items || {});
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) setExpressionItems({});
      });
    const onExprUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<{ personaId?: string; items?: Record<string, string> }>).detail;
      if (detail && detail.personaId === targetPid && detail.items) {
        setExpressionItems(detail.items);
      }
    };
    window.addEventListener(EXPRESSIONS_UPDATED_EVENT, onExprUpdated);
    return () => {
      controller.abort();
      window.removeEventListener(EXPRESSIONS_UPDATED_EVENT, onExprUpdated);
    };
  }, [personaId]);

  const {
    listening,
    recordingAudio,
    speakingMsgId,
    voiceSource,
    activeEmotion,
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
    const sid = activeSessionIdRef.current;
    if (sid) {
      multiSessionStore.abortSession(sid);
    }
    abortRef.current?.abort();
    abortRef.current = null;
    stopAudioPlayback();
    setSendingLocal(false);
    setMessages((prev) => prev.map((m) => (m.statusText ? { ...m, statusText: undefined } : m)));
  }, [setMessages, stopAudioPlayback]);

  const updateSessionMessages = useCallback(
    (sid: string, updater: SetStateAction<ChatMessage[]>) => {
      if (sid && !partyModeRef.current) {
        multiSessionStore.setMessages(sid, updater);
      }
      if (!sid || sid === activeSessionIdRef.current || partyModeRef.current) {
        setMessages(updater);
      }
    },
    [setMessages],
  );

  const streamRound = useCallback(async (
    nextHistory: ChatMessage[],
    imagesForLastUser: string[],
    ensuredSessionId: string,
    draftBackup?: { text: string; images: string[] },
    overridePersonaId?: string,
  ) => {
    const effectivePersonaId = (overridePersonaId || personaId).trim() || personaId;
    const assistantMsgId = `a_${Date.now()}`;
    const placeholder: ChatMessage = {
      id: assistantMsgId,
      role: 'assistant',
      text: '',
      statusText: '正在思考…',
      createdAt: Date.now(),
    };
    const controller = new AbortController();
    abortRef.current = controller;
    if (ensuredSessionId) {
      multiSessionStore.beginRun(ensuredSessionId, 'default', controller);
    } else {
      setSendingLocal(true);
    }
    updateSessionMessages(ensuredSessionId, [...nextHistory, placeholder]);
    setError('');
    if (callModeRef.current || autoTts) {
      stopAudioPlayback();
    }

    let completedAssistantMsg: ChatMessage | null = null;
    let accumulatedText = '';
    let spokenOffset = 0;
    let receivedTerminalEvent = false;
    const coalescer = createStreamDeltaCoalescer((pending) => {
      updateSessionMessages(ensuredSessionId, (prev) =>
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
          personaId: effectivePersonaId,
          styleId: activeStyleId || undefined,
          sessionId: ensuredSessionId,
          projectId: activeProjectId && activeProjectId !== 'default' ? activeProjectId : undefined,
          mode: activeTurnMode,
          autonomyMode: workAutonomyMode,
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
          updateSessionMessages(ensuredSessionId, (prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, statusText: msg })));
        } else if (eventName === 'tool') {
          const stepStatus = typeof parsed.status === 'string' ? parsed.status : 'running';
          if (stepStatus === 'running') {
            coalescer.flush();
            accumulatedText = '';
          }
          const stepId = typeof parsed.id === 'string' && parsed.id ? parsed.id : `t-${Date.now()}`;
          const stepItem = {
            id: stepId,
            name: typeof parsed.name === 'string' ? parsed.name : 'tool',
            label: typeof parsed.label === 'string' ? parsed.label : '执行操作',
            summary: typeof parsed.summary === 'string' ? parsed.summary : undefined,
            status: stepStatus,
            output: typeof parsed.output === 'string' ? parsed.output : undefined,
            durationMs: typeof parsed.durationMs === 'number' ? parsed.durationMs : undefined,
          };
          updateSessionMessages(ensuredSessionId, (prev) =>
            updateTailMessage(prev, assistantMsgId, (m) => {
              const list = Array.isArray(m.toolSteps) ? [...m.toolSteps] : [];
              const idx = list.findIndex((s) => s.id === stepId);
              if (idx >= 0) list[idx] = { ...list[idx], ...stepItem };
              else list.push(stepItem);
              return stepStatus === 'running' ? { ...m, text: '', toolSteps: list } : { ...m, toolSteps: list };
            }),
          );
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
          const oocNotice = typeof parsed.oocNotice === 'string' ? parsed.oocNotice.trim() : '';
          const degradedTools = Array.isArray(parsed.degradedTools)
            ? parsed.degradedTools.filter((item): item is string => typeof item === 'string' && item.trim().length > 0)
            : [];
          const suppressVoice = parsed.suppressVoice === true;
          if (degradedTools.length > 0) {
            toast.notify({
              title: '部分本机工具不可用',
              description: degradedTools.slice(0, 3).join(' · ').slice(0, 96),
              tone: 'warning',
              duration: 4500,
            });
          }
          if (oocNotice) {
            toast.notify({
              title: '导演指令已生效',
              description: oocNotice.slice(0, 80),
              tone: 'info',
              duration: 2800,
            });
          }
          if (parsed.directorState && typeof parsed.directorState === 'object') {
            setInspectorRefreshKey((k) => k + 1);
          }
          if (autoCaptured?.memory) {
            const memSummary = autoCaptured.memory.title || autoCaptured.memory.content;
            void notifyDesktop(`${currentPersona?.name || '伙伴'}记下啦`, memSummary);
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
          updateSessionMessages(ensuredSessionId, (prev) =>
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
          if (!suppressVoice) {
            if (partyReplies && partyReplies.length > 0 && (autoTts || callModeRef.current)) {
              partyReplies.forEach((turn) => {
                enqueueTtsText(turn.text, assistantMsgId, { personaId: turn.personaId, voiceId: turn.voiceId });
              });
            } else {
              flushTtsSentences(true);
            }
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

      let finalRunStatus: 'idle' | 'completed' | 'error' = 'completed';
      let finalRunError = '';
      if (!receivedTerminalEvent && !controller.signal.aborted) {
        finalRunStatus = 'error';
        finalRunError = '流式传输在完成前断开，已保留已生成内容，可点击继续生成。';
        const partial = accumulatedText.trim();
        updateSessionMessages(ensuredSessionId, (prev) =>
          updateTailMessage(prev, assistantMsgId, (m) => ({
            ...m,
            statusText: undefined,
            interrupted: Boolean(partial),
            text: partial || '连接意外中断，未能收到完整回复，请重试。',
          })),
        );
        if (partial && ensuredSessionId) {
          void apiRequest('/api/v1/companion/partial-message', {
            method: 'POST',
            body: JSON.stringify({ sessionId: ensuredSessionId, personaId, text: partial }),
          }).catch(() => {});
        }
        if (ensuredSessionId === activeSessionIdRef.current) {
          setError(finalRunError);
        }
      }
      if (ensuredSessionId) {
        multiSessionStore.finishRun(
          ensuredSessionId,
          controller.signal.aborted ? 'idle' : finalRunStatus,
          ensuredSessionId === activeSessionIdRef.current,
          finalRunError,
        );
      }

      if (completedAssistantMsg) {
        void notifyDesktop(currentPersona?.name || '伙伴回复了你', (completedAssistantMsg as ChatMessage).text.slice(0, 72));
      }
    } catch (cause) {
      coalescer.cancel();
      const partial = accumulatedText.trim();
      if ((cause as { name?: string })?.name === 'AbortError') {
        updateSessionMessages(ensuredSessionId, (prev) =>
          updateTailMessage(prev, assistantMsgId, (m) => ({
            ...m,
            statusText: undefined,
            interrupted: Boolean(partial),
          })),
        );
        if (partial && ensuredSessionId) {
          void apiRequest('/api/v1/companion/partial-message', {
            method: 'POST',
            body: JSON.stringify({ sessionId: ensuredSessionId, personaId, text: partial }),
          }).catch(() => {});
        }
        if (ensuredSessionId) {
          multiSessionStore.finishRun(ensuredSessionId, 'idle', ensuredSessionId === activeSessionIdRef.current);
        }
      } else {
        const errMsg = cause instanceof Error ? cause.message : '对话请求失败，请检查模型配置后重试。';
        if (ensuredSessionId) {
          multiSessionStore.finishRun(ensuredSessionId, 'error', ensuredSessionId === activeSessionIdRef.current, errMsg);
        }
        if (!ensuredSessionId || ensuredSessionId === activeSessionIdRef.current) {
          setError(errMsg);
        }
        if (partial && ensuredSessionId) {
          updateSessionMessages(ensuredSessionId, (prev) =>
            updateTailMessage(prev, assistantMsgId, (m) => ({
              ...m,
              statusText: undefined,
              interrupted: true,
              text: partial,
            })),
          );
          void apiRequest('/api/v1/companion/partial-message', {
            method: 'POST',
            body: JSON.stringify({ sessionId: ensuredSessionId, personaId, text: partial }),
          }).catch(() => {});
        } else {
          if (draftBackup && currentScope.current === JSON.stringify([ensuredSessionId, personaId, partyMode ? [...partyPersonaIds].sort() : null])) {
            composerHostRef.current?.restoreDraftIfEmpty(draftBackup);
          }
          updateSessionMessages(ensuredSessionId, (prev) => prev.filter((m) => m.id !== assistantMsgId || Boolean(m.text)));
        }
      }
    } finally {
      coalescer.cancel();
      if (abortRef.current === controller) abortRef.current = null;
      setSendingLocal(false);
      resumeCallAfterRound();
    }
  }, [activeStyleId, autoTts, bubbleMode, callModeRef, currentPersona?.name, enqueueTtsText, loadSessionsList, partyMode, partyPersonaIds, personaId, refreshState, replyToneMode, resumeCallAfterRound, sessionQuery, stopAudioPlayback, updateSessionMessages]);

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

    // Parse leading "@Target <prompt>" in-place mention dispatch (without switching away from primary partner)
    let dispatchEngine = nativeAssistant !== 'default' ? nativeAssistant : '';
    let dispatchPersonaOverride = '';
    let effectivePrompt = trimmed;
    const mentionHeader = !partyMode ? trimmed.match(/^@([^\s@]{1,32})\s+([\s\S]+)$/) : null;
    if (mentionHeader) {
      const token = mentionHeader[1].trim().toLowerCase();
      const bodyText = mentionHeader[2].trim();
      const matchedNative = readyNativeAssistants.find(
        (opt) =>
          opt.id.toLowerCase() === token ||
          opt.label.toLowerCase() === token ||
          opt.label.toLowerCase().startsWith(token),
      );
      if (matchedNative) {
        dispatchEngine = matchedNative.id;
        effectivePrompt = bodyText;
      } else {
        const matchedPartner = personas.find((p) => {
          const pname = (p.name || '').trim().toLowerCase();
          const pshort = pname.split('·')[0].trim();
          return p.id.toLowerCase() === token || pname === token || pshort === token;
        });
        if (matchedPartner) {
          const pref = (matchedPartner.preferredEngine || '').trim().toLowerCase();
          if (pref.startsWith('harness:')) {
            dispatchEngine = pref.slice('harness:'.length).trim();
            effectivePrompt = bodyText;
          } else {
            dispatchPersonaOverride = matchedPartner.id;
            effectivePrompt = bodyText;
          }
        }
      }
    }

    let sid = activeSessionId;
    if (!sid) {
      const bindProject = draftProjectId && draftProjectId !== 'default' ? draftProjectId : '';
      sid = await createNewSession(personaId, dispatchEngine || nativeAssistant, bindProject);
    }

    const userMsg: ChatMessage = {
      id: `u_${Date.now()}`,
      role: 'user',
      text: trimmed,
      images: imagesToSend.length ? imagesToSend : undefined,
      createdAt: Date.now(),
    };
    const nextHistory = [...messagesRef.current, userMsg];
    if (dispatchEngine) {
      const targetAgent = dispatchEngine;
      const controller = new AbortController();
      abortRef.current = controller;
      if (sid) {
        multiSessionStore.beginRun(sid, targetAgent, controller);
      } else {
        setSendingLocal(true);
      }
      setError('');
      updateSessionMessages(sid, nextHistory);
      let nativeCoalescer: ReturnType<typeof createStreamDeltaCoalescer> | null = null;
      let runFinalState: 'idle' | 'completed' | 'waiting_external' | 'error' = 'completed';
      let runErrMsg = '';
      try {
        const sessionThreads = sid ? multiSessionStore.getThreads(sid) : nativeThreads;
        const prevThread = sessionThreads[targetAgent] || nativeThreads[targetAgent] || '';
        const otherAgent = targetAgent === 'codex' ? 'dsh' : 'codex';
        const handoffFrom = !prevThread ? (sessionThreads[otherAgent] || nativeThreads[otherAgent] || '') : '';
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
            agent: targetAgent,
            question: effectivePrompt,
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
          updateSessionMessages(sid, (prev) => [
            ...prev,
            { id: assistantMsgId, role: 'assistant', text: '', createdAt: Date.now() },
          ]);
          nativeCoalescer = createStreamDeltaCoalescer((pending) => {
            streamedText += pending;
            const latest = streamedText;
            updateSessionMessages(sid, (prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, text: latest })));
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
              if (sid && (item.kind === 'approval_card' || item.kind === 'decision_card') && item.state === 'pending') {
                multiSessionStore.setWaitingApproval(sid, true);
              }
              if (sid === activeSessionIdRef.current) {
                setSessionReceipts((prev) => [item, ...prev.filter((x) => x.id !== item.id)]);
              }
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
          if (finalRes?.state === 'waiting_external') runFinalState = 'waiting_external';
          if (finalRes?.thread) {
            if (sid) multiSessionStore.setSessionMeta(sid, { threadAgent: targetAgent, threadId: finalRes.thread });
            if (sid === activeSessionIdRef.current) {
              setNativeThreads((prev) => ({ ...prev, [targetAgent]: finalRes.thread! }));
            }
          }
          if (finalRes?.receipt && sid === activeSessionIdRef.current) {
            setSessionReceipts((prev) => [finalRes.receipt!, ...prev.filter((x) => x.id !== finalRes.receipt!.id)]);
          }
          const finalText = finalRes?.reply || streamedText || `[${targetAgent.toUpperCase()} 状态：${finalRes?.state || 'completed'}]`;
          updateSessionMessages(sid, (prev) => updateTailMessage(prev, assistantMsgId, (m) => ({ ...m, text: finalText })));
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
          if (res?.state === 'waiting_external') runFinalState = 'waiting_external';
          if (res?.thread) {
            if (sid) multiSessionStore.setSessionMeta(sid, { threadAgent: targetAgent, threadId: res.thread });
            if (sid === activeSessionIdRef.current) {
              setNativeThreads((prev) => ({ ...prev, [targetAgent]: res.thread }));
            }
          }
          if (res?.receipt && sid === activeSessionIdRef.current) {
            setSessionReceipts((prev) => [res.receipt!, ...prev.filter((x) => x.id !== res.receipt!.id)]);
          }
          updateSessionMessages(sid, (prev) => [
            ...prev,
            {
              id: assistantMsgId,
              role: 'assistant',
              text: res?.reply || `[${targetAgent.toUpperCase()} 状态：${res?.state || 'unknown'}]`,
              createdAt: Date.now(),
            },
          ]);
        }
        void loadSessionsList(sessionQuery);
      } catch (err) {
        nativeCoalescer?.cancel();
        if ((err as { name?: string })?.name === 'AbortError') {
          runFinalState = 'idle';
        } else {
          runFinalState = 'error';
          runErrMsg = err instanceof Error ? err.message : '原生助手调用失败，已保留原草稿';
          if (opts?.restoreOnError && sid === activeSessionIdRef.current) {
            composerHostRef.current?.restoreDraftIfEmpty({ text: rawTrimmed, images: imagesToSend });
          }
          if (!sid || sid === activeSessionIdRef.current) {
            setError(runErrMsg);
          }
        }
      } finally {
        nativeCoalescer?.cancel();
        if (sid) {
          multiSessionStore.finishRun(sid, runFinalState, sid === activeSessionIdRef.current, runErrMsg);
        }
        if (abortRef.current === controller) abortRef.current = null;
        setSendingLocal(false);
      }
      return;
    }
    await streamRound(
      nextHistory,
      imagesToSend,
      sid,
      opts?.restoreOnError ? { text: rawTrimmed, images: imagesToSend } : undefined,
      dispatchPersonaOverride || undefined,
    );
  }, [activeProjectId, activeSessionId, createNewSession, draftProjectId, includeProjectRules, loadSessionsList, nativeAssistant, nativeThreads, partyMode, personaId, personas, readyNativeAssistants, sessionQuery, streamRound, toast, trackingScope, updateSessionMessages]);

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
    const curTitle = sessions.find((s) => s.id === activeSessionId)?.title?.trim() || '日常陪伴';
    const nextRec: SideChatBranchRecord = {
      id: msg.id,
      sessionId: activeSessionId,
      sessionTitle: curTitle,
      role: msg.role,
      anchorText: clean.slice(0, 80),
      updatedAt: Date.now(),
    };
    setSideChatBranches((prev) => {
      const next = [nextRec, ...prev.filter((b) => b.id !== msg.id)].slice(0, 12);
      try { window.sessionStorage.setItem('nisoo:sidechat-branches:v1', JSON.stringify(next)); } catch { /* ignore */ }
      return next;
    });
  }, [activeSessionId, sessions]);

  const handleResumeSideChat = useCallback(async (branch: SideChatBranchRecord) => {
    setWorkspaceTab('chat');
    if (branch.sessionId && branch.sessionId !== activeSessionId) {
      await openSession(branch.sessionId);
    }
    setSideChatAnchor({ id: branch.id, role: branch.role, text: branch.anchorText });
  }, [activeSessionId, openSession]);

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
  }, [activeSessionId, inspectorRefreshKey]);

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
      startDraftSession(nextPersonaId);
    }
    toast.notify({ title: `临时切换至 ${targetName}（仅当前会话 · 事实记忆共享）`, tone: 'info', duration: 2600 });
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [openSession, personaId, personas, sessions, startDraftSession]);

  const handlePromotePrimaryPersona = useCallback(async (targetId: string) => {
    const cleanId = (targetId || '').trim();
    if (!cleanId || cleanId === '__direct__') return;
    try {
      const res = await apiRequest<{ primaryPersonaId: string; primaryPersonaName: string }>(
        '/api/v1/companion/primary-persona',
        {
          method: 'PUT',
          body: JSON.stringify({ personaId: cleanId }),
        },
      );
      toast.notify({ title: `已将「${res.primaryPersonaName || cleanId}」设为长期默认主陪伴`, tone: 'success', duration: 2600 });
      void onRefresh?.();
    } catch (err) {
      toast.notify({ title: err instanceof Error ? err.message : '设为主陪伴失败', tone: 'danger', duration: 2600 });
    }
  }, [onRefresh, toast]);

  const handleStartDirectEngineSession = useCallback(async (agentId: string) => {
    const cleanAgent = (agentId || '').trim().toLowerCase();
    if (!cleanAgent) return;
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    // Draft-first: do not persist an empty session until the user actually sends a message
    startDraftSession(defaultPersonaId);
    setNativeAssistant(cleanAgent);
    const labelMap: Record<string, string> = { codex: 'Codex CLI', claude: 'Claude Code', muse: 'Meta Muse' };
    toast.notify({ title: `已开启 1 对 1 直连 · ${labelMap[cleanAgent] || cleanAgent}`, tone: 'info', duration: 2400 });
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [defaultPersonaId, startDraftSession, toast]);

  const handleStartProjectSession = useCallback((projectId: string) => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    setActiveProjectId(projectId);
    setDraftProjectId(projectId);
    setNativeAssistant('default');
    startDraftSession(defaultPersonaId);
    const projName = projects.find((p) => p.id === projectId)?.name || '项目';
    toast.notify({ title: `已在「${projName}」开启新并行会话`, tone: 'info', duration: 2200 });
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [defaultPersonaId, projects, startDraftSession, toast]);

  const handleCreateEphemeralSession = useCallback(async () => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    setNativeAssistant('default');
    setDraftProjectId('');
    const sid = await createNewSession(defaultPersonaId, 'default', '', {
      isEphemeral: true,
      title: '临时活',
    });
    if (sid) {
      toast.notify({ title: '已开临时活（不进项目、不写长期记忆）', tone: 'info', duration: 2200 });
    }
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [createNewSession, defaultPersonaId, toast]);

  const handlePromoteEphemeralSession = useCallback(async (sessId: string) => {
    const targetProj =
      (activeProjectId && activeProjectId !== 'default' ? activeProjectId : '') ||
      projects.find((p) => p.id && p.id !== 'default')?.id ||
      'default';
    const projName = projects.find((p) => p.id === targetProj)?.name || '默认项目';
    const updated = await promoteEphemeralSession(sessId, targetProj);
    if (updated) {
      toast.notify({ title: `已转入项目「${projName}」`, tone: 'success', duration: 2200 });
    }
  }, [activeProjectId, projects, promoteEphemeralSession, toast]);

  const handleOpenPartnerSession = useCallback(async (sessionId: string) => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    await openSession(sessionId);
  }, [openSession]);

  const handleStartParallelPartnerSession = useCallback(async (partner: { id: string; name: string; preferredEngine?: string }) => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    const pref = (partner.preferredEngine || '').trim().toLowerCase();
    const engId = pref.startsWith('harness:') ? pref.slice('harness:'.length).trim() : '';
    const bindProject = activeProjectId && activeProjectId !== 'default' ? activeProjectId : '';
    const sid = await createNewSession(partner.id, engId || 'default', bindProject, {
      engineId: engId,
      title: `${partner.name} · 并行活`,
    });
    if (sid) {
      setNativeAssistant(engId || 'default');
      toast.notify({ title: `已给 ${partner.name} 新开独立并行会话`, tone: 'info', duration: 2200 });
    }
    window.setTimeout(() => composerInputRef.current?.focus(), 60);
  }, [activeProjectId, createNewSession, toast]);

  const handleHandoffMessage = useCallback(async (
    msg: ChatMessage,
    target: { targetSessionId?: string; openNewSession?: boolean; title?: string },
  ) => {
    if (!activeSessionId) return;
    const delivered = await handoffSessionDeliverable(activeSessionId, {
      ...target,
      messageText: msg.text,
    });
    if (delivered) {
      toast.notify({
        title: `已交接到「${delivered.title || '目标会话'}」`,
        tone: 'success',
        duration: 2400,
      });
      if (target.openNewSession) {
        await openSession(delivered.id);
      }
    }
  }, [activeSessionId, handoffSessionDeliverable, openSession, toast]);

  const handleQuickCreateProject = useCallback(async (name: string) => {
    const clean = name.trim();
    if (!clean) return;
    try {
      const created = await apiRequest<WorkspaceProject>('/api/v1/projects/kickstart', {
        method: 'POST',
        body: JSON.stringify({ name: clean }),
      });
      setProjects((prev) => [created, ...prev.filter((p) => p.id !== created.id)]);
      setActiveProjectId(created.id);
      setDraftProjectId(created.id);
      setWorkspaceTab('chat');
      startDraftSession(defaultPersonaId);
      toast.notify({ title: `已创建项目空间「${created.name}」`, tone: 'success', duration: 2200 });
    } catch (err) {
      toast.notify({ title: err instanceof Error ? err.message : '创建项目失败', tone: 'danger', duration: 2400 });
    }
  }, [defaultPersonaId, startDraftSession, toast]);

  const handleInspectProjectDoc = useCallback((projectId: string, projectName: string, docPath: string) => {
    setActiveProjectId(projectId);
    setDraftProjectId(projectId);
    setWorkspaceTab('chat');
    composerHostRef.current?.setDraft(`基于项目「${projectName}」最新文档《${docPath}》，帮我梳理要点并给出定向优化建议（改完直接更新文档并留快照）：`);
    composerHostRef.current?.focus();
  }, []);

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

  const [sessionCheckpoints, setSessionCheckpoints] = useState<ChatCheckpointInfo[]>([]);
  const [rewindingMsgId, setRewindingMsgId] = useState('');

  useEffect(() => {
    const sid = (activeSessionId || '').trim();
    if (!sid || sid.startsWith('draft:') || partyMode) {
      setSessionCheckpoints([]);
      return;
    }
    const controller = new AbortController();
    void apiRequest<{ items?: ChatCheckpointInfo[] }>(
      `/api/v1/chat/sessions/${encodeURIComponent(sid)}/checkpoints`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) {
          setSessionCheckpoints(Array.isArray(res?.items) ? res.items : []);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) setSessionCheckpoints([]);
      });
    return () => controller.abort();
  }, [activeSessionId, messages.length, partyMode]);

  const checkpointsByMsgId = useMemo(() => {
    const map = new Map<string, ChatCheckpointInfo>();
    for (const item of sessionCheckpoints) {
      if (item?.messageId) map.set(item.messageId, item);
    }
    return map;
  }, [sessionCheckpoints]);

  const handleRewindToMessage = useCallback(
    async (msg: ChatMessage, restoreFiles: boolean) => {
      const sid = (activeSessionId || '').trim();
      if (!sid || sid.startsWith('draft:') || rewindingMsgId) return;
      setRewindingMsgId(msg.id);
      try {
        const res = await apiRequest<{
          ok?: boolean;
          deletedMessages?: number;
          filesRestored?: number;
          filesRemoved?: number;
          restoredPrompt?: string;
        }>(`/api/v1/chat/sessions/${encodeURIComponent(sid)}/rewind`, {
          method: 'POST',
          body: JSON.stringify({ messageId: msg.id, restoreFiles }),
        });
        await openSession(sid);
        if (res?.restoredPrompt) {
          setComposerDraft(res.restoredPrompt);
          composerHostRef.current?.focus({ start: res.restoredPrompt.length, end: res.restoredPrompt.length });
        }
        const fileNote = restoreFiles
          ? ` · 还原 ${res?.filesRestored || 0} 个文件，清理 ${res?.filesRemoved || 0} 个新增文件`
          : '';
        toast.notify({
          tone: 'success',
          title: `已回退此轮（清理 ${res?.deletedMessages || 0} 条后续消息${fileNote}）`,
          duration: 3200,
        });
      } catch (err) {
        toast.notify({
          tone: 'danger',
          title: err instanceof Error ? err.message : '回退失败',
          duration: 2800,
        });
      } finally {
        setRewindingMsgId('');
      }
    },
    [activeSessionId, openSession, rewindingMsgId, setComposerDraft, toast],
  );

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
      { id: 'wardrobe', trigger: '/skin', label: '打开 2.5D 外观', description: '切换 2.5D 形象、装扮、壁纸与家园布置', group: '外观' },
      { id: 'rename', trigger: '/name', label: '修改伴侣名称', description: '预填对话指令，直接输入新名字', group: '角色' },
      { id: 'avatar', trigger: '/avatar', label: '更改虚拟形象', description: '用一句话描述或调整当前伴侣形象', group: '角色' },
      { id: 'voice', trigger: '/voice', label: '更换语音音色', description: '快速切换声线或微调语音风格', group: '角色' },
      { id: 'new-chat', trigger: '/new', label: '开启新对话', description: '创建一个干净的主题对话会话', group: '工作区' },
      { id: 'goals', trigger: '/goals', label: '打开看板', description: '查看总览、工作看板、目标与提醒', group: '工作区' },
      { id: 'space', trigger: '/space', label: '打开项目', description: '查看资产、项目规则与记忆空间', group: '工作区' },
      { id: 'partners', trigger: '/partners', label: '打开伙伴', description: '管理长期伙伴、2.5D 形象与家园', group: '工作区' },
      { id: 'agents', trigger: '/agents', label: '打开代理', description: '管理本机 Harness、外部 Bot 与并行会话', group: '工作区' },
      { id: 'toolbox', trigger: '/guard', label: '打开护栏设置', description: '管理文件大脑、执行护栏与快捷流程', group: '工作区' },
      { id: 'reflect', trigger: '/reflect', label: '沉淀规则进大脑', description: '把本轮纠正、偏好或经验写入文件大脑并刷新索引', group: '大脑' },
      { id: 'meditate', trigger: '/meditate', label: '大脑体检与裁剪', description: '清理重复或空壳笔记、校验引用并检查技能', group: '大脑' },
      { id: 'ruminate', trigger: '/ruminate', label: '反刍历史挖偏好', description: '跨本机对话历史挖掘未记录的重复纠偏', group: '大脑' },
      { id: 'memories', trigger: '/memory', label: '查看长期记忆', description: '查阅和编辑伴侣记忆与关系图谱', group: '工作区' },
      { id: 'settings', trigger: '/settings', label: '打开整页设置', description: '进入路由池、模型供应商、跨端同步与渠道接入', group: '系统' },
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
          setMaterialsHubTab('continuity');
          setWorkspaceTab('space');
          break;
        case 'partners':
          setWorkspaceTab('partners');
          break;
        case 'agents':
          setWorkspaceTab('agents');
          break;
        case 'toolbox':
        case 'reflect':
        case 'meditate':
        case 'ruminate':
          setSettingsTab('toolbox');
          setPrefsOpen(true);
          break;
        case 'memories':
          setMemoryDrawerOpen(true);
          break;
        case 'settings':
          setSettingsTab('general');
          setPrefsOpen(true);
          break;
      }
    },
    [createNewSession, handleQuickFillPrompt, personas.length, regenerateLast, toggleCallMode],
  );

  const commandEntries = useMemo<ChatCommandEntry[]>(
    () =>
      buildWorkspaceCommandEntries({
        autoTts,
        callMode,
        desktopMode,
        isDark,
        personaId,
        personas,
        sidebarOpen,
      }),
    [autoTts, callMode, desktopMode, isDark, personaId, personas, sidebarOpen],
  );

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
          setMaterialsHubTab('continuity');
          switchWorkspaceTab('space');
          break;
        case 'tab-partners':
          setSidebarOpen(false);
          switchWorkspaceTab('partners');
          break;
        case 'tab-agents':
          setSidebarOpen(false);
          switchWorkspaceTab('agents');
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
          window.dispatchEvent(new CustomEvent('nisoo:export-md-shortcut'));
          break;
        case 'pet':
          void handleTogglePet();
          break;
        case 'prefs':
          setSettingsTab('general');
          setPrefsOpen(true);
          break;
      }
    },
    [
      applyBundle,
      createNewSession,
      handleQuickSwitchPersona,
      handleTogglePet,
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
    window.addEventListener('nisoo:export-md-shortcut', onExport);
    return () => window.removeEventListener('nisoo:export-md-shortcut', onExport);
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
  const isExternalBotPersona = currentPersona?.sourceKind === 'native_bot';
  const resolvedAvatarImageUrl =
    visualCard.primaryImageUrl ||
    (!visualCard.liveMediaIsVideo && visualCard.liveMediaUrl) ||
    currentPersona?.avatarDataUri ||
    (!isExternalBotPersona && (isDefaultCompanion || !resolvedAvatarVideoUrl) ? DEFAULT_COMPANION_POSTER_URL : '');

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

  const [materialsHubTab, setMaterialsHubTab] = useState<MaterialsHubTab>('continuity');
  const [openPartnersInvite, setOpenPartnersInvite] = useState(false);
  const [inviteChatModalOpen, setInviteChatModalOpen] = useState(false);
  const [focusedPartnerId, setFocusedPartnerId] = useState('');
  const [activeProjectDoc, setActiveProjectDoc] = useState<ProjectDocTarget | null>(null);

  useEffect(() => {
    let cancelled = false;
    void apiRequest<{
      items?: Array<{ id: string; kind: string; refId: string; label: string; enabled: boolean; ready: boolean }>;
    }>('/api/v1/token-pool')
      .then((snap) => {
        if (cancelled) return;
        const next = (snap.items || [])
          .filter(
            (it) =>
              it.enabled &&
              it.ready &&
              (it.kind === 'subscription_cli' || it.kind === 'native_bot') &&
              it.refId &&
              it.refId.toLowerCase() !== 'magpie',
          )
          .map((it) => ({
            id: it.refId,
            label: it.label || it.refId,
            hint: it.kind === 'native_bot' ? '原生 Bot · 已就绪' : '本机订阅 CLI · 已就绪',
          }));
        setReadyNativeAssistants(next);
      })
      .catch(() => {
        // Keep empty list when token pool unavailable
      });
    return () => {
      cancelled = true;
    };
  }, [prefsOpen]);

  const headerWorkspaceTitle =
    workspaceTab === 'homestead'
      ? '常驻伙伴的小屋'
      : workspaceTab === 'partners'
        ? '角色 · 2.5D · 家园'
        : workspaceTab === 'agents'
          ? '并行会话 · 本地治理'
          : workspaceTab === 'goals'
            ? '总览 · 看板 · 目标'
            : workspaceTab === 'space'
              ? '资产 · 规则 · 记忆'
              : workspaceTab === 'presence'
                ? '2.5D 形象'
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
  const handleSelectSpaceTab = useCallback(() => {
    setMaterialsHubTab('continuity');
    switchWorkspaceTab('space');
  }, [switchWorkspaceTab]);
  const handleSelectGoalsTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('goals');
  }, [switchWorkspaceTab]);
  const handleSelectPartnersTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('partners');
  }, [switchWorkspaceTab]);
  const handleSelectAgentsTab = useCallback(() => {
    setSidebarOpen(false);
    switchWorkspaceTab('agents');
  }, [switchWorkspaceTab]);
  const handleOpenInvitePartner = useCallback(() => {
    setInviteChatModalOpen(true);
  }, []);
  const handleQuickAddAgentSeat = useCallback(() => {
    setSidebarOpen(false);
    setOpenPartnersInvite(true);
    switchWorkspaceTab('agents');
  }, [switchWorkspaceTab]);

  const handleOpenProjectDoc = useCallback((projectId: string, docPath: string, projectName?: string) => {
    setActiveProjectDoc({ projectId: projectId || 'default', path: docPath, projectName });
  }, []);

  const handleSaveMessageToProjectDoc = useCallback(
    async (msg: ChatMessage, docPath: string) => {
      const projId = activeProjectId || 'default';
      const projName = projects.find((p) => p.id === projId)?.name || '默认项目';
      await apiRequest(`/api/v1/projects/${encodeURIComponent(projId)}/docs`, {
        method: 'PUT',
        body: JSON.stringify({ path: docPath, content: msg.text }),
      });
      setActiveProjectDoc({
        projectId: projId,
        projectName: projName,
        path: docPath,
        initialContent: msg.text,
      });
      toast.notify({
        title: '已沉淀到项目文档',
        description: `${docPath} 已保存并生成版本快照`,
        tone: 'success',
        duration: 2800,
      });
    },
    [activeProjectId, projects, toast],
  );

  const handleCreateNewSessionAndChat = useCallback(() => {
    setSidebarOpen(false);
    setWorkspaceTab('chat');
    setNativeAssistant('default');
    setDraftProjectId('');
    startDraftSession(personaId && personaId !== '__direct__' ? personaId : defaultPersonaId);
  }, [defaultPersonaId, personaId, startDraftSession]);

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
            onOpenSetup: () => handleOpenSettingsTab('models'),
            onDismiss: () => setSetupBannerDismissed(true),
          }
        : null,
    [handleOpenSettingsTab, needsSetupBanner],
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
    scrollMessagesToBottom('smooth');
  }, [scrollMessagesToBottom]);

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
  const handleRedrawAttachment = useCallback(
    async (att: ChatAttachment, _msg: ChatMessage, tweak: string) => {
      try {
        const res = await apiRequest<{
          url?: string;
          name?: string;
          mimeType?: string;
          prompt?: string;
        }>('/api/v1/companion/visual/redraw', {
          method: 'POST',
          body: JSON.stringify({
            sessionId: activeSessionId,
            personaId,
            prompt: att.prompt || '',
            tweak,
          }),
        });
        const redrawnUrl = typeof res?.url === 'string' ? res.url : '';
        if (redrawnUrl) {
          const redrawnAtt: ChatAttachment = {
            kind: 'image',
            name: res.name || 'redraw.png',
            url: redrawnUrl,
            mimeType: res.mimeType || 'image/png',
            prompt: res.prompt || att.prompt,
          };
          setMessages((prev) => [
            ...prev,
            {
              id: `redraw_${Date.now()}`,
              role: 'assistant',
              text: tweak ? `已按「${tweak}」微调重绘好啦～` : '已为你重新绘制好一张～',
              mood: '微调重绘',
              images: [redrawnUrl],
              attachments: [redrawnAtt],
              createdAt: Date.now(),
            },
          ]);
          setInspectorRefreshKey((k) => k + 1);
          toast.notify({ title: '微调重绘完成', tone: 'success', duration: 2200 });
        }
      } catch (cause) {
        toast.notify({
          title: '微调重绘失败',
          description: cause instanceof Error ? cause.message : '请稍后再试',
          tone: 'danger',
        });
      }
    },
    [activeSessionId, personaId, setMessages, toast],
  );
  const handleSaveLookbookAttachment = useCallback(
    async (att: ChatAttachment, msg: ChatMessage) => {
      const imageUrl = (att.url || '').trim();
      if (!imageUrl) return;
      try {
        await apiRequest('/api/v1/companion/lookbook', {
          method: 'POST',
          body: JSON.stringify({
            personaId,
            sessionId: activeSessionId,
            title: att.avatarLabel || att.name || '精选穿搭',
            category: '日常',
            outfitSummary: (att.prompt || '').slice(0, 120),
            imageUrl,
            prompt: att.prompt || '',
            isCurrentWearing: true,
            sourceMessageId: msg.id,
          }),
        });
        setInspectorRefreshKey((k) => k + 1);
        toast.notify({
          title: '已收录至角色穿搭图鉴',
          description: '已同步设为当前穿着状态，可在创意工坊「穿搭图鉴」查看',
          tone: 'success',
          duration: 3000,
        });
      } catch (cause) {
        toast.notify({
          title: '收录穿搭失败',
          description: cause instanceof Error ? cause.message : '请稍后再试',
          tone: 'danger',
        });
      }
    },
    [activeSessionId, personaId, toast],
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
  const handleStartPartyMode = useCallback(async () => {
    if (sending) { setError('请等待当前回复结束再开启多人小群。'); return; }
    if (!activeSessionId && !await createNewSession(personaId)) {
      setError('创建会话失败，请重试。'); return;
    }
    setPartyMode(true);
    setWorkspaceTab('chat');
  }, [sending, activeSessionId, createNewSession, personaId]);
  const handleExitPartyMode = useCallback(() => {
    if (sending) return;
    setPartyMode(false);
  }, [sending]);
  const floatingTurnAnchors = useMemo<FloatingTurnAnchor[]>(() => {
    const list: FloatingTurnAnchor[] = [];
    let turnNo = 0;
    for (const m of filteredMessages) {
      if (m.role === 'user') {
        turnNo += 1;
        const snippet = (m.text || '').replace(/\s+/g, ' ').trim().slice(0, 18);
        list.push({ id: m.id, label: `第 ${turnNo} 轮：${snippet || '图片消息'}` });
      }
    }
    const pendingCard = sessionReceipts.find((r) => r.kind === 'approval_card' && r.state === 'pending');
    if (pendingApproval) {
      list.push({ id: '__pending_approval__', label: `待确认：${pendingApproval.title}`, isPending: true });
    } else if (pendingCard) {
      const t = String(pendingCard.payload?.target || '待确认动作');
      list.push({ id: '__pending_approval__', label: `待确认：${t}`, isPending: true });
    }
    return list;
  }, [filteredMessages, pendingApproval, sessionReceipts]);
  const handleJumpFloatingAnchor = useCallback((anchorId: string) => {
    const targetEl =
      anchorId === '__pending_approval__'
        ? document.querySelector<HTMLElement>('.nisoo-inline-approval-card')
        : document.querySelector<HTMLElement>(`[data-msg-id="${CSS.escape(anchorId)}"]`);
    if (!targetEl) return;
    targetEl.scrollIntoView({ behavior: 'smooth', block: 'center' });
    targetEl.classList.remove('nisoo-msg-flash');
    void targetEl.offsetWidth;
    targetEl.classList.add('nisoo-msg-flash');
    window.setTimeout(() => targetEl.classList.remove('nisoo-msg-flash'), 1200);
  }, []);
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

  const foregroundPersonas = useMemo(() => {
    // Empty foreground is a real state (clean baseline, no companion yet);
    // do not stuff an archived built-in back in.
    return personas.filter((p) => p.foregroundActive !== false && p.lifecycleTier !== 'archived');
  }, [personas]);

  const homesteadResidents = useMemo(() => {
    const residents = personas.filter(
      (p) =>
        p.homesteadResident === true ||
        (p.homesteadResident !== false && p.lifecycleTier !== 'session' && p.lifecycleTier !== 'archived' && p.foregroundActive !== false),
    );
    return residents;
  }, [personas]);

  const partyCandidates = foregroundPersonas.map((p) => ({ id: p.id, name: p.name || p.id }));

  const classifyPersonaKind = useCallback(
    (p: Persona): 'role' | 'agent' | 'bot' => {
      if (p.entityKind === 'role' || p.entityKind === 'agent' || p.entityKind === 'bot') {
        return p.entityKind;
      }
      if (p.id === defaultPersonaId || p.lifecycleTier === 'primary') return 'role';
      if (p.sourceKind === 'subscription') return 'agent';
      if (p.sourceKind === 'native_bot' || p.sourceFormat === 'partner_bring_in') return 'bot';
      return 'role';
    },
    [defaultPersonaId],
  );

  const railPinnedSeats = useMemo<RailSeatItem[]>(() => {
    const out: RailSeatItem[] = [];
    const primary = personas.find((p) => p.id === defaultPersonaId) || foregroundPersonas[0];
    if (primary && classifyPersonaKind(primary) === 'role') {
      const firstChar = Array.from((primary.name || primary.id).trim())[0] || '角';
      out.push({
        id: primary.id,
        name: primary.name || primary.id,
        entityKind: 'role',
        avatarUrl: primary.avatarDataUri || (primary.id === personaId ? resolvedAvatarImageUrl : undefined),
        shortLabel: firstChar,
        active: workspaceTab === 'chat' && personaId === primary.id,
        running: sessions.some((s) => s.personaId === primary.id && multiSessionStatuses[s.id]?.status === 'streaming'),
      });
    }
    const tools = foregroundPersonas.filter((p) => classifyPersonaKind(p) !== 'role');
    for (const t of tools) {
      if (out.length >= 5) break;
      const kind = classifyPersonaKind(t);
      const hay = `${t.name || ''} ${t.preferredEngine || ''}`.toLowerCase();
      const harnessId = (t.preferredEngine || '').toLowerCase().startsWith('harness:')
        ? (t.preferredEngine || '').slice('harness:'.length).trim().toLowerCase()
        : '';
      const tone = hay.includes('codex')
        ? 'codex'
        : hay.includes('claude')
          ? 'claude'
          : hay.includes('muse')
            ? 'muse'
            : hay.includes('grok')
              ? 'grok'
              : '';
      const shortLabel =
        tone === 'codex'
          ? 'Cx'
          : tone === 'claude'
            ? 'Cl'
            : tone === 'muse'
              ? 'Ms'
              : tone === 'grok'
                ? 'Gk'
                : Array.from((t.name || t.id).trim()).slice(0, 2).join('').toUpperCase();
      const matched = sessions.filter(
        (s) =>
          s.personaId === t.id ||
          (harnessId && (s.engineId || '').toLowerCase() === harnessId),
      );
      const isRunning = matched.some((s) => multiSessionStatuses[s.id]?.status === 'streaming');
      out.push({
        id: t.id,
        name: t.name || t.id,
        entityKind: kind,
        shortLabel,
        tone,
        active:
          kind === 'bot'
            ? workspaceTab === 'chat' && personaId === t.id
            : workspaceTab === 'agents' && focusedPartnerId === t.id,
        running: isRunning,
        threadCount: matched.length,
      });
    }
    return out;
  }, [classifyPersonaKind, defaultPersonaId, focusedPartnerId, foregroundPersonas, multiSessionStatuses, personaId, personas, resolvedAvatarImageUrl, sessions, workspaceTab]);

  const handleSelectRailSeat = useCallback(
    (seat: RailSeatItem) => {
      setSidebarOpen(false);
      if (seat.entityKind === 'role' || seat.entityKind === 'bot') {
        setWorkspaceTab('chat');
        if (seat.id !== personaId) {
          void handleQuickSwitchPersona(seat.id);
        }
        return;
      }
      setFocusedPartnerId(seat.id);
      setOpenPartnersInvite(false);
      switchWorkspaceTab('agents');
    },
    [handleQuickSwitchPersona, personaId, switchWorkspaceTab],
  );

  const composerMentionOptions = useMemo<ComposerMentionOption[]>(() => {
    const seenLabels = new Set<string>();
    const personaOpts: ComposerMentionOption[] = foregroundPersonas.map((p) => {
      const shortName = (p.name || p.id).split('·')[0].trim() || p.id;
      seenLabels.add(shortName.toLowerCase());
      const entity = classifyPersonaKind(p);
      return {
        id: `p:${p.id}`,
        label: shortName,
        hint:
          p.id === personaId
            ? '当前主控'
            : entity === 'agent'
              ? '执行 Agent · 本轮直派'
              : entity === 'bot'
                ? '外部 BOT · 本轮点名'
                : '本轮协作',
        kind: entity === 'agent' ? 'agent' : entity === 'bot' ? 'bot' : 'persona',
        insertText: `@${shortName} `,
        avatar: {
          partnerId: p.id,
          platform: p.preferredEngine || p.sourceKind || entity,
          avatarDataUri: p.avatarDataUri || undefined,
          presence: partnerPresenceState({ lifecycleTier: p.lifecycleTier }),
        },
      };
    });
    const engineOpts: ComposerMentionOption[] = readyNativeAssistants
      .filter((eng) => !seenLabels.has(eng.id.toLowerCase()) && !seenLabels.has(eng.label.toLowerCase()))
      .map((eng) => ({
        id: `eng:${eng.id}`,
        label: eng.label,
        hint: eng.id === 'muse' ? '外部 BOT · 本轮直派' : '执行 Agent · 本轮直派',
        kind: (eng.id === 'muse' ? 'bot' : 'agent') as 'bot' | 'agent',
        insertText: `@${eng.id} `,
        avatar: { partnerId: eng.id, platform: eng.id, presence: 'online' as const },
      }));
    const extraActions: ComposerMentionOption[] = [
      {
        id: 'ctx:memory',
        label: '长期记忆',
        hint: '结合记住的习惯与偏好回复',
        kind: 'memory',
        insertText: '（结合长期记忆里记住我的习惯与偏好）',
      },
      {
        id: 'ctx:remember',
        label: '帮我记下来',
        hint: '把接下来这句话直接记入长期记忆',
        kind: 'action',
        insertText: '帮我记住：',
      },
    ];
    if (foregroundPersonas.length > 1 || partyMode) {
      extraActions.push({
        id: 'ctx:party',
        label: partyMode ? '退出多伙伴群聊' : '拉多伙伴小群聊',
        hint: '多位伙伴同台协作',
        kind: 'action',
        insertText: '',
        onSelect: handleTogglePartyMode,
      });
    }
    return [...personaOpts, ...engineOpts, ...extraActions];
  }, [classifyPersonaKind, foregroundPersonas, handleTogglePartyMode, partyMode, personaId, readyNativeAssistants]);

  const handoffTargets = useMemo(
    () =>
      sessions
        .filter((s) => s.id !== activeSessionId && (s.messageCount > 0 || Boolean(s.engineId) || s.isEphemeral || (s.title && s.title !== '新对话')))
        .slice(0, 6)
        .map((s) => ({
          id: s.id,
          title: s.title || (s.isEphemeral ? '临时活' : '会话'),
          engineId: s.engineId,
        })),
    [activeSessionId, sessions],
  );

  const hasPriorSessions = useMemo(
    () => sessions.some((s) => s.messageCount > 0),
    [sessions],
  );

  if (petMode) {
    return (
      <UiTheme theme={designTheme}>
        <PetModeOverlayHost
          personaId={personaId}
          personaName={currentPersona?.name || '伙伴'}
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

  const totalPendingBoardCount =
    (pendingApproval ? 1 : 0) +
    Math.max(
      pendingApprovalCount,
      sessionReceipts.filter((r) => r.state === 'pending' || r.state === 'waiting_human').length,
    );
  const runningSessionCount = Object.values(multiSessionStatuses).filter((s) => s.status === 'streaming').length;
  const activeSessionTitle =
    workspaceTab === 'goals'
      ? '看板'
      : workspaceTab === 'partners'
        ? '伙伴'
        : workspaceTab === 'agents'
          ? '代理'
          : workspaceTab === 'space'
            ? '项目'
          : workspaceTab === 'presence'
            ? `${currentPersona?.name || DEFAULT_COMPANION_NAME} · 沉浸陪伴`
            : sessions.find((s) => s.id === activeSessionId)?.title?.trim() || '日常陪伴';
  const activeCompanionName =
    personaId === '__direct__' ? '助手' : (currentPersona?.name || DEFAULT_COMPANION_NAME);

  return (
    <UiTheme
      theme={designTheme}
      className={`nisoo-agent-studio nisoo-studio${dragActive ? ' is-drag-active' : ''}${miniMode ? ' is-mini-mode' : ''}${customWallpaperUrl ? ' has-custom-wallpaper' : ''}`}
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
          className="nisoo-studio-wallpaper"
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
            className="nisoo-studio-backdrop"
          />
        );
      })()}

      <a className="nisoo-skip-link" href="#nisoo-main-composer">跳至对话输入</a>
      <div className="nisoo-shell">
        {/* 1. 最左 46px 深炭黑常驻图标轨 */}
        {!isMobileViewport && !miniMode ? (
          <NisooDarkRail
            workspaceTab={workspaceTab}
            sessionsOpen={desktopSidebarExpanded && (workspaceTab === 'chat' || workspaceTab === 'presence')}
            boardOpen={inspectorOpen}
            pendingCount={totalPendingBoardCount}
            runningCount={runningSessionCount}
            desktopMode={desktopMode}
            pinnedSeats={railPinnedSeats}
            onSelectChat={handleRailSelectChat}
            onSelectSpace={handleSelectSpaceTab}
            onSelectPartners={handleSelectPartnersTab}
            onSelectAgents={handleSelectAgentsTab}
            onSelectGoals={handleSelectGoalsTab}
            onSelectRailSeat={handleSelectRailSeat}
            onQuickAddSeat={handleQuickAddAgentSeat}
            onOpenSearch={() => setCommandOpen(true)}
            onToggleSessions={() => {
              if (workspaceTab !== 'chat' && workspaceTab !== 'presence') {
                handleExpandDesktopSidebar();
                setWorkspaceTab('chat');
                return;
              }
              if (desktopSidebarExpanded) handleCollapseDesktopSidebar();
              else handleExpandDesktopSidebar();
            }}
            onOpenSettings={handleOpenGeneralSettings}
          />
        ) : null}

        {/* 2. 左侧统一会话列（仅在聊天/沉浸视图展示；切资料/事务自动让出全宽画布） */}
        {!isMobileViewport && !miniMode && desktopSidebarExpanded && (workspaceTab === 'chat' || workspaceTab === 'presence') ? (
          <>
            <NisooUnifiedSidebar
              shellMode={shellMode}
              onChangeShellMode={handleChangeShellMode}
              workspaceTab={workspaceTab}
              searchOpen={searchOpen}
              pendingApprovalCount={totalPendingBoardCount}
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
              activePersonaName={activeCompanionName}
              activePersonaAvatarUrl={resolvedAvatarImageUrl}
              nativeAssistant={nativeAssistant}
              nativeAssistantOptions={readyNativeAssistants}
              refreshKey={inspectorRefreshKey}
              includeProjectRules={includeProjectRules}
              workAutonomyMode={workAutonomyMode}
              onChangeWorkAutonomyMode={handleChangeWorkAutonomyMode}
              partyMode={partyMode}
              partyPersonaIds={partyPersonaIds}
              partyCandidates={partyCandidates}
              sideChatBranches={sideChatBranches}
              activeSideChatId={sideChatAnchor?.id || ''}
              widthPx={leftSidebarWidth}
              onCollapse={handleCollapseDesktopSidebar}
              onSelectChat={handleRailSelectChat}
              onSelectGoals={handleSelectGoalsTab}
              onSelectSpace={handleSelectSpaceTab}
              onToggleSearch={handleRailToggleSearch}
              onCreateNewSession={handleCreateNewSessionAndChat}
              onCreateEphemeralSession={handleCreateEphemeralSession}
              onPromoteEphemeralSession={handlePromoteEphemeralSession}
              onQueryChange={setSessionQuery}
              onOpenSession={openSession}
              onOpenBoard={() => {
                setRightBoardView('board');
                if (isCompactInspectorViewport) setMobileSheetOpen(true);
                else setInspectorOpen(true);
              }}
              onTogglePin={toggleSessionPin}
              onRenameSession={renameSessionItem}
              onDeleteSession={deleteSessionItem}
              onSelectProject={setActiveProjectId}
              onStartProjectSession={handleStartProjectSession}
              onInspectProjectDoc={handleInspectProjectDoc}
              onQuickCreateProject={handleQuickCreateProject}
              onFocusProjectPrompt={handleFocusProjectPrompt}
              onSwitchPersona={handleQuickSwitchPersona}
              onOpenRoleGallery={handleOpenRoleLibrary}
              onTogglePartyMode={() => void handleTogglePartyMode()}
              onTogglePartyPersona={togglePartyPersona}
              onStartPartyMode={handleStartPartyMode}
              onExitPartyMode={handleExitPartyMode}
              onInsertPartyMention={insertPartyMention}
              onResumeSideChat={(b) => void handleResumeSideChat(b)}
              onOpenMemories={handleOpenMemories}
              onStartDirectEngine={(agentId) => void handleStartDirectEngineSession(agentId)}
              onChangeNativeAssistant={handleChangeNativeAssistant}
              onToggleIncludeProjectRules={setIncludeProjectRules}
              onOpenToolsSettings={handleOpenToolsSettings}
              onTogglePetMode={desktopMode ? handleTogglePetSafe : undefined}
              onOpenSettings={handleOpenGeneralSettings}
            />
            <UiPaneResizer
              side="left"
              width={leftSidebarWidth}
              minWidth={200}
              maxWidth={420}
              defaultWidth={248}
              label="左右拖拽调整左侧栏宽度"
              onWidthChange={setLeftSidebarWidth}
              onResizeEnd={(w) => {
                try { window.localStorage.setItem('nisoo:left-width:v1', String(w)); } catch { /* ignore */ }
              }}
            />
          </>
        ) : null}

        {/* 3. 中央高留白统一聊天与派活工作区 */}
        <div className="nisoo-center-pane">
          {workspaceTab === 'homestead' ? (desktopMode && (
            <header
              className="homestead-window-bar is-desktop-drag"
              onDoubleClick={(event) => {
                if (!(event.target as HTMLElement).closest('button')) void toggleMaximiseDesktopWindow();
              }}
              onContextMenu={(event) => {
                if ((event.target as HTMLElement).closest('button,select,input,a')) return;
                event.preventDefault();
                void showDesktopWindowSystemMenu();
              }}
            >
              <DesktopWindowControls compact={miniMode} hideMaximise={miniMode} />
            </header>
          )) : (
          <ChatWorkspaceHeader
            desktopMode={desktopMode}
            hideWindowControls={Boolean(
              !isCompactInspectorViewport &&
              !miniMode &&
              (workspaceTab === 'chat' || workspaceTab === 'presence') &&
              inspectorOpen,
            )}
            miniMode={miniMode}
            isMobileViewport={isMobileViewport}
            sidebarOpen={sidebarOpen}
            setSidebarOpen={setSidebarOpen}
            workspaceTab={workspaceTab}
            activeProjectId={activeProjectId}
            activeProjectName={activeProjectName}
            activeCompanionName={activeCompanionName}
            activeSessionTitle={activeSessionTitle}
            headerWorkspaceTitle={headerWorkspaceTitle}
            nativeAssistant={nativeAssistant}
            partyMode={partyMode}
            partyPersonaIds={partyPersonaIds}
            personaId={personaId}
            defaultPersonaId={defaultPersonaId}
            composerSetupHint={composerSetupHint}
            activeTurnMode={activeTurnMode}
            callMode={callMode}
            inspectorOpen={inspectorOpen}
            resolvedAvatarImageUrl={resolvedAvatarImageUrl}
            totalPendingBoardCount={totalPendingBoardCount}
            handleToggleMini={handleToggleMini}
            handleChangeNativeAssistant={handleChangeNativeAssistant}
            handlePromotePrimaryPersona={handlePromotePrimaryPersona}
            handleToggleTurnMode={handleToggleTurnMode}
            toggleCallMode={toggleCallMode}
            handleOpenInvitePartner={handleOpenInvitePartner}
            onOpenCompanionInspector={() => {
              setRightBoardView('persona');
              setInspectorTab('identity');
            }}
            onOpenMobileSheet={() => setMobileSheetOpen(true)}
          />
          )}

          {((isMobileViewport && partyMode) || searchOpen || upstreamNotice) && (workspaceTab === 'chat' || workspaceTab === 'presence') ? (
            <div className="nisoo-subbars">
              {isMobileViewport && partyMode ? (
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
                <div className="nisoo-upstream-slim-bar" role="status">
                  <div className="nisoo-upstream-slim-copy" title={`${upstreamNotice.title}：${upstreamNotice.text}`}>
                    <i className="nisoo-dot is-amber" aria-hidden="true" />
                    <strong>{upstreamNotice.title}</strong>
                    <span>{upstreamNotice.text}</span>
                  </div>
                  <button type="button" className="nisoo-upstream-slim-btn" onClick={dismissUpstreamNotice}>
                    知道了
                  </button>
                </div>
              ) : null}


            </div>
          ) : null}

          <div className="nisoo-studio-main">
            {workspaceTab === 'homestead' ? (
              <section key="homestead" className="nisoo-homestead-view nisoo-view-enter" aria-label="角色家园与创意工坊" style={{ height: '100%', minHeight: 0 }}>
                <Suspense fallback={<div className="nisoo-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <HomesteadView
                    key={homeRevision}
                    initialItem={placement?.persona === personaId ? placement.item : ''}
                    onOpenWorkshop={handleOpenHomeWorkshop}
                    personaId={personaId}
                    personas={homesteadResidents}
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
              <section key="presence" className="nisoo-presence-view nisoo-view-enter" aria-label="在场陪伴舞台">
                <div className="nisoo-presence-stage-area">
                  <Suspense fallback={<div className="nisoo-stage-loading-skeleton"><UiSkeleton lines={4} /></div>}>
                    <PresenceCharacterStage
                      personaId={personaId}
                      personaName={currentPersona?.name || '伙伴'}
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
                      expressionItems={expressionItems}
                      activeEmotion={activeEmotion}
                      dayCycle={resolveDayCycle(companionState.timeOfDay)}
                      draggableResizable
                      roamEnabled
                      defaultSize={276}
                      persistKey="nisoo:avatar-stage-box:v1"
                      onDropFiles={handleFileChange}
                    />
                  </Suspense>

                  <div className="nisoo-presence-hud">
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
                        className="nisoo-approval-card nisoo-card-breath is-breath-attention"
                      />
                    ) : sending && lastAssistant?.statusText ? (
                      <UiToolActivity
                        title={lastAssistant.statusText}
                        status="running"
                        description="正在处理你的请求，结果会实时呈现。"
                        className="nisoo-card-breath is-breath-working"
                        onCancel={stopGeneration}
                      />
                    ) : lastAssistant && lastAssistant.text ? (
                      <div className="nisoo-live-subtitle nisoo-card-breath is-breath-live">
                        <div className="nisoo-live-subtitle-head">
                          <strong>{currentPersona?.name || '伙伴'}</strong>
                          <div className="nisoo-live-subtitle-ops">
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
                      <div className="nisoo-presence-greeting">
                        <h2>{activeCompanionName}已就位，随时陪聊或替你处理本机任务</h2>
                        <p>可点右侧形象卡切换 2.5D 形象，或直接把图片、代码拖给我。</p>
                      </div>
                    )}
                  </div>
                </div>

                <div className="nisoo-presence-composer-dock">
                  <ChatComposerHost
                    ref={composerHostRef}
                    draftStorageKey={draftStorageKey}
                    trackingScope={trackingScope}
                    personaName={activeCompanionName}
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
                className={`nisoo-chat-view nisoo-view-enter${sideChatAnchor ? ' has-sidechat' : ''}${chatDragOver ? ' is-dragover' : ''}`}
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
                  <div className="nisoo-chat-dropzone-overlay" aria-live="polite">
                    <div className="nisoo-chat-dropzone-card">
                      <Upload size={26} strokeWidth={1.8} />
                      <strong>松手即可发给{currentPersona?.name || DEFAULT_COMPANION_NAME}</strong>
                      <span>支持图片、代码或文本文件，自动挂入输入栏</span>
                    </div>
                  </div>
                ) : null}
                <div className={`nisoo-chat-stage-wrap${!floatingCardCollapsed && !inspectorOpen && messages.length === 0 && sessionReceipts.length > 0 ? ' has-floating-companion' : ''}`}>
                  {!inspectorOpen && messages.length > 0 && !partyMode && !callMode && !miniMode && nativeAssistant === 'default' && (!isExternalBotPersona || Boolean(resolvedAvatarImageUrl)) ? (
                    <ChatPresenceDock
                      personaId={personaId}
                      personaName={activeCompanionName}
                      moodLabel={companionState.moodLabel || livePresence.label}
                      moodCode={livePresence.state}
                      isSpeaking={Boolean(speakingMsgId)}
                      isListening={listening || recordingAudio}
                      statusText={sending ? '正在处理中…' : undefined}
                      sending={sending}
                      hasPendingApproval={totalPendingBoardCount > 0}
                      fallbackVideoUrl={resolvedAvatarVideoUrl}
                      fallbackImageUrl={resolvedAvatarImageUrl}
                      compactViewport={isMobileViewport}
                      bubble={(() => {
                        if (sending) {
                          return { key: 'live-sending', text: '正在安排后台推进，完成后马上向你汇报。', sticky: true } satisfies PresenceBubble;
                        }
                        const bubbleId = latestBubble?.text ? `${latestBubble.title || ''}:${latestBubble.text}` : '';
                        if (bubbleId && bubbleId !== presenceBubbleDismissedKey) {
                          return { key: bubbleId, title: latestBubble?.title, text: latestBubble?.text || '' } satisfies PresenceBubble;
                        }
                        return null;
                      })()}
                      onBubbleDismiss={() => {
                        if (latestBubble?.text) {
                          setPresenceBubbleDismissedKey(`${latestBubble.title || ''}:${latestBubble.text}`);
                        }
                      }}
                    />
                  ) : !inspectorOpen && messages.length === 0 && (partyMode || callMode || miniMode) ? (
                    <FloatingCompanionCard
                      collapsed={floatingCardCollapsed}
                      onToggleCollapsed={() => setFloatingCardCollapsed((v) => !v)}
                      personaName={activeCompanionName}
                      imageUrl={resolvedAvatarImageUrl}
                      videoUrl={resolvedAvatarVideoUrl}
                      states={visualCard.pack?.states}
                      hasLive2D={visualCard.hasLive2D}
                      live2dInfo={visualCard.pack?.live2d}
                      presence={livePresence}
                      speechHint={
                        sending
                          ? '正在并行处理，随时继续说。'
                          : messages.length === 0
                            ? '我在听，随时开口。'
                            : '记着呢，有事直接派我。'
                      }
                      vadHint={vadHint}
                      pendingCount={totalPendingBoardCount}
                      connected={!error}
                      sending={sending}
                      isSpeaking={Boolean(speakingMsgId)}
                      isListening={listening || recordingAudio}
                      callMode={callMode}
                      messageCount={messages.length}
                      turnAnchors={floatingTurnAnchors}
                      onToggleCall={toggleCallMode}
                      onOpenHomestead={handleSelectHomesteadTab}
                      onTogglePresence={() => switchWorkspaceTab('presence')}
                      onOpenPersonaDetails={() => {
                        setRightBoardView('persona');
                        setInspectorTab('identity');
                        if (isCompactInspectorViewport) setMobileSheetOpen(true);
                        else setInspectorOpen(true);
                      }}
                      onOpenBoard={() => {
                        setRightBoardView('board');
                        if (isCompactInspectorViewport) setMobileSheetOpen(true);
                        else setInspectorOpen(true);
                      }}
                      onJumpAnchor={handleJumpFloatingAnchor}
                      onJumpTop={() => {
                        const el = document.querySelector('.assistant-chat-messages');
                        el?.scrollTo({ top: 0, behavior: 'smooth' });
                      }}
                      onJumpBottom={handleJumpToLatest}
                    />
                  ) : null}
                  <div
                    ref={chatColumnRef}
                    className={`nisoo-chat-column${messages.length === 0 && !sending && !partyMode && !callMode && !miniMode && sessionReceipts.length === 0 ? ' is-centered-empty' : ''}`}
                  >
                  {messages.length === 0 && !sending && !partyMode && !callMode && !miniMode && sessionReceipts.length === 0 ? (
                    <div className="nisoo-empty-focus-hero">
                      <button
                        type="button"
                        className="nisoo-hero-partner-medallion"
                        onClick={handleOpenWardrobe}
                        title={`更换 ${activeCompanionName} 的 2.5D 外观`}
                        aria-label={`${activeCompanionName} 外观`}
                      >
                        {resolvedAvatarImageUrl ? (
                          <img src={resolvedAvatarImageUrl} alt={activeCompanionName} />
                        ) : (
                          <span>{Array.from((activeCompanionName || '伙').trim())[0] || '伙'}</span>
                        )}
                        <i className={`nisoo-hero-medallion-dot${activeTurnMode === 'chitchat' ? ' is-amber' : ' is-live'}`} aria-hidden="true" />
                      </button>
                      <div className="nisoo-hero-role-tag">
                        <span className="nisoo-hero-role-name">{activeCompanionName}</span>
                        <span className="nisoo-hero-role-sep">·</span>
                        <span>{workAutonomyMode === 'solo' ? '静默 Harness' : workAutonomyMode === 'auto' ? '常规 Harness' : '审批 Harness'}</span>
                      </div>
                      <h1>
                        {activeProjectId && activeProjectId !== 'default'
                          ? `在「${activeProjectName}」里做什么？`
                          : nativeAssistant !== 'default'
                            ? `交给 ${nativeAssistant === 'codex' ? 'Codex' : nativeAssistant === 'claude' ? 'Claude' : nativeAssistant === 'muse' ? 'Muse' : nativeAssistant} 做什么？`
                            : `今天让${activeCompanionName}帮你做什么？`}
                      </h1>
                      <button
                        type="button"
                        className="nisoo-empty-focus-sub"
                        onClick={() => {
                          if (activeProjectId && activeProjectId !== 'default') {
                            setActiveProjectId('default');
                          } else {
                            void handleToggleTurnMode();
                          }
                        }}
                      >
                        {activeProjectId && activeProjectId !== 'default'
                          ? '或不绑项目直接开始'
                          : activeTurnMode === 'chitchat'
                            ? '当前为闲聊模式 · 点此切回干活'
                            : '当前为干活模式 · 点此切到闲聊'}
                      </button>
                    </div>
                  ) : null}
                  <ChatMessageList
                    hideEmptyHero={messages.length === 0 && !sending && !partyMode && !callMode && !miniMode && sessionReceipts.length === 0}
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
                    activeEmotion={activeEmotion}
                    voiceSource={voiceSource}
                    expressionItems={expressionItems}
                    dayCycle={resolveDayCycle(companionState.timeOfDay)}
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
                    onContinueInterrupted={() => void sendMessage('请接着上面中断的地方继续写完，不要重复已输出的内容。')}
                    onEditUserMessage={handleEditUserMessage}
                    onRewindToMessage={!partyMode && activeSessionId && !activeSessionId.startsWith('draft:') ? handleRewindToMessage : undefined}
                    checkpointsByMsgId={checkpointsByMsgId}
                    rewindingMsgId={rewindingMsgId}
                    onCreateWork={handleCreateWork}
                    onQuoteMessage={handleQuoteMessage}
                    onSaveToMemory={saveMessageToMemory}
                    onSaveToSpace={saveMessageToSpace}
                    onOpenSpaceDrawer={handleSelectSpaceTab}
                    onOpenHomestead={handleSelectHomesteadTab}
                    needsModelSetup={data.installation?.lifecycle === 'setup_required'}
                    onOpenQuickSetup={() => setFirstLaunchOpen(true)}
                    boardOpen={inspectorOpen}
                    onScrollNearBottomChange={handleScrollNearBottomChange}
                    showJumpToLatest={showJumpToLatest}
                    hasUnreadBelow={hasUnreadBelow}
                    onJumpToLatest={handleJumpToLatest}
                    onPreviewArtifact={handlePreviewArtifact}
                    onSaveWebToKnowledge={saveWebToKnowledge}
                    onApplyAvatarAttachment={handleApplyAvatarAttachment}
                    onRedrawAttachment={handleRedrawAttachment}
                    onSaveLookbookAttachment={handleSaveLookbookAttachment}
                    onShareAvatar={handleOpenShareModal}
                    onStartVoiceCall={handleStartVoiceCall}
                    receipts={sessionReceipts}
                    onReceiptUpdated={handleReceiptUpdated}
                    onOpenMemoryDetail={setActiveMemoryDetail}
                    onOpenBoard={() => {
                      setRightBoardView('board');
                      if (isCompactInspectorViewport) setMobileSheetOpen(true);
                      else setInspectorOpen(true);
                    }}
                    onDirectChatEngine={(engineId) => void handleStartDirectEngineSession(engineId)}
                    onSelectPartner={(pid) => {
                      void handleQuickSwitchPersona(pid);
                    }}
                    onPartnersMutated={() => {
                      void onRefresh?.();
                    }}
                    onOpenProjectDoc={handleOpenProjectDoc}
                    onSaveToProjectDoc={handleSaveMessageToProjectDoc}
                    handoffTargets={handoffTargets}
                    onHandoffMessage={activeSessionId ? handleHandoffMessage : undefined}
                    hasPriorSessions={hasPriorSessions}
                    activeSessionTitle={activeSessionTitle}
                    directEngineLabel={
                      nativeAssistant === 'codex'
                        ? 'Codex CLI'
                        : nativeAssistant === 'claude'
                          ? 'Claude Code'
                          : nativeAssistant === 'muse'
                            ? 'Meta Muse'
                            : nativeAssistant !== 'default'
                              ? nativeAssistant
                              : ''
                    }
                  />

                  <div ref={setComposerDockEl} className="nisoo-chat-composer-dock nisoo-composer-dock is-meta-floating">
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
                      onChangeNativeAssistant={handleChangeNativeAssistant}
                      nativeAssistantOptions={readyNativeAssistants}
                      onOpenAccountsSettings={() => handleOpenSettingsTab('accounts')}
                      activeProjectName={activeProjectName}
                      includeProjectRules={includeProjectRules}
                      onToggleProjectRules={setIncludeProjectRules}
                      shellMode={shellMode}
                      workAutonomyMode={workAutonomyMode}
                      onChangeWorkAutonomyMode={handleChangeWorkAutonomyMode}
                      activeModelLabel={defaultChatModelLabel}
                      personaName={activeCompanionName}
                      turnCount={messages.length}
                      onOpenSettings={handleOpenGeneralSettings}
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
                    {messages.length === 0 && !sending && !partyMode && !callMode && !miniMode && sessionReceipts.length === 0 ? (
                      <div className="nisoo-composer-subbar" aria-label="当前工作区上下文">
                        <button
                          type="button"
                          className="nisoo-subbar-btn"
                          onClick={handleSelectSpaceTab}
                          title="管理当前项目与本地规则"
                        >
                          <FolderOpen size={12} strokeWidth={1.85} aria-hidden="true" />
                          <span>{activeProjectId && activeProjectId !== 'default' ? activeProjectName : '个人工作区'}</span>
                        </button>
                        <div className="nisoo-subbar-right">
                          <button
                            type="button"
                            className="nisoo-subbar-btn"
                            onClick={() => void handleToggleTurnMode()}
                            title="切换干活 / 闲聊模式"
                          >
                            <i className={`nisoo-dot ${activeTurnMode === 'chitchat' ? 'is-amber' : 'is-green'}`} aria-hidden="true" />
                            <span>{activeTurnMode === 'chitchat' ? '闲聊' : '干活'}</span>
                          </button>
                          <button
                            type="button"
                            className="nisoo-subbar-btn"
                            onClick={() => {
                              const next: DesktopAutonomyMode =
                                workAutonomyMode === 'approve' ? 'auto' : workAutonomyMode === 'auto' ? 'solo' : 'approve';
                              handleChangeWorkAutonomyMode(next);
                            }}
                            title="点击轮换执行权限（危险先批 / 常规放行 / 静默执行）"
                          >
                            <Shield size={12} strokeWidth={1.85} aria-hidden="true" />
                            <span>{workAutonomyMode === 'solo' ? '静默执行' : workAutonomyMode === 'auto' ? '常规放行' : '危险先批'}</span>
                          </button>
                          {data.installation?.lifecycle === 'setup_required' ? (
                            <button
                              type="button"
                              className="nisoo-subbar-btn is-accent"
                              onClick={() => setFirstLaunchOpen(true)}
                            >
                              <Sparkles size={12} strokeWidth={1.85} aria-hidden="true" />
                              <span>连接模型</span>
                            </button>
                          ) : null}
                        </div>
                      </div>
                    ) : null}
                  </div>
                  {messages.length === 0 && !sending && !partyMode && !callMode && !miniMode && sessionReceipts.length === 0 && nativeAssistant === 'default' ? (
                    <ProactiveBriefingPanel
                      personaId={personaId}
                      onTriggerAction={(prompt) => void handleSendPrompt(prompt)}
                      onOpenBoard={() => {
                        setRightBoardView('board');
                        if (isCompactInspectorViewport) setMobileSheetOpen(true);
                        else setInspectorOpen(true);
                      }}
                    />
                  ) : null}
                </div>
                </div>

                {activeProjectDoc ? (
                  <Suspense fallback={null}>
                    <ProjectDocSidePanel
                      target={activeProjectDoc}
                      onClose={() => setActiveProjectDoc(null)}
                    />
                  </Suspense>
                ) : null}

                {sideChatAnchor ? (
                  <Suspense fallback={null}>
                    <SideChatDrawer
                      anchor={sideChatAnchor}
                      sessionId={activeSessionId}
                      sessionTitle={sessions.find((s) => s.id === activeSessionId)?.title?.trim() || '日常陪伴'}
                      personaId={personaId}
                      personaName={currentPersona?.name || DEFAULT_COMPANION_NAME}
                      personaAvatarUrl={resolvedAvatarImageUrl}
                      styleId={activeStyleId}
                      onClose={handleCloseSideChat}
                      onBringToMain={handleBringSideChatToMain}
                      onDeleteBranch={(deletedId) => {
                        setSideChatBranches((prev) => prev.filter((b) => b.id !== deletedId));
                      }}
                    />
                  </Suspense>
                ) : null}
              </section>
            ) : null}

            {workspaceTab === 'goals' ? (
              <section key="goals" className="nisoo-goals-view nisoo-view-enter" aria-label="目标与追踪">
                <Suspense fallback={<div className="nisoo-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <NisooGoalsView
                    workSeed={workSeed}
                    onConsumeSeed={handleConsumeWorkSeed}
                    openWorkId={openWorkId}
                    onTrack={partyMode ? undefined : trackWork}
                    onReference={handleReferenceWork}
                    personaId={personaId}
                    personaName={currentPersona?.name || '伙伴'}
                    personas={personas}
                    projects={projects}
                    activeProjectId={activeProjectId}
                    nativeAssistantOptions={readyNativeAssistants}
                    onDiscussInChat={handleGoalsDiscussInChat}
                    onOpenReminders={handleOpenReminders}
                    onOpenSpaceGoals={handleSelectSpaceTab}
                    onOpenSession={(sid) => {
                      setWorkspaceTab('chat');
                      void openSession(sid);
                    }}
                    onChatWithPartner={(pid) => {
                      setWorkspaceTab('chat');
                      void handleQuickSwitchPersona(pid);
                    }}
                    onStartDirectEngine={(agentId) => {
                      setWorkspaceTab('chat');
                      void handleStartDirectEngineSession(agentId);
                    }}
                    onSelectProject={(projectId) => {
                      setActiveProjectId(projectId);
                      setWorkspaceTab('chat');
                      void handleStartProjectSession(projectId);
                    }}
                    onQuickCreateProject={handleQuickCreateProject}
                    onOpenMemories={handleOpenMemories}
                  />
                </Suspense>
              </section>
            ) : null}

            {workspaceTab === 'partners' || workspaceTab === 'agents' ? (
              <section
                key={workspaceTab}
                className="nisoo-space-view nisoo-view-enter"
                aria-label={workspaceTab === 'agents' ? '代理治理' : '伙伴列表'}
              >
                <Suspense fallback={<div className="nisoo-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <PartnersHubView
                    viewMode={workspaceTab === 'agents' ? 'agents' : 'roles'}
                    initialSelectedPartnerId={focusedPartnerId}
                    onConsumeSelectedPartner={() => setFocusedPartnerId('')}
                    activeSessionId={activeSessionId}
                    activePersonaId={personaId}
                    openInviteInitially={openPartnersInvite}
                    onConsumeInitialInvite={() => setOpenPartnersInvite(false)}
                    onChatWithPartner={(pid) => {
                      setWorkspaceTab('chat');
                      void handleQuickSwitchPersona(pid);
                    }}
                    onOpenPartnerSession={(sid) => void handleOpenPartnerSession(sid)}
                    onStartParallelSession={(partner) => void handleStartParallelPartnerSession(partner)}
                    onOpenAppearance={(pid) => {
                      if (pid && pid !== personaId) void handleQuickSwitchPersona(pid);
                      setWorkshop('puppet');
                    }}
                    onOpenHomestead={(pid) => {
                      if (pid && pid !== personaId) void handleSelectHomesteadPersona(pid);
                      handleSelectHomesteadTab();
                    }}
                    onOpenGoals={handleSelectGoalsTab}
                    onOpenSettingsSection={(sec) => handleOpenSettingsTab(sec)}
                    onPartnersMutated={() => {
                      void onRefresh?.();
                    }}
                  />
                </Suspense>
              </section>
            ) : null}

            {workspaceTab === 'space' ? (
              <section key="space" className="nisoo-space-view nisoo-view-enter" aria-label="资料中心">
                <Suspense fallback={<div className="nisoo-stage-loading-skeleton"><UiSkeleton lines={4} /><UiSkeleton lines={3} /></div>}>
                  <MaterialsHubView
                    activeProjectId={activeProjectId}
                    personaId={personaId}
                    initialTab={materialsHubTab}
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

          {isMobileViewport && !miniMode && workspaceTab !== 'homestead' && workspaceTab !== 'chat' ? (
            <nav ref={mobileTabbarRef} className="nisoo-mobile-tabbar" aria-label="移动端伴侣导航">
              <button type="button" className="nisoo-mobile-tabbar-btn" onClick={() => switchWorkspaceTab('chat')}>
                <MessageCircle size={18} />
                <span>对话</span>
              </button>
              <button
                type="button"
                className={`nisoo-mobile-tabbar-btn${workspaceTab === 'goals' ? ' is-active' : ''}`}
                aria-current={workspaceTab === 'goals' ? 'page' : undefined}
                aria-label="目标"
                onClick={() => switchWorkspaceTab('goals')}
              >
                <Bell size={18} />
                <span>目标</span>
              </button>
              <button
                type="button"
                className={`nisoo-mobile-tabbar-btn${workspaceTab === 'space' ? ' is-active' : ''}`}
                aria-current={workspaceTab === 'space' ? 'page' : undefined}
                aria-label="资料"
                onClick={() => switchWorkspaceTab('space')}
              >
                <FolderOpen size={18} />
                <span>资料</span>
              </button>
            </nav>
          ) : null}

          {!isMobileViewport && !miniMode && workspaceTab !== 'homestead' && !callMode ? (
            <footer className="nisoo-desktop-statusbar" aria-label="桌面运行状态栏">
              <div className="nisoo-dsb-group">
                <button
                  type="button"
                  className="nisoo-dsb-item"
                  onClick={() => handleOpenSettingsTab('storage')}
                  title="查看本机内核与数据存储"
                >
                  <i className={`nisoo-dsb-dot${sending ? ' is-busy' : ''}`} aria-hidden="true" />
                  <span>{sending ? '执行中' : '本机内核就绪'}</span>
                </button>
              </div>
              <div className="nisoo-dsb-group">
                <button
                  type="button"
                  className="nisoo-dsb-item"
                  onClick={() => setCommandOpen(true)}
                  title={isMacOSDesktop() ? '打开快捷命令面板 (⌘K)' : '打开快捷命令面板 (Ctrl+K)'}
                >
                  <kbd className="nisoo-dsb-kbd">{isMacOSDesktop() ? '⌘K' : 'Ctrl+K'}</kbd>
                  <span>命令</span>
                </button>
                <button
                  type="button"
                  className="nisoo-dsb-item"
                  onClick={handleCreateNewSessionAndChat}
                  title={isMacOSDesktop() ? '开启新对话 (⌥N)' : '开启新对话 (Alt+N)'}
                >
                  <kbd className="nisoo-dsb-kbd">{isMacOSDesktop() ? '⌥N' : 'Alt+N'}</kbd>
                  <span>新建</span>
                </button>
                <button
                  type="button"
                  className="nisoo-dsb-item"
                  onClick={() => handleOpenSettingsTab('appearance')}
                  title={isMacOSDesktop() ? '外观与桌面设置 (⌘,)' : '外观与桌面设置 (Ctrl+,)'}
                >
                  <kbd className="nisoo-dsb-kbd">{isMacOSDesktop() ? '⌘,' : 'Ctrl+,'}</kbd>
                  <span>设置</span>
                </button>
              </div>
            </footer>
          ) : null}

          {dragActive ? (
            <div className="nisoo-drop-overlay" aria-hidden="true">
              <div className="nisoo-drop-card">
                <Upload size={26} strokeWidth={1.8} />
                <strong>松手发送给 {currentPersona?.name || '伙伴'}</strong>
                <span>支持直接拖入图片、截图、代码或文本文档</span>
              </div>
            </div>
          ) : null}
        </div>

        {/* 4. 桌面端可折叠 + 可拖拽右侧看板面板 / 折叠窄条（资料中心/目标/家园全宽画布自动让位） */}
        {!isCompactInspectorViewport && !miniMode && (workspaceTab === 'chat' || workspaceTab === 'presence') ? (
          inspectorOpen ? (
            <>
              <UiPaneResizer
                side="right"
                width={rightInspectorWidth}
                minWidth={260}
                maxWidth={560}
                defaultWidth={320}
                label="左右拖拽调整右侧看板宽度"
                onWidthChange={setRightInspectorWidth}
                onResizeEnd={(w) => {
                  try { window.localStorage.setItem('nisoo:right-width:v1', String(w)); } catch { /* ignore */ }
                }}
              />
              <NisooRightBoardPanel
                open
                widthPx={rightInspectorWidth}
                activeView={rightBoardView}
                onViewChange={(next) => {
                  setRightBoardView(next);
                  if (next === 'persona') setInspectorTab('identity');
                }}
                onToggleOpen={handleCloseInspector}
                personaId={personaId}
                sessions={sessions}
                pendingApproval={pendingApproval}
                approvingQuick={approvingQuick}
                onQuickApprove={handleQuickApproval}
                sessionReceipts={sessionReceipts}
                onReceiptUpdated={handleReceiptUpdated}
                onOpenSession={openSession}
                onOpenGoalsTab={handleSelectGoalsTab}
                refreshKey={inspectorRefreshKey}
                windowControls={desktopMode && !miniMode ? <DesktopWindowControls /> : null}
                personaContent={
                  <Suspense fallback={null}>
                    <PersonaInspectorPanel
                      variant="sheet"
                      sessionId={activeSessionId}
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
                }
              />
            </>
          ) : (
            <NisooRightBoardPanel
              open={false}
              widthPx={rightInspectorWidth}
              activeView={rightBoardView}
              onViewChange={setRightBoardView}
              onToggleOpen={() => {
                setRightBoardView('board');
                setInspectorOpen(true);
              }}
              personaId={personaId}
              sessions={sessions}
              pendingApproval={pendingApproval}
              approvingQuick={approvingQuick}
              onQuickApprove={handleQuickApproval}
              sessionReceipts={sessionReceipts}
              onReceiptUpdated={handleReceiptUpdated}
              onOpenSession={openSession}
              onOpenGoalsTab={handleSelectGoalsTab}
              refreshKey={inspectorRefreshKey}
            />
          )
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

      {/* 手机/窄屏自适应多视图底部抽屉（OHLao Craft UI v1.31 UiFamilyDrawer：看板 | 伙伴 | 边界） */}
      {isCompactInspectorViewport && !miniMode ? (
        <UiFamilyDrawer
          open={mobileSheetOpen}
          onOpenChange={setMobileSheetOpen}
          title={`${activeCompanionName} · 看板与伙伴`}
          activeView={inspectorTab}
          onViewChange={(viewId) => {
            if (viewId === 'tasks' || viewId === 'shield' || viewId === 'identity') {
              setInspectorTab(viewId);
            }
          }}
          views={[
            {
              id: 'tasks',
              title: '看板',
              content: (
                <NisooRightBoardPanel
                  open
                  variant="sheet"
                  widthPx={rightInspectorWidth}
                  activeView="board"
                  onViewChange={() => {}}
                  onToggleOpen={handleSheetClose}
                  personaId={personaId}
                  sessions={sessions}
                  pendingApproval={pendingApproval}
                  approvingQuick={approvingQuick}
                  onQuickApprove={handleQuickApproval}
                  sessionReceipts={sessionReceipts}
                  onReceiptUpdated={handleReceiptUpdated}
                  onOpenSession={async (id) => {
                    await openSession(id);
                    setMobileSheetOpen(false);
                  }}
                  onOpenGoalsTab={() => {
                    setMobileSheetOpen(false);
                    handleSelectGoalsTab();
                  }}
                  refreshKey={inspectorRefreshKey}
                />
              ),
            },
            {
              id: 'identity',
              title: '伙伴',
              content: (
                <Suspense fallback={null}>
                  <PersonaInspectorPanel
                    variant="sheet"
                    sessionId={activeSessionId}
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
                    activeTab="identity"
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
              ),
            },
            {
              id: 'shield',
              title: '边界',
              content: (
                <Suspense fallback={null}>
                  <PersonaInspectorPanel
                    variant="sheet"
                    sessionId={activeSessionId}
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
                    activeTab="shield"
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
              ),
            },
          ]}
        />
      ) : null}

      {activeArtifact ? (() => {
        const artifactIndex = artifactHistory.findIndex(
          (it) =>
            it.language === activeArtifact.language &&
            it.code === activeArtifact.code &&
            it.title === activeArtifact.title,
        );
        return (
          <Suspense fallback={null}>
            <ArtifactStageDrawer
              item={activeArtifact}
              onClose={() => setActiveArtifact(null)}
              pager={
                artifactIndex >= 0 && artifactHistory.length > 1
                  ? {
                      current: artifactIndex + 1,
                      total: artifactHistory.length,
                      prevLabel: '上一个',
                      nextLabel: '下一个',
                    }
                  : undefined
              }
              onPrev={
                artifactIndex > 0
                  ? () => setActiveArtifact(artifactHistory[artifactIndex - 1])
                  : undefined
              }
              onNext={
                artifactIndex >= 0 && artifactIndex < artifactHistory.length - 1
                  ? () => setActiveArtifact(artifactHistory[artifactIndex + 1])
                  : undefined
              }
            />
          </Suspense>
        );
      })() : null}

      {shareModalOpen ? (
        <Suspense fallback={null}>
          <AvatarShareModal
            open={shareModalOpen}
            onOpenChange={setShareModalOpen}
            personaId={personaId}
            personaName={currentPersona?.name || '伙伴'}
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
                personaName={currentPersona?.name || '伙伴'} onPreviewStartup={() => setStartupOpen(true)}/>
            </Suspense>}
            home={<Suspense fallback={<UiSkeleton lines={4}/>}>
              <HomesteadView personaId={personaId} personas={homesteadResidents} currentPersona={currentPersona}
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
            personaName={currentPersona?.name || '伙伴'}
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
          <NisooSettingsModal
            open={prefsOpen}
            initialTab={settingsTab}
            onOpenChange={setPrefsOpen}
            personaId={personaId}
            personaName={currentPersona?.name || '伙伴'}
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
            onOpenRoleGallery={handleOpenRoleLibrary}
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
            onLogout={onLogout}
            onVisualAssetUploaded={() => {
              visualCard.refresh();
              setInspectorRefreshKey((k) => k + 1);
            }}
            activeProjectId={activeProjectId}
            onDispatchToolboxPrompt={(prompt) => {
              setPrefsOpen(false);
              handleSpaceDiscussInChat(prompt);
            }}
          />
        </Suspense>
      ) : null}

      <ShortcutsHintDialog
        shortcutsDialogRef={shortcutsDialogRef}
        shortcutsOpen={shortcutsOpen}
        setShortcutsOpen={setShortcutsOpen}
        desktopMode={desktopMode}
      />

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
        open={inviteChatModalOpen}
        onOpenChange={setInviteChatModalOpen}
        className="nisoo-invite-chat-dialog"
        title="邀请伙伴加入当前对话"
        description=""
      >
        <div className="nisoo-invite-chat-body">
          {partyCandidates.length > 1 ? (
            <div className="nisoo-invite-chat-list" role="group" aria-label="可选伙伴列表">
              {partyCandidates.map((cand) => {
                const inThread = partyMode ? partyPersonaIds.includes(cand.id) : cand.id === personaId;
                return (
                  <button
                    key={cand.id}
                    type="button"
                    className={`nisoo-invite-chat-row${inThread ? ' is-selected' : ''}`}
                    aria-pressed={inThread}
                    onClick={() => {
                      if (!partyMode && cand.id !== personaId) {
                        setPartyMode(true);
                      }
                      togglePartyPersona(cand.id);
                    }}
                  >
                    <span className="nisoo-invite-chat-name">{cand.name}</span>
                    <span className="nisoo-invite-chat-state">
                      {inThread ? <><Check size={13} /> 已在会话</> : <><Plus size={13} /> 拉入讨论</>}
                    </span>
                  </button>
                );
              })}
            </div>
          ) : (
            <div className="nisoo-invite-chat-empty">
              <strong>当前只有「{activeCompanionName}」一位伙伴</strong>
              <p>可先去伙伴页新建角色或接入外部 BOT / Agent，再随时拉入同一对话协作。</p>
            </div>
          )}
          <div className="nisoo-invite-chat-footer">
            <UiButton
              size="sm"
              variant="outline"
              onClick={() => {
                setInviteChatModalOpen(false);
                setSidebarOpen(false);
                setOpenPartnersInvite(true);
                switchWorkspaceTab('partners');
              }}
            >
              前往伙伴页新建 / 接入
            </UiButton>
            <UiButton
              size="sm"
              variant="primary"
              onClick={() => setInviteChatModalOpen(false)}
            >
              完成
            </UiButton>
          </div>
        </div>
      </UiDialog>

      <CommandPaletteDialog
        commandOpen={commandOpen}
        setCommandOpen={setCommandOpen}
        commandInputRef={commandInputRef}
        commandQuery={commandQuery}
        setCommandQuery={setCommandQuery}
        commandIndex={commandIndex}
        setCommandIndex={setCommandIndex}
        filteredCommands={filteredCommands}
        commandSuggestions={commandSuggestions}
        handleCommandSelect={handleCommandSelect}
      />
    </UiTheme>
  );
}
