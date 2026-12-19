import { trackDualSpringIndicator } from '@ai-design-system/effects';
import { UiBadge, UiMetadataList, UiRadioGroup, useToast } from '@ai-design-system/react';
import {
  AudioLines,
  CalendarClock,
  ChevronDown,
  ChevronRight,
  Clock,
  Compass,
  Fingerprint,
  Heart,
  Layers,
  ListTodo,
  Maximize2,
  Minimize2,
  Palette,
  Pencil,
  Share,
  ShieldCheck,
  UserRoundCog,
  Wrench,
  X,
} from 'lucide-react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, collectionItems, type JsonMap, type Persona } from '../../lib/api';
import { projectSettings } from '../../lib/settings-contracts';
import type { CompanionReminderItem } from '../RemindersDialog';
import {
  AVATAR_PACK_UPDATED_EVENT,
  DEFAULT_AVATAR_PERSONA_ID,
  type AvatarPackInfo,
  type PresenceMeta,
} from '../stage/avatarPackApi';
import { MuseLivingAvatar } from './MuseLivingAvatar';
import type { CompanionActivityItem } from './types';
import type { PersonaVisualCardData } from './usePersonaVisualCard';

export type InspectorTabId = 'tasks' | 'shield' | 'identity';

const BOUNDARY_OPTIONS = [
  { value: 'strict', label: '克制纯净' },
  { value: 'fashion', label: '轻时尚' },
  { value: 'relaxed', label: '轻松亲密' },
];

function formatShortTime(raw: string): string {
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return raw;
  return dt.toLocaleString('zh-CN', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function formatTimeOnly(raw: string): string {
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return '';
  return dt.toLocaleTimeString('zh-CN', { hour: 'numeric', minute: '2-digit', hour12: false });
}

function formatCardDate(): string {
  const now = new Date();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  const y = String(now.getFullYear()).slice(-2);
  return `${m}.${d}.${y}`;
}

export const PersonaInspectorPanel = memo(function PersonaInspectorPanel({
  variant = 'sidebar',
  personaId,
  currentPersona,
  visualCard,
  presence,
  sending = false,
  connected = true,
  speakingLevel,
  isSpeaking = false,
  isListening = false,
  memoryCount = 0,
  messageCount = 0,
  activeStyleName,
  voiceName,
  refreshKey = 0,
  activeTab,
  onTabChange,
  onClose,
  onOpenWardrobe,
  onOpenReminders,
  onOpenMemories,
  onOpenStyleStudio,
  onOpenSpace,
  onOpenPreferences,
  onOpenShareModal,
  onPersonaUpdated,
  onQuickFillPrompt,
}: {
  variant?: 'sidebar' | 'sheet';
  personaId: string;
  currentPersona?: Persona;
  visualCard: PersonaVisualCardData;
  presence: PresenceMeta;
  sending?: boolean;
  connected?: boolean;
  speakingLevel?: number;
  isSpeaking?: boolean;
  isListening?: boolean;
  memoryCount?: number;
  messageCount?: number;
  activeStyleName?: string;
  voiceName?: string;
  refreshKey?: number;
  activeTab: InspectorTabId;
  onTabChange: (tab: InspectorTabId) => void;
  onClose: () => void;
  onOpenWardrobe: () => void;
  onOpenReminders: () => void;
  onOpenMemories: () => void;
  onOpenStyleStudio: () => void;
  onOpenSpace: () => void;
  onOpenPreferences: () => void;
  onOpenShareModal?: () => void;
  onPersonaUpdated?: () => void;
  onQuickFillPrompt?: (prefix: string) => void;
}) {
  const toast = useToast();
  const [cardMode, setCardMode] = useState<'avatar' | 'portrait'>('avatar');
  const [avatarMenuOpen, setAvatarMenuOpen] = useState(false);
  const avatarMenuWrapRef = useRef<HTMLDivElement | null>(null);
  const [previewOverrideUrl, setPreviewOverrideUrl] = useState('');
  const [tasksExpanded, setTasksExpanded] = useState(true);
  const [reminders, setReminders] = useState<CompanionReminderItem[]>([]);
  const [activities, setActivities] = useState<CompanionActivityItem[]>([]);
  const [recentRuns, setRecentRuns] = useState<JsonMap[]>([]);
  const [loadingTasks, setLoadingTasks] = useState(false);

  const [boundaryPolicy, setBoundaryPolicy] = useState<JsonMap | null>(null);
  const [nsfwLevel, setNsfwLevel] = useState<'strict' | 'fashion' | 'relaxed'>('fashion');
  const [savingBoundary, setSavingBoundary] = useState(false);

  const [editingIdentity, setEditingIdentity] = useState(false);
  const [draftName, setDraftName] = useState('');
  const [draftDesc, setDraftDesc] = useState('');
  const [draftPrompt, setDraftPrompt] = useState('');
  const [savingIdentity, setSavingIdentity] = useState(false);
  const [identityMsg, setIdentityMsg] = useState('');
  const segTabsRef = useRef<HTMLDivElement | null>(null);
  const identityAbortRef = useRef<AbortController | null>(null);
  const activePersonaIdRef = useRef(personaId);
  activePersonaIdRef.current = personaId;

  useEffect(
    () => () => {
      identityAbortRef.current?.abort();
    },
    [],
  );

  useEffect(() => {
    const el = segTabsRef.current;
    if (!el) return;
    return trackDualSpringIndicator(el, { selector: '[aria-selected="true"]' });
  }, []);

  useEffect(() => {
    identityAbortRef.current?.abort();
    identityAbortRef.current = null;
    setPreviewOverrideUrl('');
    setEditingIdentity(false);
    setIdentityMsg('');
    setAvatarMenuOpen(false);
  }, [personaId]);

  useEffect(() => {
    const pid = personaId || DEFAULT_AVATAR_PERSONA_ID;
    const onUpdated = (ev: Event) => {
      const detail = (ev as CustomEvent<AvatarPackInfo>).detail;
      if (detail && detail.personaId === pid) {
        setPreviewOverrideUrl('');
      }
    };
    window.addEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    return () => {
      window.removeEventListener(AVATAR_PACK_UPDATED_EVENT, onUpdated);
    };
  }, [personaId]);

  useEffect(() => {
    if (!avatarMenuOpen) return;
    const onPointerDown = (ev: PointerEvent) => {
      if (avatarMenuWrapRef.current && !avatarMenuWrapRef.current.contains(ev.target as Node)) {
        setAvatarMenuOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setAvatarMenuOpen(false);
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [avatarMenuOpen]);

  useEffect(() => {
    if (activeTab !== 'tasks') return;
    const controller = new AbortController();
    const pid = encodeURIComponent(personaId || DEFAULT_AVATAR_PERSONA_ID);
    setLoadingTasks(true);
    void Promise.allSettled([
      apiRequest<{ items?: CompanionReminderItem[] }>(`/api/v1/companion/reminders?personaId=${pid}`, {
        signal: controller.signal,
      }),
      apiRequest<unknown>('/api/v1/runs', { signal: controller.signal }),
      apiRequest<{ items?: CompanionActivityItem[] }>(`/api/v1/companion/activity?personaId=${pid}`, {
        signal: controller.signal,
      }),
    ]).then(([remRes, runsRes, actRes]) => {
      if (controller.signal.aborted) return;
      if (remRes.status === 'fulfilled') {
        setReminders(Array.isArray(remRes.value?.items) ? remRes.value.items : []);
      } else {
        setReminders([]);
      }
      if (runsRes.status === 'fulfilled') {
        setRecentRuns(collectionItems<JsonMap>(runsRes.value).slice(0, 4));
      } else {
        setRecentRuns([]);
      }
      if (actRes.status === 'fulfilled') {
        setActivities(Array.isArray(actRes.value?.items) ? actRes.value.items.slice(0, 6) : []);
      } else {
        setActivities([]);
      }
      setLoadingTasks(false);
    });
    return () => {
      controller.abort();
    };
  }, [activeTab, personaId, refreshKey]);

  useEffect(() => {
    if (activeTab !== 'shield') return;
    const controller = new AbortController();
    void apiRequest<JsonMap>('/api/v1/integrations/content_boundary_policy', {
      signal: controller.signal,
    })
      .then((res) => {
        if (controller.signal.aborted || !res) return;
        const cfg = (res.config && typeof res.config === 'object' ? res.config : res) as JsonMap;
        setBoundaryPolicy(cfg);
        const lv = String(cfg.nsfwPrivateLevel || cfg.nsfwGroupLevel || 'fashion');
        if (lv === 'strict' || lv === 'relaxed' || lv === 'fashion') {
          setNsfwLevel(lv);
        }
      })
      .catch(() => {});
    return () => {
      controller.abort();
    };
  }, [activeTab]);

  const personaName = currentPersona?.name || '阿栖';
  const heroImageUrl = previewOverrideUrl || visualCard.primaryImageUrl;
  const activeVideoUrl = !previewOverrideUrl && visualCard.liveMediaIsVideo ? visualCard.liveMediaUrl : '';
  const activeMediaImage = !previewOverrideUrl && !visualCard.liveMediaIsVideo && visualCard.liveMediaUrl
    ? visualCard.liveMediaUrl
    : heroImageUrl;

  const isWorking = sending || presence.state === 'working' || presence.state === 'thinking';

  const pendingReminders = useMemo(
    () => reminders.filter((item) => item.status === 'pending'),
    [reminders],
  );
  const displayReminders = useMemo(() => {
    const source = pendingReminders.length > 0 ? pendingReminders : reminders;
    return source.slice(0, 3);
  }, [pendingReminders, reminders]);

  const openIdentityEditor = async () => {
    if (editingIdentity) {
      identityAbortRef.current?.abort();
      identityAbortRef.current = null;
      setEditingIdentity(false);
      return;
    }
    identityAbortRef.current?.abort();
    const controller = new AbortController();
    identityAbortRef.current = controller;
    const targetPid = personaId;
    setIdentityMsg('');
    setDraftName(currentPersona?.name || personaName);
    setDraftDesc(currentPersona?.description || '');
    setDraftPrompt(currentPersona?.systemPrompt || '');
    setEditingIdentity(true);
    try {
      const detail = await apiRequest<Persona>(
        `/api/v1/personas/${encodeURIComponent(targetPid)}?namespace=default`,
        { signal: controller.signal },
      );
      if (controller.signal.aborted || activePersonaIdRef.current !== targetPid) return;
      if (detail) {
        setDraftName(detail.name || personaName);
        setDraftDesc(detail.description || '');
        setDraftPrompt(detail.systemPrompt || '');
      }
    } catch {
      // keep fallback fields
    }
  };

  const saveIdentity = async () => {
    if (savingIdentity) return;
    setSavingIdentity(true);
    setIdentityMsg('');
    try {
      let currentObj: JsonMap = { ...(currentPersona || {}) };
      try {
        const fetched = await apiRequest<JsonMap>(`/api/v1/personas/${encodeURIComponent(personaId)}?namespace=default`);
        if (fetched && typeof fetched === 'object') currentObj = fetched;
      } catch {
        // use local snapshot
      }
      const route = `/api/v1/personas/${encodeURIComponent(personaId)}?namespace=default`;
      const payload = projectSettings(route, 'PUT', {
        ...currentObj,
        name: draftName.trim() || personaName,
        description: draftDesc.trim(),
        systemPrompt: draftPrompt,
      });
      await apiRequest(route, { method: 'PUT', body: JSON.stringify(payload) });
      setIdentityMsg('已保存角色人设');
      setEditingIdentity(false);
      onPersonaUpdated?.();
    } catch (err) {
      setIdentityMsg(err instanceof Error ? err.message : '保存失败');
    } finally {
      setSavingIdentity(false);
    }
  };

  const handleBoundaryLevelChange = async (level: 'strict' | 'fashion' | 'relaxed') => {
    setNsfwLevel(level);
    if (!boundaryPolicy || savingBoundary) return;
    setSavingBoundary(true);
    try {
      const route = '/api/v1/integrations/content_boundary_policy';
      const payload = projectSettings(route, 'PUT', {
        ...boundaryPolicy,
        nsfwEnabled: true,
        nsfwPrivateLevel: level,
      });
      await apiRequest(route, { method: 'PUT', body: JSON.stringify(payload) });
      setBoundaryPolicy((prev) => ({ ...(prev || {}), nsfwPrivateLevel: level }));
    } catch {
      // non-blocking
    } finally {
      setSavingBoundary(false);
    }
  };

  const metadataItems = useMemo(
    () => [
      { id: 'approval', label: '高风险审批', value: '运行前询问确认' },
      { id: 'style', label: '说话风格', value: activeStyleName || '默认口吻' },
      { id: 'voice', label: '伴侣音色', value: voiceName || '默认音色' },
    ],
    [activeStyleName, voiceName],
  );

  const todayDate = formatCardDate();

  const panelBody = (
    <div className="muse-inspector-inner">
      <div className="muse-inspector-top">
        <div className="muse-inspector-top-ops">
          {(activeMediaImage || activeVideoUrl) ? (
            <button
              type="button"
              className="muse-icon-circle-sm"
              onClick={() => setCardMode((m) => (m === 'avatar' ? 'portrait' : 'avatar'))}
              title={cardMode === 'avatar' ? '展开竖版角色形象卡' : '收起为圆形头像'}
              aria-label={cardMode === 'avatar' ? '展开角色形象卡' : '收起为头像'}
            >
              {cardMode === 'avatar' ? <Maximize2 size={13} /> : <Minimize2 size={13} />}
            </button>
          ) : null}
          <button
            type="button"
            className="muse-icon-circle-sm"
            onClick={(ev) => {
              ev.stopPropagation();
              onClose();
            }}
            title={variant === 'sheet' ? '关闭面板' : '收起右侧栏'}
            aria-label={variant === 'sheet' ? '关闭面板' : '收起右侧栏'}
          >
            <X size={15} />
          </button>
        </div>
      </div>

      {/* 灵动角色形象卡展示区 */}
      <div className="muse-hero-block">
        <div
          ref={avatarMenuWrapRef}
          className={`muse-avatar-frame${cardMode === 'portrait' ? ' is-portrait' : ''}`}
        >
          <button
            type="button"
            className="muse-avatar-trigger"
            onClick={() => setCardMode((m) => (m === 'avatar' ? 'portrait' : 'avatar'))}
            title="点击切换圆形头像 / 竖版角色形象卡"
            aria-label="切换角色形象卡预览形态"
          >
            <MuseLivingAvatar
              personaName={personaName}
              imageUrl={activeMediaImage}
              videoUrl={activeVideoUrl}
              states={visualCard.pack?.mode === 'states' ? visualCard.pack.states : undefined}
              hasLive2D={visualCard.hasLive2D && !previewOverrideUrl}
              live2dInfo={visualCard.pack?.live2d as AvatarPackInfo['live2d'] | undefined}
              presenceState={presence.state}
              speakingLevel={speakingLevel}
              isSpeaking={isSpeaking}
              isListening={isListening}
              cardMode={cardMode}
            />
          </button>

          <button
            type="button"
            className="muse-avatar-edit-btn"
            onClick={() => setAvatarMenuOpen((v) => !v)}
            title="编辑虚拟形象、名称、语音或打开工坊"
            aria-label="编辑角色形象菜单"
            aria-haspopup="menu"
            aria-expanded={avatarMenuOpen}
          >
            <Pencil size={13} strokeWidth={2} />
          </button>

          {avatarMenuOpen ? (
            <div className="muse-avatar-menu" role="menu" aria-label="快捷编辑角色">
              <button
                type="button"
                role="menuitem"
                className="muse-avatar-menu-item"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  if (onQuickFillPrompt) {
                    onQuickFillPrompt('把虚拟形象改成 ');
                  } else {
                    onOpenWardrobe();
                  }
                }}
              >
                <UserRoundCog size={15} />
                <span>更改虚拟形象</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="muse-avatar-menu-item"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  if (onQuickFillPrompt) {
                    onQuickFillPrompt('把你的名称改为 ');
                  } else {
                    void openIdentityEditor();
                  }
                }}
              >
                <Pencil size={15} />
                <span>编辑名称</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="muse-avatar-menu-item"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  if (onQuickFillPrompt) {
                    onQuickFillPrompt('把你的语音换成 ');
                  } else {
                    onOpenPreferences();
                  }
                }}
              >
                <AudioLines size={15} />
                <span>更改语音</span>
              </button>
              <button
                type="button"
                role="menuitem"
                className="muse-avatar-menu-item"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  if (onOpenShareModal) {
                    onOpenShareModal();
                    return;
                  }
                  const desc = currentPersona?.description ? `\n简介：${currentPersona.description}` : '';
                  const voice = voiceName ? `\n语音音色：${voiceName}` : '';
                  const styleLine = activeStyleName ? `\n说话风格：${activeStyleName}` : '';
                  const cardText = `阿栖虚拟形象名片 · ${personaName}${desc}${voice}${styleLine}`;
                  if (navigator.clipboard?.writeText) {
                    void navigator.clipboard
                      .writeText(cardText)
                      .then(() => {
                        toast.notify({
                          tone: 'success',
                          title: '已复制虚拟形象名片',
                          description: `「${personaName}」的形象信息已复制到剪贴板。`,
                        });
                      })
                      .catch(() => {
                        toast.notify({
                          tone: 'info',
                          title: '角色名片已生成',
                          description: `当前角色：${personaName}（可在工坊导出完整皮肤包）`,
                        });
                      });
                  } else {
                    toast.notify({
                      tone: 'info',
                      title: '角色名片已生成',
                      description: `当前角色：${personaName}（可在工坊导出完整皮肤包）`,
                    });
                  }
                }}
              >
                <Share size={15} />
                <span>分享虚拟形象</span>
              </button>
              <div className="muse-avatar-menu-sep" role="separator" />
              <button
                type="button"
                role="menuitem"
                className="muse-avatar-menu-item"
                onClick={() => {
                  setAvatarMenuOpen(false);
                  onOpenWardrobe();
                }}
              >
                <Palette size={15} />
                <span>皮肤与动态形象工坊</span>
              </button>
            </div>
          ) : null}
        </div>

        <h2 className="muse-hero-name">{personaName}</h2>

        <div className="muse-hero-status">
          {!connected ? (
            <>
              <span className="erdai-breath-dot is-alert" aria-hidden="true" />
              <span>连接已断开</span>
            </>
          ) : isWorking ? (
            <>
              <span className="erdai-breath-dot is-working" aria-hidden="true" />
              <Wrench size={12.5} className="muse-working-wrench" aria-hidden="true" />
              <span>努力工作中</span>
            </>
          ) : (
            <>
              <span className="erdai-breath-dot is-live" aria-hidden="true" />
              <span>已连接</span>
            </>
          )}
        </div>

        {visualCard.galleryImages.length > 1 ? (
          <div className="muse-gallery-strip" role="list" aria-label="角色形象参考图集">
            {visualCard.galleryImages.slice(0, 6).map((ref) => {
              const url = ref.contentUrl || '';
              const active = url === activeMediaImage;
              return (
                <button
                  key={ref.id}
                  type="button"
                  role="listitem"
                  className={`muse-gallery-thumb${active ? ' is-active' : ''}`}
                  onClick={() => setPreviewOverrideUrl(url)}
                  title={ref.label || ref.originalName || '切换形象卡参考图'}
                >
                  <img src={url} alt={ref.label || '角色参考图'} />
                </button>
              );
            })}
          </div>
        ) : null}
      </div>

      {/* 三格分段胶囊 Tab（双弹簧物理指示器） */}
      <div ref={segTabsRef} className="muse-segmented-tabs" role="tablist" aria-label="角色任务、权限与身份">
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'tasks'}
          className={`muse-seg-tab${activeTab === 'tasks' ? ' is-active' : ''}`}
          onClick={() => onTabChange('tasks')}
          title="预定任务与今天"
          aria-label="预定任务与今天"
        >
          <ListTodo size={16} strokeWidth={1.9} />
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'shield'}
          className={`muse-seg-tab${activeTab === 'shield' ? ' is-active' : ''}`}
          onClick={() => onTabChange('shield')}
          title="安全尺度与权限"
          aria-label="安全尺度与权限"
        >
          <ShieldCheck size={16} strokeWidth={1.9} />
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'identity'}
          className={`muse-seg-tab${activeTab === 'identity' ? ' is-active' : ''}`}
          onClick={() => onTabChange('identity')}
          title="身份 · 人设与记忆"
          aria-label="身份"
        >
          <Fingerprint size={16} strokeWidth={1.9} />
        </button>
      </div>

      {/* Tab 内容区 */}
      <div className="muse-inspector-tab-body">
        {activeTab === 'tasks' ? (
          <div key="tab-tasks" className="muse-tasks-panel muse-tab-pane-enter" role="tabpanel" aria-label="预定任务与今天">
            <button
              type="button"
              className="muse-section-collapse"
              onClick={() => setTasksExpanded((v) => !v)}
              aria-expanded={tasksExpanded}
            >
              <span>{displayReminders.length + 1} 项预定任务</span>
              {tasksExpanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
            </button>

            {tasksExpanded ? (
              <div className="muse-task-list">
                {loadingTasks ? (
                  <div className="muse-task-skeletons" aria-busy="true">
                    <span className="muse-sk-row erdai-shimmer" />
                    <span className="muse-sk-row erdai-shimmer" />
                  </div>
                ) : (
                  displayReminders.map((item) => (
                    <button
                      key={item.id}
                      type="button"
                      className="muse-task-row"
                      onClick={onOpenReminders}
                    >
                      <span className="muse-task-icon has-clock-badge">
                        <CalendarClock size={16} strokeWidth={1.8} />
                        <span className="muse-task-clock-dot" aria-hidden="true">
                          <Clock size={8} strokeWidth={2.4} />
                        </span>
                      </span>
                      <span className="muse-task-copy">
                        <strong>{item.title || item.message}</strong>
                        <small>
                          {item.repeatRule === 'daily' ? '每天 · ' : ''}
                          {formatShortTime(item.triggerAt)}
                        </small>
                      </span>
                    </button>
                  ))
                )}

                <button
                  type="button"
                  className="muse-task-row"
                  onClick={onOpenReminders}
                >
                  <span className="muse-task-icon is-heart">
                    <Heart size={15} strokeWidth={1.9} />
                  </span>
                  <span className="muse-task-copy">
                    <strong>在场守护</strong>
                    <small>实时陪伴响应 · {presence.label}</small>
                  </span>
                </button>
              </div>
            ) : null}

            <button
              type="button"
              className="muse-link-action"
              onClick={onOpenReminders}
            >
              查看所有预定任务
            </button>

            {/* 今天动态时间线 */}
            <div className="muse-today-block">
              <div className="muse-section-head-static">
                <span>今天</span>
              </div>
              <div className="muse-task-list">
                {activities.map((act) => {
                  const when = formatTimeOnly(act.createdAt || '');
                  return (
                    <div key={act.id} className="muse-today-row">
                      <span className="muse-task-icon is-subtle">
                        <Compass size={14} strokeWidth={1.8} />
                      </span>
                      <span className="muse-task-copy">
                        <strong>{act.title || '换上新形象'}</strong>
                        <small>
                          {act.detail}
                          {when ? ` · ${when}` : ''}
                        </small>
                      </span>
                    </div>
                  );
                })}
                {recentRuns.length > 0 ? (
                  recentRuns.map((run, idx) => {
                    const summary = String(run.summary || run.replyPreview || run.taskTitle || run.triggerType || '对话与工具协作');
                    const status = String(run.status || run.state || 'delivered');
                    const when = formatTimeOnly(String(run.finishedAt || run.startedAt || run.createdAt || ''));
                    return (
                      <div key={String(run.id || idx)} className="muse-today-row">
                        <span className="muse-task-icon is-subtle">
                          <Compass size={14} strokeWidth={1.8} />
                        </span>
                        <span className="muse-task-copy">
                          <strong>{summary}</strong>
                          <small>
                            {status === 'delivered' || status === 'done' || status === 'completed' ? '已完成' : status}
                            {when ? ` · ${when}` : ''}
                          </small>
                        </span>
                      </div>
                    );
                  })
                ) : activities.length === 0 ? (
                  <div className="muse-today-row">
                    <span className="muse-task-icon is-subtle">
                      <Compass size={14} strokeWidth={1.8} />
                    </span>
                    <span className="muse-task-copy">
                      <strong>{personaName} 已上线陪伴</strong>
                      <small>当前会话共 {messageCount} 条消息 · 随时待命</small>
                    </span>
                  </div>
                ) : null}
              </div>
            </div>
          </div>
        ) : null}

        {activeTab === 'shield' ? (
          <div key="tab-shield" className="muse-shield-panel muse-tab-pane-enter" role="tabpanel" aria-label="安全尺度与执行保护">
            <div className="muse-section-head-static">
              <span>互动尺度策略</span>
              <UiBadge tone="neutral">{savingBoundary ? '保存中…' : '私聊默认'}</UiBadge>
            </div>

            <UiRadioGroup
              variant="segment"
              label="互动尺度策略"
              value={nsfwLevel}
              onValueChange={(value) => void handleBoundaryLevelChange(value as 'strict' | 'fashion' | 'relaxed')}
              options={BOUNDARY_OPTIONS}
              className="muse-boundary-segment"
            />

            <UiMetadataList
              label="伴侣策略摘要"
              className="muse-meta-list"
              items={metadataItems}
            />

            <div className="muse-action-group" role="group" aria-label="快捷配置入口">
              <button type="button" className="muse-action-row" onClick={onOpenStyleStudio}>
                <span className="muse-action-row-icon"><Palette size={14} /></span>
                <span className="muse-action-row-label">调整说话风格与口吻</span>
                <ChevronRight size={14} className="muse-action-row-arrow" />
              </button>
              <button type="button" className="muse-action-row" onClick={onOpenSpace}>
                <span className="muse-action-row-icon"><Layers size={14} /></span>
                <span className="muse-action-row-label">打开动态与空间</span>
                <ChevronRight size={14} className="muse-action-row-arrow" />
              </button>
              <button type="button" className="muse-action-row" onClick={onOpenPreferences}>
                <span className="muse-action-row-icon"><ShieldCheck size={14} /></span>
                <span className="muse-action-row-label">打开连接器与全部设置</span>
                <ChevronRight size={14} className="muse-action-row-arrow" />
              </button>
            </div>
          </div>
        ) : null}

        {activeTab === 'identity' ? (
          <div key="tab-identity" className="muse-identity-panel muse-tab-pane-enter" role="tabpanel" aria-label="角色身份、人设与记忆">
            <div className="muse-identity-header-card">
              <div className="muse-identity-title-row">
                <strong>{personaName}</strong>
                {visualCard.library?.name ? (
                  <span className="muse-chip-subtle">{visualCard.library.name}</span>
                ) : null}
              </div>
              {currentPersona?.description ? (
                <p className="muse-identity-desc">{currentPersona.description}</p>
              ) : null}
              <button
                type="button"
                className="muse-identity-edit-bar"
                onClick={() => void openIdentityEditor()}
              >
                <Pencil size={13} />
                <span>{editingIdentity ? '收起编辑' : '编辑'}</span>
              </button>
            </div>

            {editingIdentity ? (
              <div className="muse-identity-editor">
                {identityMsg ? <p className="muse-identity-notice">{identityMsg}</p> : null}
                <label>
                  <span>角色名称</span>
                  <input
                    type="text"
                    value={draftName}
                    onChange={(e) => setDraftName(e.target.value)}
                    placeholder="角色名"
                  />
                </label>
                <label>
                  <span>角色简介</span>
                  <input
                    type="text"
                    value={draftDesc}
                    onChange={(e) => setDraftDesc(e.target.value)}
                    placeholder="一句话描述伴侣定位"
                  />
                </label>
                <label>
                  <span>人设 / 系统设定</span>
                  <textarea
                    rows={4}
                    value={draftPrompt}
                    onChange={(e) => setDraftPrompt(e.target.value)}
                    placeholder="性格、说话方式与相处边界…"
                  />
                </label>
                <div className="muse-identity-editor-ops">
                  <button
                    type="button"
                    className="muse-soft-pill-sm"
                    onClick={() => setEditingIdentity(false)}
                  >
                    取消
                  </button>
                  <button
                    type="button"
                    className="muse-primary-pill-sm"
                    disabled={savingIdentity}
                    onClick={() => void saveIdentity()}
                  >
                    {savingIdentity ? '保存中…' : '保存设定'}
                  </button>
                </div>
              </div>
            ) : null}

            {/* 绯红人设卡 + 宝石蓝记忆卡 1:1 丝绒双卡 */}
            <div className="muse-velvet-grid">
              <button
                type="button"
                className="muse-velvet-card is-crimson"
                onClick={() => void openIdentityEditor()}
                title="查看或修改角色人设与系统提示词"
              >
                <div className="muse-velvet-top">
                  <strong>人设</strong>
                  <small>请谨慎访问</small>
                </div>
                <div className="muse-velvet-bottom">
                  <span>{todayDate}</span>
                  <Heart size={13} fill="currentColor" opacity={0.8} />
                </div>
              </button>

              <button
                type="button"
                className="muse-velvet-card is-cobalt"
                onClick={onOpenMemories}
                title="查看与管理长期关系记忆"
              >
                <div className="muse-velvet-top">
                  <strong>记忆</strong>
                  <small>{memoryCount > 0 ? `已存 ${memoryCount} 条` : '请谨慎访问'}</small>
                </div>
                <div className="muse-velvet-bottom">
                  <span>{todayDate}</span>
                  <Heart size={13} fill="currentColor" opacity={0.8} />
                </div>
              </button>
            </div>
          </div>
        ) : null}
      </div>
    </div>
  );

  const panelBreathClass = !connected
    ? 'erdai-card-breath is-breath-alert'
    : isWorking
      ? 'erdai-card-breath is-breath-working'
      : 'erdai-card-breath is-breath-live';

  if (variant === 'sheet') {
    return <div className={`muse-inspector-sheet-wrap ${panelBreathClass}`}>{panelBody}</div>;
  }

  return (
    <aside className={`muse-inspector ${panelBreathClass}`} aria-label="角色形象卡与伴侣信息">
      {panelBody}
    </aside>
  );
});
