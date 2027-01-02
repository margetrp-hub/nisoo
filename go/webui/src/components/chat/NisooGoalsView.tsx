import { createDelayedLoading } from '@ai-design-system/effects';
import { WorkRecords, type WorkProps } from './WorkRecords';
import { UiEmptyState, UiPopconfirm, UiSkeleton, useToast } from '@ai-design-system/react';
import {
  Bell,
  Briefcase,
  Check,
  ChevronRight,
  Clock,
  Compass,
  DollarSign,
  Heart,
  MessageCircle,
  MoreHorizontal,
  Play,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
  Users,
  X,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { apiRequest, type Persona } from '../../lib/api';
import type { WorkspaceProject } from '../MaterialsHubView';
import type { CompanionReminderItem } from '../RemindersDialog';
import type { ExecutionReceiptItem } from './ExecutionReceiptCards';
import {
  NisooWorkFactoryBoard,
  WorkFactoryViewSwitch,
  type BoardWorkItemRecord,
} from './NisooWorkFactoryBoard';
import { pushUndoableToast } from '../ui';
import { DEFAULT_AVATAR_PERSONA_ID } from '../stage/avatarPackApi';

type WorkbenchGoal = {
  id: string;
  text: string;
  done: boolean;
  notePath: string;
  title: string;
};

type BridgeJobItem = {
  jobId: string;
  runner: string;
  mode: string;
  goal: string;
  status: string;
  branch?: string;
  planText?: string;
};

type CustomGoalItem = {
  id: string;
  title: string;
  description: string;
  category: string;
  done: boolean;
  createdAt: string;
};

type GoalCategoryDef = {
  id: 'health' | 'relationships' | 'finance' | 'career' | 'custom';
  label: string;
  placeholder: string;
  hintPlaceholder: string;
};

const GOAL_CATEGORIES: readonly GoalCategoryDef[] = [
  {
    id: 'health',
    label: '健康',
    placeholder: '例如：每天 23:30 前放下手机休息、保持规律饮水',
    hintPlaceholder: '写下你的节奏或期待如何提醒你…',
  },
  {
    id: 'relationships',
    label: '人际关系',
    placeholder: '例如：每周和家人通话一次、重要纪念日提前准备',
    hintPlaceholder: '记录你在意的人和相处约定…',
  },
  {
    id: 'finance',
    label: '金融',
    placeholder: '例如：每月复盘开支与储蓄目标、整理订阅账单',
    hintPlaceholder: '预算上限、提醒周期或观察指标…',
  },
  {
    id: 'career',
    label: '职业',
    placeholder: '例如：本周完成关键模块交付、每天梳理技术沉淀',
    hintPlaceholder: '阶段里程碑、关键产物或追踪指标…',
  },
  {
    id: 'custom',
    label: '自定义目标',
    placeholder: '例如：每天完成一次晚间复盘',
    hintPlaceholder: '补充背景或需要协助的细节…',
  },
] as const;

const CUSTOM_GOALS_KEY = 'nisoo:custom-goals:v1';
const CUSTOM_GOALS_MIGRATED_KEY = 'nisoo:custom-goals-migrated:v1';
const COMPLETED_SYNCED_KEY = 'nisoo:goal-done-overrides:v1';

type ApiGoalRecord = {
  id: string;
  title: string;
  category: string;
  note?: string;
  done: boolean;
  createdAt: string;
};

function apiGoalToCustom(g: ApiGoalRecord): CustomGoalItem {
  const catMap: Record<string, string> = {
    health: '健康',
    learning: '学习',
    relationship: '关系',
    finance: '财务',
    career: '职业',
    custom: '自定义目标',
  };
  return {
    id: g.id,
    title: g.title,
    description: g.note || `${catMap[g.category] || g.category || '目标'}追踪`,
    category: catMap[g.category] || g.category || '自定义目标',
    done: Boolean(g.done),
    createdAt: g.createdAt || new Date().toISOString(),
  };
}

function labelToGoalCategoryId(label: string): string {
  switch (label) {
    case '健康': return 'health';
    case '学习': return 'learning';
    case '关系': return 'relationship';
    case '财务': return 'finance';
    case '职业': return 'career';
    default: return 'custom';
  }
}

function readCustomGoals(): CustomGoalItem[] {
  try {
    if (typeof window !== 'undefined') {
      const raw = window.localStorage.getItem(CUSTOM_GOALS_KEY);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) return parsed as CustomGoalItem[];
      }
    }
  } catch {
    // 忽略本地存储异常
  }
  return [];
}

function writeCustomGoals(items: CustomGoalItem[]) {
  try {
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(CUSTOM_GOALS_KEY, JSON.stringify(items));
    }
  } catch {
    // 忽略写入异常
  }
}

function readDoneOverrides(): Record<string, boolean> {
  try {
    if (typeof window !== 'undefined') {
      const raw = window.localStorage.getItem(COMPLETED_SYNCED_KEY);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (parsed && typeof parsed === 'object') return parsed as Record<string, boolean>;
      }
    }
  } catch {
    // 忽略异常
  }
  return {};
}

function formatTriggerTime(raw: string): string {
  const dt = new Date(raw);
  if (Number.isNaN(dt.getTime())) return raw;
  return dt.toLocaleString('zh-CN', {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function categoryIcon(id: GoalCategoryDef['id']) {
  switch (id) {
    case 'health':
      return <Heart size={16} strokeWidth={1.85} />;
    case 'relationships':
      return <Users size={16} strokeWidth={1.85} />;
    case 'finance':
      return <DollarSign size={16} strokeWidth={1.85} />;
    case 'career':
      return <Briefcase size={16} strokeWidth={1.85} />;
    default:
      return <Compass size={16} strokeWidth={1.85} />;
  }
}

export const NisooGoalsView = memo(function NisooGoalsView({
  personaId,
  personaName,
  personas = [],
  projects = [],
  activeProjectId = '',
  nativeAssistantOptions = [],
  onDiscussInChat,
  onOpenReminders,
  onOpenSpaceGoals,
  onOpenSession,
  onChatWithPartner,
  onStartDirectEngine,
  onSelectProject,
  onQuickCreateProject,
  onOpenMemories,
  ...workProps
}: WorkProps & {
  personaId: string;
  personaName: string;
  personas?: Persona[];
  projects?: WorkspaceProject[];
  activeProjectId?: string;
  nativeAssistantOptions?: Array<{ id: string; label: string; hint?: string }>;
  onDiscussInChat: (promptText: string) => void;
  onOpenReminders: () => void;
  onOpenSpaceGoals?: () => void;
  onOpenSession?: (sessionId: string) => Promise<void> | void;
  onChatWithPartner?: (personaId: string) => Promise<void> | void;
  onStartDirectEngine?: (engineId: string) => Promise<void> | void;
  onSelectProject?: (projectId: string) => void;
  onQuickCreateProject?: (name: string) => Promise<void> | void;
  onOpenMemories?: () => void;
}) {
  const toast = useToast();
  const [viewMode, setViewMode] = useState<'kanban' | 'map' | 'list'>('kanban');
  const [boardRefreshKey, setBoardRefreshKey] = useState(0);
  const [loading, setLoading] = useState(true);
  const [showSkeleton, setShowSkeleton] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [showCompleted, setShowCompleted] = useState(false);

  const [workbenchGoals, setWorkbenchGoals] = useState<WorkbenchGoal[]>([]);
  const [bridgeJobs, setBridgeJobs] = useState<BridgeJobItem[]>([]);
  const [workItems, setWorkItems] = useState<BoardWorkItemRecord[]>([]);
  const [pendingApprovals, setPendingApprovals] = useState<ExecutionReceiptItem[]>([]);
  const [reminders, setReminders] = useState<CompanionReminderItem[]>([]);
  const [customGoals, setCustomGoals] = useState<CustomGoalItem[]>(readCustomGoals);
  const [doneOverrides, setDoneOverrides] = useState<Record<string, boolean>>(readDoneOverrides);

  const [activeCategory, setActiveCategory] = useState<GoalCategoryDef | null>(null);
  const [draftTitle, setDraftTitle] = useState('');
  const [draftDesc, setDraftDesc] = useState('');
  const [alsoRemindDaily, setAlsoRemindDaily] = useState(false);
  const [dailyTime, setDailyTime] = useState('21:00');
  const [alsoSaveToSpace, setAlsoSaveToSpace] = useState(true);
  const [creating, setCreating] = useState(false);
  const [busyId, setBusyId] = useState('');

  const menuRef = useRef<HTMLDivElement | null>(null);
  const titleInputRef = useRef<HTMLInputElement | null>(null);
  const loadAbortRef = useRef<AbortController | null>(null);
  const focusTimerRef = useRef<number | null>(null);
  const mountedRef = useRef(true);
  const pendingReminderDeletesRef = useRef<Map<string, { commitNow: () => void }>>(new Map());

  useEffect(() => {
    const delayed = createDelayedLoading({ delayMs: 160, minDurationMs: 280, onChange: setShowSkeleton });
    delayed.setLoading(loading);
    return () => delayed.destroy();
  }, [loading]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      loadAbortRef.current?.abort();
      const map = pendingReminderDeletesRef.current;
      if (map.size) {
        const entries = Array.from(map.values());
        map.clear();
        for (const entry of entries) entry.commitNow();
      }
      if (focusTimerRef.current !== null) {
        window.clearTimeout(focusTimerRef.current);
        focusTimerRef.current = null;
      }
    };
  }, []);

  useEffect(() => {
    if (!menuOpen) return;
    const onPointerDown = (ev: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(ev.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') setMenuOpen(false);
    };
    window.addEventListener('pointerdown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [menuOpen]);

  const loadData = useCallback(
    async (silent = false) => {
      loadAbortRef.current?.abort();
      const controller = new AbortController();
      loadAbortRef.current = controller;
      if (silent) {
        setRefreshing(true);
      } else {
        setLoading(true);
      }
      const pid = encodeURIComponent(personaId || DEFAULT_AVATAR_PERSONA_ID);
      try {
        const [ovRes, remRes, bridgeRes, workRes, goalsRes] = await Promise.allSettled([
          apiRequest<{ goals?: WorkbenchGoal[] }>('/api/v1/workbench/overview', { signal: controller.signal }),
          apiRequest<{ items?: CompanionReminderItem[] }>(`/api/v1/companion/reminders?personaId=${pid}`, {
            signal: controller.signal,
          }),
          apiRequest<{ configured?: boolean; jobsRaw?: { jobs?: BridgeJobItem[] } }>(
            '/api/v1/workbench/bridge-jobs',
            { signal: controller.signal },
          ),
          apiRequest<{
            items?: BoardWorkItemRecord[];
            pendingApprovals?: ExecutionReceiptItem[];
          }>('/api/v1/work-items', { signal: controller.signal }),
          apiRequest<{ items?: ApiGoalRecord[] }>('/api/v1/goals', { signal: controller.signal }),
        ]);
        if (controller.signal.aborted || !mountedRef.current) return;

        if (goalsRes.status === 'fulfilled' && Array.isArray(goalsRes.value?.items)) {
          let serverItems = goalsRes.value.items.map(apiGoalToCustom);
          // One-time silent migration of legacy localStorage custom goals into SQLite (and brain_sync)
          try {
            if (!window.localStorage.getItem(CUSTOM_GOALS_MIGRATED_KEY)) {
              const legacy = readCustomGoals();
              const missing = legacy.filter((g) => !serverItems.some((s) => s.id === g.id));
              if (missing.length > 0) {
                const migrated = await apiRequest<{ items?: ApiGoalRecord[] }>('/api/v1/goals', {
                  method: 'POST',
                  body: JSON.stringify({
                    items: missing.map((g) => ({
                      id: g.id,
                      title: g.title,
                      category: labelToGoalCategoryId(g.category),
                      note: g.description,
                      done: g.done,
                      personaId,
                      createdAt: g.createdAt,
                    })),
                  }),
                }).catch(() => null);
                if (migrated?.items?.length) {
                  serverItems = [...migrated.items.map(apiGoalToCustom), ...serverItems];
                }
              }
              window.localStorage.setItem(CUSTOM_GOALS_MIGRATED_KEY, '1');
            }
          } catch {
            // ignore storage errors
          }
          setCustomGoals(serverItems);
          writeCustomGoals(serverItems);
        }

        if (ovRes.status === 'fulfilled' && Array.isArray(ovRes.value?.goals)) {
          setWorkbenchGoals(ovRes.value.goals);
        } else {
          setWorkbenchGoals([]);
        }

        if (remRes.status === 'fulfilled' && Array.isArray(remRes.value?.items)) {
          setReminders(remRes.value.items);
        } else {
          setReminders([]);
        }

        if (bridgeRes.status === 'fulfilled' && Array.isArray(bridgeRes.value?.jobsRaw?.jobs)) {
          setBridgeJobs(bridgeRes.value.jobsRaw.jobs);
        } else {
          setBridgeJobs([]);
        }

        if (workRes.status === 'fulfilled') {
          setWorkItems(Array.isArray(workRes.value?.items) ? workRes.value.items : []);
          setPendingApprovals(Array.isArray(workRes.value?.pendingApprovals) ? workRes.value.pendingApprovals : []);
        } else {
          setWorkItems([]);
          setPendingApprovals([]);
        }
        setBoardRefreshKey((k) => k + 1);
      } finally {
        if (!controller.signal.aborted && mountedRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [personaId],
  );

  useEffect(() => {
    void loadData(false);
    return () => {
      loadAbortRef.current?.abort();
    };
  }, [loadData]);

  const toggleOverride = (key: string, currentDone: boolean) => {
    const nextDone = !currentDone;
    const next = { ...doneOverrides, [key]: nextDone };
    setDoneOverrides(next);
    try {
      window.localStorage.setItem(COMPLETED_SYNCED_KEY, JSON.stringify(next));
    } catch {
      // 忽略异常
    }
    toast.notify({
      tone: 'info',
      title: nextDone ? '已在本机标为完成' : '已恢复追踪状态',
      description: '空间原笔记保留留档，不会直接改写磁盘 Markdown 文件。',
    });
  };

  const toggleReminderStatus = async (id: string, currentDone: boolean) => {
    const prevStatus = currentDone ? 'done' : 'pending';
    const nextStatus = currentDone ? 'pending' : 'done';
    setReminders((prev) => prev.map((r) => (r.id === id ? { ...r, status: nextStatus } : r)));
    try {
      await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, {
        method: 'PUT',
        body: JSON.stringify({ status: nextStatus }),
      });
      toast.notify({
        tone: 'success',
        title: nextStatus === 'done' ? '已标为完成并暂停提醒' : '已恢复定时追踪',
        duration: 2400,
      });
    } catch (err) {
      setReminders((prev) => prev.map((r) => (r.id === id ? { ...r, status: prevStatus } : r)));
      toast.notify({
        tone: 'danger',
        title: '更新提醒状态失败',
        description: err instanceof Error ? err.message : '请稍后再试',
      });
    }
  };

  const toggleCustomGoal = (id: string) => {
    const target = customGoals.find((item) => item.id === id);
    if (!target) return;
    const nextDone = !target.done;
    const next = customGoals.map((item) => (item.id === id ? { ...item, done: nextDone } : item));
    setCustomGoals(next);
    writeCustomGoals(next);
    void apiRequest(`/api/v1/goals/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify({ done: nextDone }),
    }).catch(() => {
      setCustomGoals(customGoals);
      writeCustomGoals(customGoals);
    });
  };

  const removeCustomGoal = (id: string) => {
    const prevIndex = customGoals.findIndex((item) => item.id === id);
    if (prevIndex < 0) return;
    const removed = customGoals[prevIndex];
    const next = customGoals.filter((item) => item.id !== id);
    setCustomGoals(next);
    writeCustomGoals(next);
    void apiRequest(`/api/v1/goals/${encodeURIComponent(id)}`, { method: 'DELETE' }).catch(() => {});
    pushUndoableToast(toast, {
      title: '已移除目标条目',
      description: removed.title,
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        setCustomGoals((cur) => {
          if (cur.some((item) => item.id === removed.id)) return cur;
          const restored = [...cur];
          restored.splice(Math.min(prevIndex, restored.length), 0, removed);
          writeCustomGoals(restored);
          return restored;
        });
        void apiRequest('/api/v1/goals', {
          method: 'POST',
          body: JSON.stringify({
            id: removed.id,
            title: removed.title,
            category: labelToGoalCategoryId(removed.category),
            note: removed.description,
            done: removed.done,
            personaId,
            createdAt: removed.createdAt,
          }),
        }).catch(() => {});
      },
    });
  };

  const triggerReminderNow = async (id: string) => {
    setBusyId(id);
    try {
      await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}/trigger`, { method: 'POST' });
      toast.notify({ tone: 'success', title: '已立即提醒并推送到对话' });
      await loadData(true);
    } catch (err) {
      toast.notify({
        tone: 'danger',
        title: '触发提醒失败',
        description: err instanceof Error ? err.message : '请稍后再试',
      });
    } finally {
      setBusyId('');
    }
  };

  const deleteReminder = (id: string) => {
    const prevIndex = reminders.findIndex((r) => r.id === id);
    if (prevIndex < 0) return;
    const target = reminders[prevIndex];
    setReminders((prev) => prev.filter((r) => r.id !== id));

    const restore = () => {
      setReminders((prev) => {
        if (prev.some((r) => r.id === id)) return prev;
        const restored = [...prev];
        restored.splice(Math.min(prevIndex, restored.length), 0, target);
        return restored;
      });
    };

    const handle = pushUndoableToast(toast, {
      title: '已移除定时追踪',
      description: target.title || target.message,
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        pendingReminderDeletesRef.current.delete(id);
        restore();
      },
      onCommit: async () => {
        pendingReminderDeletesRef.current.delete(id);
        await apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, { method: 'DELETE' });
      },
      onCommitError: (err) => {
        restore();
        toast.notify({
          tone: 'danger',
          title: '移除失败',
          description: err instanceof Error ? err.message : '请稍后再试',
        });
      },
    });

    pendingReminderDeletesRef.current.set(id, {
      commitNow: () => {
        handle.cancel();
        void apiRequest(`/api/v1/companion/reminders/${encodeURIComponent(id)}`, { method: 'DELETE' }).catch(() => {});
      },
    });
  };

  const handleApproveBridge = async (jobId: string, allow: boolean) => {
    setBusyId(jobId);
    try {
      await apiRequest('/api/v1/workbench/bridge-approve', {
        method: 'POST',
        body: JSON.stringify({
          jobId,
          allow,
          note: allow ? '在目标页批准执行' : '在目标页暂不执行',
        }),
      });
      toast.notify({ tone: 'success', title: allow ? '已批准任务继续推进' : '已驳回该任务' });
      await loadData(true);
    } catch (err) {
      toast.notify({
        tone: 'danger',
        title: '处理审批失败',
        description: err instanceof Error ? err.message : '请稍后再试',
      });
    } finally {
      setBusyId('');
    }
  };

  const openCategoryEditor = (cat: GoalCategoryDef) => {
    setActiveCategory(cat);
    setDraftTitle('');
    setDraftDesc('');
    if (focusTimerRef.current !== null) {
      window.clearTimeout(focusTimerRef.current);
    }
    focusTimerRef.current = window.setTimeout(() => {
      focusTimerRef.current = null;
      titleInputRef.current?.focus();
    }, 40);
  };

  const handleCreateGoal = async (e: React.FormEvent) => {
    e.preventDefault();
    const cleanTitle = draftTitle.trim();
    if (!cleanTitle || !activeCategory) return;
    setCreating(true);
    const cleanDesc = draftDesc.trim();
    try {
      const newGoal: CustomGoalItem = {
        id: `custom-${Date.now()}`,
        title: cleanTitle,
        description: cleanDesc || `${activeCategory.label}追踪 · 由${personaName || '伙伴'}持续跟进`,
        category: activeCategory.label,
        done: false,
        createdAt: new Date().toISOString(),
      };
      const nextCustom = [newGoal, ...customGoals];
      setCustomGoals(nextCustom);
      writeCustomGoals(nextCustom);

      const followups: Array<Promise<unknown>> = [
        apiRequest('/api/v1/goals', {
          method: 'POST',
          body: JSON.stringify({
            id: newGoal.id,
            title: newGoal.title,
            category: activeCategory.id,
            note: newGoal.description,
            done: false,
            personaId,
            createdAt: newGoal.createdAt,
          }),
        }),
      ];
      if (alsoSaveToSpace) {
        followups.push(
          apiRequest('/api/v1/workbench/notes', {
            method: 'POST',
            body: JSON.stringify({
              title: cleanTitle,
              content: `- [ ] ${cleanTitle}\n\n分类：${activeCategory.label}\n${cleanDesc ? `\n说明：${cleanDesc}` : ''}`,
              bucket: 'goals',
              tags: ['目标', activeCategory.label],
            }),
          }),
        );
      }

      if (alsoRemindDaily) {
        followups.push(
          apiRequest('/api/v1/companion/reminders', {
            method: 'POST',
            body: JSON.stringify({
              title: cleanTitle,
              message: cleanDesc || `目标提醒：别忘了推进「${cleanTitle}」`,
              personaId,
              quietRespect: true,
              dailyTime,
              repeatRule: 'daily',
            }),
          }),
        );
      }
      if (followups.length > 0) {
        await Promise.allSettled(followups);
      }

      toast.notify({
        tone: 'success',
        title: '已加入追踪目标',
        description: alsoRemindDaily ? `将在每天 ${dailyTime} 主动提醒你。` : '可在上方列表中随时勾选进度或带入对话拆解。',
      });
      setActiveCategory(null);
      setDraftTitle('');
      setDraftDesc('');
      await loadData(true);
    } finally {
      setCreating(false);
    }
  };

  const pendingBridgeJobs = useMemo(
    () => bridgeJobs.filter((j) => j.status === 'awaiting_approval' || j.status === 'running' || j.status === 'queued'),
    [bridgeJobs],
  );

  type UnifiedGoalRow = {
    key: string;
    kind: 'custom' | 'reminder' | 'note';
    rawId: string;
    title: string;
    subtitle: string;
    badge?: string;
    done: boolean;
  };

  const unifiedRows = useMemo<UnifiedGoalRow[]>(() => {
    const list: UnifiedGoalRow[] = [];

    for (const item of customGoals) {
      list.push({
        key: item.id,
        kind: 'custom',
        rawId: item.id,
        title: item.title,
        subtitle: item.description,
        badge: item.category,
        done: item.done,
      });
    }

    for (const rem of reminders) {
      const done = rem.status !== 'pending';
      list.push({
        key: `rem-${rem.id}`,
        kind: 'reminder',
        rawId: rem.id,
        title: rem.title || rem.message,
        subtitle:
          rem.message && rem.message !== rem.title
            ? `${rem.message} · ${rem.repeatRule === 'daily' ? '每天 · ' : ''}${formatTriggerTime(rem.triggerAt)}`
            : `${rem.repeatRule === 'daily' ? '每天定期追踪 · ' : '定时跟进 · '}${formatTriggerTime(rem.triggerAt)}`,
        badge: rem.repeatRule === 'daily' ? '每日提醒' : '定时追踪',
        done,
      });
    }

    for (const g of workbenchGoals) {
      const key = `wb-${g.id || g.text}`;
      const done = key in doneOverrides ? doneOverrides[key] : g.done;
      list.push({
        key,
        kind: 'note',
        rawId: g.id || g.text,
        title: g.text,
        subtitle: `源自空间笔记《${g.title}》（${g.notePath}）`,
        badge: '空间笔记',
        done,
      });
    }

    return showCompleted ? list : list.filter((row) => !row.done);
  }, [customGoals, doneOverrides, reminders, showCompleted, workbenchGoals]);

  const activeCount = useMemo(() => {
    const activeCustom = customGoals.filter((c) => !c.done).length;
    const activeRem = reminders.filter((r) => r.status === 'pending').length;
    const activeWb = workbenchGoals.filter((g) => {
      const key = `wb-${g.id || g.text}`;
      return !(key in doneOverrides ? doneOverrides[key] : g.done);
    }).length;
    return activeCustom + activeRem + activeWb + pendingBridgeJobs.length;
  }, [customGoals, doneOverrides, pendingBridgeJobs.length, reminders, workbenchGoals]);

  const plannedBoardItems = useMemo(
    () =>
      unifiedRows
        .filter((r) => !r.done)
        .map((r) => ({
          key: r.key,
          title: r.title,
          subtitle: r.subtitle,
          badge: r.badge,
        })),
    [unifiedRows],
  );

  const isWideBoard = viewMode === 'kanban' || viewMode === 'map';

  return (
    <div className={`nisoo-goals-page${isWideBoard ? ' is-wide-board' : ''}`}>
      <div className={`nisoo-goals-container${isWideBoard ? ' is-wide-board' : ''}`}>
        <header className="nisoo-goals-header">
          <div className="nisoo-goals-title-wrap">
            <h1>{viewMode === 'map' ? '总览' : viewMode === 'kanban' ? '看板' : '目标'}</h1>
            {activeCount > 0 ? (
              <span className="nisoo-goals-count-pill tabular-nums">{activeCount} 项追踪中</span>
            ) : null}
          </div>

          <div className="nisoo-goals-header-right">
            <WorkFactoryViewSwitch value={viewMode} onChange={setViewMode} />
            <div className="nisoo-goals-menu-wrap" ref={menuRef}>
            <button
              type="button"
              className={`nisoo-goals-more-btn${menuOpen ? ' is-open' : ''}`}
              onClick={() => setMenuOpen((v) => !v)}
              aria-label="目标更多操作"
              aria-expanded={menuOpen}
              title="目标菜单"
            >
              <MoreHorizontal size={18} />
            </button>

            {menuOpen ? (
              <div className="nisoo-goals-menu" role="menu" aria-label="目标操作菜单">
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    setViewMode('list');
                    openCategoryEditor(GOAL_CATEGORIES[4]);
                  }}
                >
                  <Plus size={14} />
                  <span>新建自定义目标</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    setShowCompleted((v) => !v);
                  }}
                >
                  <Check size={14} />
                  <span>{showCompleted ? '隐藏已完成目标' : '显示已完成目标'}</span>
                </button>
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    onOpenReminders();
                  }}
                >
                  <Bell size={14} />
                  <span>管理定时提醒</span>
                </button>
                {onOpenSpaceGoals ? (
                  <button
                    type="button"
                    role="menuitem"
                    onClick={() => {
                      setMenuOpen(false);
                      onOpenSpaceGoals();
                    }}
                  >
                    <Compass size={14} />
                    <span>打开项目</span>
                  </button>
                ) : null}
                <button
                  type="button"
                  role="menuitem"
                  onClick={() => {
                    setMenuOpen(false);
                    void loadData(true);
                  }}
                >
                  <RefreshCw size={14} className={refreshing ? 'spin' : ''} />
                  <span>刷新同步</span>
                </button>
              </div>
            ) : null}
            </div>
          </div>
        </header>

        {viewMode !== 'list' ? (
          <NisooWorkFactoryBoard
            mode={viewMode}
            personaId={personaId}
            personaName={personaName}
            personas={personas}
            projects={projects}
            activeProjectId={activeProjectId}
            nativeAssistantOptions={nativeAssistantOptions}
            plannedItems={plannedBoardItems}
            bridgeJobs={pendingBridgeJobs}
            workItems={workItems}
            pendingApprovals={pendingApprovals}
            refreshKey={boardRefreshKey}
            onSwitchMode={setViewMode}
            onRefresh={() => loadData(true)}
            onOpenNewGoal={() => {
              setViewMode('list');
              openCategoryEditor(GOAL_CATEGORIES[4]);
            }}
            onDiscussInChat={onDiscussInChat}
            onApproveBridge={handleApproveBridge}
            onOpenSession={onOpenSession}
            onChatWithPartner={onChatWithPartner}
            onStartDirectEngine={onStartDirectEngine}
            onSelectProject={onSelectProject}
            onQuickCreateProject={onQuickCreateProject}
            onOpenMemories={onOpenMemories}
          />
        ) : (
          <>
        <WorkRecords {...workProps} />

        {/* 1. 追踪分栏（绿色呼吸灯状态提醒） */}
        <section className="nisoo-goals-section" aria-label="正在追踪的目标">
          <div className="nisoo-tracking-heading">
            <span className="nisoo-breath-dot is-live" aria-hidden="true" />
            <span>追踪中</span>
          </div>

          {loading ? (
            showSkeleton ? (
              <div className="nisoo-goals-skeleton-list" aria-busy="true" aria-label="加载目标列表">
                <UiSkeleton lines={2} />
                <UiSkeleton lines={2} />
                <UiSkeleton lines={2} />
              </div>
            ) : null
          ) : (
            <>
              {pendingBridgeJobs.length > 0 ? (
                <div className="nisoo-goals-bridge-stack">
                  {pendingBridgeJobs.map((job) => {
                    const awaiting = job.status === 'awaiting_approval';
                    return (
                      <div
                        key={job.jobId}
                        className={`nisoo-goal-bridge-card nisoo-card-breath ${awaiting ? 'is-breath-attention' : 'is-breath-working'}`}
                      >
                        <div className="nisoo-goal-bridge-head">
                          <span className={`nisoo-breath-dot ${awaiting ? 'is-attention' : 'is-working'}`} aria-hidden="true" />
                          <ShieldAlert size={14} />
                          <strong>[{job.runner}] {awaiting ? '等待你确认执行' : '正在推进开发任务'}</strong>
                          {job.branch ? <small>{job.branch}</small> : null}
                        </div>
                        <p>{job.goal}</p>
                        {awaiting ? (
                          <div className="nisoo-goal-bridge-ops">
                            <button
                              type="button"
                              className="nisoo-goal-btn-primary"
                              disabled={busyId === job.jobId}
                              onClick={() => void handleApproveBridge(job.jobId, true)}
                            >
                              <Check size={13} /> 批准继续
                            </button>
                            <button
                              type="button"
                              className="nisoo-goal-btn-ghost"
                              disabled={busyId === job.jobId}
                              onClick={() => void handleApproveBridge(job.jobId, false)}
                            >
                              暂不执行
                            </button>
                          </div>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              ) : null}

              {unifiedRows.length === 0 && pendingBridgeJobs.length === 0 ? (
                <UiEmptyState
                  illustration="empty"
                  title="还没有正在追踪的目标"
                  description={`从下方挑一个关注方向，或让${personaName || '伙伴'}帮你拆解小目标。`}
                >
                  <button
                    type="button"
                    className="nisoo-goal-btn-ghost"
                    onClick={() => onDiscussInChat('帮我梳理并制定本周几个容易坚持的小目标吧')}
                  >
                    <MessageCircle size={13} /> 和{personaName || '伙伴'}一起定目标
                  </button>
                </UiEmptyState>
              ) : (
                <ul className="nisoo-tracking-list">
                  {unifiedRows.map((row, idx) => (
                    <li
                      key={row.key}
                      className={`nisoo-tracking-item${row.done ? ' is-done' : ''}`}
                      style={{ '--stagger': Math.min(idx, 10) } as React.CSSProperties}
                    >
                      <button
                        type="button"
                        role="checkbox"
                        aria-checked={row.done}
                        disabled={busyId === row.rawId}
                        className={`nisoo-goal-checkbox${row.done ? ' is-checked' : ''}`}
                        onClick={() => {
                          if (row.kind === 'custom') {
                            toggleCustomGoal(row.rawId);
                          } else if (row.kind === 'note') {
                            toggleOverride(row.key, row.done);
                          } else if (row.kind === 'reminder') {
                            void toggleReminderStatus(row.rawId, row.done);
                          }
                        }}
                        title={
                          row.kind === 'reminder'
                            ? row.done
                              ? '恢复此定时追踪'
                              : '标为已完成并暂停提醒'
                            : row.done
                              ? '标为进行中'
                              : '标为已完成'
                        }
                        aria-label={`切换目标「${row.title}」完成状态`}
                      >
                        {row.done ? <Check size={11} strokeWidth={2.8} /> : null}
                      </button>

                      <div className="nisoo-tracking-copy">
                        <div className="nisoo-tracking-title-row">
                          <strong>{row.title}</strong>
                          {row.badge ? <span className="nisoo-goal-tag">{row.badge}</span> : null}
                        </div>
                        <p>{row.subtitle}</p>
                      </div>

                      <div className="nisoo-tracking-actions">
                        <button
                          type="button"
                          className="nisoo-tracking-op"
                          onClick={() => onDiscussInChat(`帮我跟进或拆解这个目标：「${row.title}」${row.subtitle ? `（${row.subtitle}）` : ''}`)}
                          title="带入对话推进这一项"
                          aria-label="带入对话推进这一项"
                        >
                          <MessageCircle size={14} />
                        </button>
                        {row.kind === 'reminder' && !row.done ? (
                          <button
                            type="button"
                            className="nisoo-tracking-op"
                            disabled={busyId === row.rawId}
                            onClick={() => void triggerReminderNow(row.rawId)}
                            title="立即提醒我一次"
                            aria-label="立即提醒我一次"
                          >
                            <Play size={13} />
                          </button>
                        ) : null}
                        {(row.kind === 'custom' || row.kind === 'reminder') ? (
                          <UiPopconfirm
                            tone="danger"
                            title={row.kind === 'custom' ? '删除这条目标？' : '移除这条定时提醒？'}
                            description="移除后可在数秒内通过底部提示撤销。"
                            confirmLabel="移除"
                            cancelLabel="取消"
                            disabled={busyId === row.rawId}
                            onConfirm={() => {
                              if (row.kind === 'custom') {
                                removeCustomGoal(row.rawId);
                              } else {
                                void deleteReminder(row.rawId);
                              }
                            }}
                            trigger={
                              <button
                                type="button"
                                className="nisoo-tracking-op is-danger"
                                disabled={busyId === row.rawId}
                                title="移除此条目"
                                aria-label="移除此条目"
                              >
                                <Trash2 size={13} />
                              </button>
                            }
                          />
                        ) : null}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </section>

        {/* 内联目标创建卡片（顶部呼吸灯提示） */}
        {activeCategory ? (
          <form
            className="nisoo-goal-composer nisoo-card-breath is-breath-working"
            onSubmit={(e) => void handleCreateGoal(e)}
          >
            <div className="nisoo-goal-composer-head">
              <div className="nisoo-goal-composer-title">
                {categoryIcon(activeCategory.id)}
                <strong>新建「{activeCategory.label}」目标</strong>
              </div>
              <button
                type="button"
                className="nisoo-icon-circle-sm"
                onClick={() => setActiveCategory(null)}
                aria-label="关闭新建表单"
              >
                <X size={15} />
              </button>
            </div>

            <input
              ref={titleInputRef}
              type="text"
              className="nisoo-goal-input"
              value={draftTitle}
              onChange={(e) => setDraftTitle(e.target.value)}
              placeholder={activeCategory.placeholder}
              required
            />
            <textarea
              rows={2}
              className="nisoo-goal-textarea"
              value={draftDesc}
              onChange={(e) => setDraftDesc(e.target.value)}
              placeholder={activeCategory.hintPlaceholder}
            />

            <div className="nisoo-goal-composer-options">
              <label className="nisoo-goal-check-opt">
                <input
                  type="checkbox"
                  checked={alsoRemindDaily}
                  onChange={(e) => setAlsoRemindDaily(e.target.checked)}
                />
                <Clock size={13} />
                <span>每天定时提醒</span>
                {alsoRemindDaily ? (
                  <input
                    type="time"
                    value={dailyTime}
                    onChange={(e) => setDailyTime(e.target.value)}
                    className="nisoo-goal-time-input"
                    aria-label="每日提醒时间"
                  />
                ) : null}
              </label>

              <label className="nisoo-goal-check-opt">
                <input
                  type="checkbox"
                  checked={alsoSaveToSpace}
                  onChange={(e) => setAlsoSaveToSpace(e.target.checked)}
                />
                <span>同步写入动态与空间</span>
              </label>
            </div>

            <div className="nisoo-goal-composer-footer">
              <button
                type="button"
                className="nisoo-goal-btn-ghost"
                disabled={!draftTitle.trim()}
                onClick={() => {
                  const title = draftTitle.trim();
                  if (!title) return;
                  onDiscussInChat(`请帮我制定一个「${activeCategory.label}」目标计划：${title}${draftDesc.trim() ? `（补充：${draftDesc.trim()}）` : ''}`);
                }}
              >
                <Compass size={13} /> 让{personaName || '伙伴'}帮我拆解
              </button>

              <div className="nisoo-goal-composer-submit">
                <button
                  type="button"
                  className="nisoo-goal-btn-ghost"
                  onClick={() => setActiveCategory(null)}
                >
                  取消
                </button>
                <button
                  type="submit"
                  className="nisoo-goal-btn-primary"
                  disabled={creating || !draftTitle.trim()}
                >
                  <Plus size={13} /> {creating ? '保存中…' : '加入追踪'}
                </button>
              </div>
            </div>
          </form>
        ) : null}

        {/* 2. 创建目标分类入口（1:1 学习 Muse 列表） */}
        <section className="nisoo-goals-section nisoo-goals-create-section" aria-label="创建目标">
          <h2 className="nisoo-create-heading">创建目标</h2>
          <div className="nisoo-create-category-list">
            {GOAL_CATEGORIES.map((cat) => {
              const selected = activeCategory?.id === cat.id;
              return (
                <button
                  key={cat.id}
                  type="button"
                  className={`nisoo-create-category-row${selected ? ' is-selected' : ''}`}
                  onClick={() => openCategoryEditor(cat)}
                >
                  <span className="nisoo-create-category-left">
                    <span className="nisoo-create-category-icon">{categoryIcon(cat.id)}</span>
                    <span>{cat.label}</span>
                  </span>
                  <ChevronRight size={16} className="nisoo-create-category-arrow" aria-hidden="true" />
                </button>
              );
            })}
          </div>
        </section>
          </>
        )}
      </div>
    </div>
  );
});
