import { UiEmptyState, UiPopconfirm } from '@ai-design-system/react';
import type { DesktopAutonomyMode } from '@ai-design-system/tokens/desktop-shell';
import {
  Check,
  CheckCheck,
  ChevronDown,
  ChevronRight,
  FileText,
  FolderInput,
  FolderKanban,
  FolderPlus,
  GitFork,
  Pencil,
  Pin,
  Plus,
  Search,
  SquarePen,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useState } from 'react';
import { apiRequest, type Persona } from '../../lib/api';
import type { WorkspaceProject } from '../MaterialsHubView';
import { useMultiSessionStatuses } from './multiSessionStore';
import type { CompanionSession, MuseWorkspaceTab, NisooShellMode } from './types';

type SidebarProjectDoc = {
  path: string;
  title: string;
  sizeBytes: number;
  updatedAt: string;
};

function startOfDayTs(ts: number): number {
  const d = new Date(ts);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

type SidebarWorkItem = {
  id: string;
  target: string;
  goal: string;
  state: string;
  sessionId?: string;
  workSessionId?: string;
  summary?: string;
  createdAt?: string;
  updatedAt?: string;
};

type SidebarPendingApproval = {
  id: string;
  sessionId?: string;
  workId?: string;
  source?: string;
  kind?: string;
  state?: string;
  payload?: Record<string, unknown>;
};

function formatCompactElapsed(raw?: string): string {
  if (!raw) return '刚刚';
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return '';
  const diffMin = Math.max(0, Math.floor((Date.now() - ts) / 60000));
  if (diffMin < 1) return '<1m';
  if (diffMin < 60) return `${diffMin}m`;
  const h = Math.floor(diffMin / 60);
  const m = diffMin % 60;
  if (h < 24) return m > 0 ? `${h}h ${m}m` : `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

function formatSessionStamp(raw?: string): string {
  if (!raw) return '';
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return '';
  const now = Date.now();
  const today0 = startOfDayTs(now);
  const yest0 = today0 - 86400000;
  if (ts >= today0) {
    const mins = Math.max(0, Math.floor((now - ts) / 60000));
    if (mins < 1) return '刚刚';
    if (mins < 60) return `${mins}m`;
    return `${Math.floor(mins / 60)}h`;
  }
  if (ts >= yest0) return '1d';
  const diffDays = Math.floor((today0 - startOfDayTs(ts)) / 86400000);
  if (diffDays <= 14) return `${diffDays}d`;
  const dt = new Date(ts);
  return `${dt.getMonth() + 1}/${dt.getDate()}`;
}

function personaBadgeChar(name?: string, id?: string): string {
  const clean = (name || id || '伙').trim();
  if (!clean) return '伙';
  const first = Array.from(clean)[0] || '伙';
  return first.toUpperCase();
}

function engineBadgeMeta(engineId?: string): { short: string; label: string; tone: string } | null {
  const clean = (engineId || '').trim().toLowerCase();
  if (!clean || clean === 'default') return null;
  if (clean === 'codex') return { short: 'Cx', label: 'Codex', tone: 'codex' };
  if (clean === 'claude') return { short: 'Cl', label: 'Claude', tone: 'claude' };
  if (clean === 'muse') return { short: 'Ms', label: 'Muse', tone: 'muse' };
  if (clean === 'gemini') return { short: 'Gm', label: 'Gemini', tone: 'gemini' };
  if (clean === 'grok') return { short: 'Gk', label: 'Grok', tone: 'grok' };
  return { short: clean.slice(0, 2).toUpperCase(), label: clean, tone: 'default' };
}

export type SideChatBranchRecord = {
  id: string;
  sessionId: string;
  sessionTitle: string;
  role: 'user' | 'assistant';
  anchorText: string;
  updatedAt: number;
};

function isGroupSessionTitle(title?: string): boolean {
  const t = (title || '').trim();
  return /(群|圆桌|评审|多人|小组)/.test(t);
}

export const NisooUnifiedSidebar = memo(function NisooUnifiedSidebar({
  desktopMode = false,
  sending = false,
  sessions,
  activeSessionId,
  sessionQuery,
  projects,
  activeProjectId,
  personas,
  activePersonaId,
  activePersonaName,
  activePersonaAvatarUrl,
  nativeAssistantOptions = [],
  refreshKey = 0,
  partyMode = false,
  partyPersonaIds = [],
  partyCandidates = [],
  sideChatBranches = [],
  activeSideChatId = '',
  widthPx,
  onCreateNewSession,
  onCreateEphemeralSession,
  onPromoteEphemeralSession,
  onQueryChange,
  onOpenSession,
  onOpenBoard,
  onSwitchPersona,
  onStartDirectEngine,
  onTogglePin,
  onRenameSession,
  onDeleteSession,
  onSelectProject,
  onStartProjectSession,
  onInspectProjectDoc,
  onQuickCreateProject,
  onTogglePartyMode,
  onExitPartyMode,
  onInsertPartyMention,
  onResumeSideChat,
}: {
  shellMode?: NisooShellMode;
  onChangeShellMode?: (next: NisooShellMode) => void;
  workspaceTab: MuseWorkspaceTab;
  searchOpen: boolean;
  pendingApprovalCount?: number;
  desktopMode?: boolean;
  sending?: boolean;
  isSpeaking?: boolean;
  sessions: CompanionSession[];
  activeSessionId: string;
  sessionQuery: string;
  projects: WorkspaceProject[];
  activeProjectId: string;
  personas: Persona[];
  activePersonaId: string;
  activePersonaName: string;
  activePersonaAvatarUrl?: string;
  nativeAssistant: string;
  nativeAssistantOptions?: Array<{ id: string; label: string; hint?: string }>;
  refreshKey?: number;
  includeProjectRules: boolean;
  workAutonomyMode?: DesktopAutonomyMode;
  onChangeWorkAutonomyMode?: (next: DesktopAutonomyMode) => void;
  partyMode?: boolean;
  partyPersonaIds?: string[];
  partyCandidates?: Array<{ id: string; name: string }>;
  sideChatBranches?: SideChatBranchRecord[];
  activeSideChatId?: string;
  widthPx?: number;
  onCollapse: () => void;
  onSelectChat: () => void;
  onSelectGoals: () => void;
  onSelectSpace: () => void;
  onToggleSearch: () => void;
  onCreateNewSession: () => Promise<string | void> | void;
  onCreateEphemeralSession?: () => Promise<string | void> | void;
  onPromoteEphemeralSession?: (sessionId: string) => Promise<void> | void;
  onQueryChange: (q: string) => void;
  onOpenSession: (id: string) => Promise<void> | void;
  onOpenBoard?: () => void;
  onTogglePin: (sess: CompanionSession) => Promise<void> | void;
  onRenameSession?: (id: string, title: string) => Promise<boolean | void> | void;
  onDeleteSession: (id: string) => Promise<void> | void;
  onSelectProject: (projectId: string) => void;
  onStartProjectSession?: (projectId: string) => void;
  onInspectProjectDoc?: (projectId: string, projectName: string, docPath: string) => void;
  onQuickCreateProject?: (name: string) => Promise<void> | void;
  onFocusProjectPrompt: () => void;
  onSwitchPersona: (personaId: string) => Promise<void> | void;
  onOpenRoleGallery: () => void;
  onTogglePartyMode?: () => void;
  onTogglePartyPersona?: (id: string) => void;
  onStartPartyMode?: () => Promise<void> | void;
  onExitPartyMode?: () => void;
  onInsertPartyMention?: (name: string) => void;
  onResumeSideChat?: (branch: SideChatBranchRecord) => void;
  onOpenMemories?: () => void;
  onStartDirectEngine?: (agentId: string) => void;
  onChangeNativeAssistant: (agent: string) => void;
  onToggleIncludeProjectRules: (next: boolean) => void;
  onOpenToolsSettings: () => void;
  onTogglePetMode?: () => void;
  onOpenSettings: () => void;
}) {
  const [filterTab, setFilterTab] = useState<'all' | 'side'>('all');
  const hasSideChats = sideChatBranches.length > 0;
  const activeFilterTab: 'all' | 'side' = hasSideChats ? filterTab : 'all';
  const [partnerFilterKey, setPartnerFilterKey] = useState('');
  const [workItems, setWorkItems] = useState<SidebarWorkItem[]>([]);
  const [pendingApprovals, setPendingApprovals] = useState<SidebarPendingApproval[]>([]);
  const [openGroups, setOpenGroups] = useState<Record<string, boolean>>({
    waiting: true,
    working: true,
    projects: true,
    ephemeral: false,
    pinned: true,
    today: true,
    yesterday: true,
    earlier: false,
    completed: false,
  });
  const [expandedProjects, setExpandedProjects] = useState<Record<string, boolean>>({});
  const [projectDocsById, setProjectDocsById] = useState<Record<string, SidebarProjectDoc[]>>({});

  useEffect(() => {
    const controller = new AbortController();
    void apiRequest<{ items?: SidebarWorkItem[]; pendingApprovals?: SidebarPendingApproval[] }>('/api/v1/work-items', {
      signal: controller.signal,
    })
      .then((res) => {
        if (controller.signal.aborted) return;
        setWorkItems(Array.isArray(res?.items) ? res.items : []);
        setPendingApprovals(Array.isArray(res?.pendingApprovals) ? res.pendingApprovals : []);
      })
      .catch(() => {});
    return () => controller.abort();
  }, [refreshKey, sending]);

  useEffect(() => {
    const activeSessProj = (sessions.find((s) => s.id === activeSessionId)?.projectId || '').trim();
    const targetPid = (activeSessProj && activeSessProj !== 'default' ? activeSessProj : '') ||
      (activeProjectId && activeProjectId !== 'default' ? activeProjectId : '');
    if (targetPid) {
      setExpandedProjects((prev) => (prev[targetPid] ? prev : { ...prev, [targetPid]: true }));
    }
  }, [activeProjectId, activeSessionId, sessions]);
  const [creatingProject, setCreatingProject] = useState(false);
  const [newProjectTitle, setNewProjectTitle] = useState('');
  const [editingId, setEditingId] = useState('');
  const [editingTitle, setEditingTitle] = useState('');
  const sessionStatuses = useMultiSessionStatuses();

  const toggleProjectExpand = useCallback(async (projectId: string) => {
    const nextOpen = !expandedProjects[projectId];
    setExpandedProjects((prev) => ({ ...prev, [projectId]: nextOpen }));
    if (nextOpen && !projectDocsById[projectId]) {
      try {
        const res = await apiRequest<{ items?: SidebarProjectDoc[] }>(
          `/api/v1/projects/${encodeURIComponent(projectId)}/docs`,
        );
        setProjectDocsById((prev) => ({ ...prev, [projectId]: Array.isArray(res.items) ? res.items : [] }));
      } catch {
        setProjectDocsById((prev) => ({ ...prev, [projectId]: [] }));
      }
    }
  }, [expandedProjects, projectDocsById]);

  const userProjects = useMemo(
    () => (projects || []).filter((p) => p.id && p.id !== 'default'),
    [projects],
  );

  const nonGhostSessions = useMemo(
    () =>
      sessions.filter((s) => {
        if (s.pinned || s.messageCount > 0 || s.isEphemeral || Boolean(s.engineId)) return true;
        const cleanTitle = (s.title || '').trim();
        return cleanTitle !== '' && cleanTitle !== '新对话';
      }),
    [sessions],
  );

  const ephemeralSessions = useMemo(
    () => nonGhostSessions.filter((s) => Boolean(s.isEphemeral)),
    [nonGhostSessions],
  );

  const sessionsByProjectId = useMemo(() => {
    const map = new Map<string, CompanionSession[]>();
    for (const s of nonGhostSessions) {
      if (s.isEphemeral) continue;
      const pid = (s.projectId || '').trim();
      if (!pid || pid === 'default') continue;
      const list = map.get(pid) || [];
      list.push(s);
      map.set(pid, list);
    }
    return map;
  }, [nonGhostSessions]);

  const personaById = useMemo(() => {
    const map = new Map<string, Persona>();
    for (const p of personas) map.set(p.id, p);
    return map;
  }, [personas]);

  const groupPickerItems = useMemo(() => {
    const seen = new Set<string>();
    const out: Array<{ id: string; name: string }> = [];
    for (const p of personas) {
      seen.add(p.id);
      out.push({ id: p.id, name: p.name || p.id });
    }
    for (const c of partyCandidates) {
      if (seen.has(c.id)) continue;
      seen.add(c.id);
      out.push({ id: c.id, name: c.name });
    }
    return out;
  }, [partyCandidates, personas]);

  const activeWorkItems = useMemo(
    () => workItems.filter((w) => w.state === 'running' || w.state === 'queued'),
    [workItems],
  );

  const completedWorkItems = useMemo(
    () => workItems.filter((w) => w.state === 'completed').slice(0, 12),
    [workItems],
  );

  const partnerAvatarStrip = useMemo(() => {
    const busyKeys = new Set<string>();
    const waitingKeys = new Set<string>();
    for (const s of sessions) {
      const st = sessionStatuses[s.id]?.status;
      const eng = (s.engineId || sessionStatuses[s.id]?.agent || '').trim().toLowerCase();
      if (st === 'streaming') {
        busyKeys.add(`p:${s.personaId}`);
        if (eng && eng !== 'default') busyKeys.add(`e:${eng}`);
      } else if (st === 'waiting_approval') {
        waitingKeys.add(`p:${s.personaId}`);
        if (eng && eng !== 'default') waitingKeys.add(`e:${eng}`);
      }
    }
    for (const w of activeWorkItems) {
      const t = (w.target || '').trim().toLowerCase();
      if (t) {
        busyKeys.add(`e:${t}`);
        busyKeys.add(`p:${t}`);
      }
    }
    for (const ap of pendingApprovals) {
      const src = (ap.source || '').trim().toLowerCase();
      if (src) {
        waitingKeys.add(`p:${src}`);
        waitingKeys.add(`e:${src}`);
      }
    }
    const items: Array<{
      key: string;
      id: string;
      name: string;
      avatarUrl?: string;
      kind: 'role' | 'engine';
      tone: string;
      busy: boolean;
      waiting: boolean;
    }> = [];
    const coveredEngines = new Set<string>();
    for (const p of personas.slice(0, 5)) {
      const key = `p:${p.id}`;
      const hay = `${p.name || ''} ${p.preferredEngine || ''}`.toLowerCase();
      if (hay.includes('muse')) coveredEngines.add('muse');
      if (hay.includes('grok')) coveredEngines.add('grok');
      if (hay.includes('codex')) coveredEngines.add('codex');
      if (hay.includes('claude')) coveredEngines.add('claude');
      items.push({
        key,
        id: p.id,
        name: p.name || p.id,
        avatarUrl: p.avatarDataUri || (p.id === activePersonaId ? activePersonaAvatarUrl : '') || '',
        kind: 'role',
        tone: hay.includes('muse') ? 'muse' : 'default',
        busy: busyKeys.has(key) || (sending && p.id === activePersonaId),
        waiting: waitingKeys.has(key),
      });
    }
    for (const eng of nativeAssistantOptions.slice(0, 4)) {
      const cid = (eng.id || '').trim().toLowerCase();
      const lbl = (eng.label || '').trim().toLowerCase();
      if (!cid || cid === 'default' || cid.includes('bot2api') || lbl.includes('bot2api') || coveredEngines.has(cid)) continue;
      const key = `e:${cid}`;
      const meta = engineBadgeMeta(cid);
      items.push({
        key,
        id: cid,
        name: eng.label || meta?.label || cid,
        kind: 'engine',
        tone: meta?.tone || 'default',
        busy: busyKeys.has(key),
        waiting: waitingKeys.has(key),
      });
    }
    return items.slice(0, 8);
  }, [activePersonaAvatarUrl, activePersonaId, activeWorkItems, nativeAssistantOptions, pendingApprovals, personas, sending, sessionStatuses, sessions]);

  const waitingEntries = useMemo(() => {
    const out: Array<{ id: string; title: string; source: string; sessionId?: string }> = [];
    const seenSess = new Set<string>();
    for (const ap of pendingApprovals) {
      const sid = (ap.workId || ap.sessionId || '').trim().replace(/^mobile:/, '');
      const target = String(ap.payload?.target || ap.payload?.summary || '待确认操作').trim();
      out.push({
        id: `ap:${ap.id}`,
        title: target,
        source: (ap.source || '').trim(),
        sessionId: sid || undefined,
      });
      if (sid) seenSess.add(sid);
    }
    for (const s of nonGhostSessions) {
      if (seenSess.has(s.id)) continue;
      if (sessionStatuses[s.id]?.status === 'waiting_approval') {
        out.push({
          id: `ws:${s.id}`,
          title: s.title || '待确认操作',
          source: s.engineId || s.personaId || '',
          sessionId: s.id,
        });
        seenSess.add(s.id);
      }
    }
    return { items: out, sessionIds: seenSess };
  }, [nonGhostSessions, pendingApprovals, sessionStatuses]);

  const workingEntries = useMemo(() => {
    const out: Array<{ id: string; title: string; source: string; sessionId?: string; since?: string }> = [];
    const seenSess = new Set<string>();
    for (const w of activeWorkItems) {
      const sid = (w.workSessionId || w.sessionId || '').trim();
      out.push({
        id: `wk:${w.id}`,
        title: w.goal || w.target || '并行工作',
        source: w.target || '',
        sessionId: sid || undefined,
        since: w.createdAt || w.updatedAt,
      });
      if (sid) seenSess.add(sid);
    }
    for (const s of nonGhostSessions) {
      if (seenSess.has(s.id) || waitingEntries.sessionIds.has(s.id)) continue;
      if (sessionStatuses[s.id]?.status === 'streaming') {
        out.push({
          id: `st:${s.id}`,
          title: s.title || '正在推进',
          source: s.engineId || s.personaId || '',
          sessionId: s.id,
          since: s.updatedAt,
        });
        seenSess.add(s.id);
      }
    }
    return { items: out, sessionIds: seenSess };
  }, [activeWorkItems, nonGhostSessions, sessionStatuses, waitingEntries.sessionIds]);

  const visibleSessions = useMemo(() => {
    const dailySessions = nonGhostSessions.filter((s) => {
      if (s.isEphemeral) return false;
      if (waitingEntries.sessionIds.has(s.id) || workingEntries.sessionIds.has(s.id)) return false;
      if (partnerFilterKey) {
        if (partnerFilterKey.startsWith('p:') && s.personaId !== partnerFilterKey.slice(2)) return false;
        if (partnerFilterKey.startsWith('e:') && (s.engineId || '').toLowerCase() !== partnerFilterKey.slice(2)) return false;
      }
      const pid = (s.projectId || '').trim();
      return !pid || pid === 'default' || !userProjects.some((p) => p.id === pid);
    });
    if (activeFilterTab === 'all') return dailySessions;
    return nonGhostSessions.filter((s) => {
      const t = (s.title || '').toLowerCase();
      return t.includes('旁聊') || t.includes('branch') || t.includes('讨论') || t.includes('群');
    });
  }, [activeFilterTab, nonGhostSessions, partnerFilterKey, userProjects, waitingEntries.sessionIds, workingEntries.sessionIds]);

  const grouped = useMemo(() => {
    const today0 = startOfDayTs(Date.now());
    const yest0 = today0 - 86400000;
    const pinned: CompanionSession[] = [];
    const today: CompanionSession[] = [];
    const yesterday: CompanionSession[] = [];
    const earlier: CompanionSession[] = [];

    for (const s of visibleSessions) {
      if (s.pinned) {
        pinned.push(s);
        continue;
      }
      const ts = Date.parse(s.updatedAt || '');
      if (!Number.isFinite(ts) || ts >= today0) today.push(s);
      else if (ts >= yest0) yesterday.push(s);
      else earlier.push(s);
    }
    return { pinned, today, yesterday, earlier };
  }, [visibleSessions]);

  const toggleGroup = (key: string) => {
    setOpenGroups((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const commitRename = async (sessId: string) => {
    const trimmed = editingTitle.trim();
    setEditingId('');
    if (trimmed && onRenameSession) {
      await onRenameSession(sessId, trimmed);
    }
  };

  const renderSessionRow = (sess: CompanionSession, showPinnedWord = false) => {
    const isEditing = editingId === sess.id;
    const isActive = sess.id === activeSessionId;
    const runtime = sessionStatuses[sess.id];
    const isGroup = isGroupSessionTitle(sess.title) || (isActive && partyMode);
    const ownerPersona = personaById.get(sess.personaId) || personaById.get(activePersonaId);
    const ownerName = ownerPersona?.name || activePersonaName || '伙伴';
    const ownerAvatar =
      ownerPersona?.avatarDataUri ||
      (ownerPersona?.id === activePersonaId ? activePersonaAvatarUrl : '') ||
      '';
    const effectiveEngine = (sess.engineId || (runtime?.agent && runtime.agent !== 'default' ? runtime.agent : '') || '').trim();
    const engineMeta = engineBadgeMeta(effectiveEngine);
    const partyStack = isGroup && partyPersonaIds.length > 1
      ? partyPersonaIds
          .map((pid) => {
            const pp = personaById.get(pid);
            if (!pp) return null;
            return {
              key: pid,
              name: pp.name,
              avatar: pp.avatarDataUri || (pid === activePersonaId ? activePersonaAvatarUrl : '') || '',
            };
          })
          .filter((item): item is { key: string; name: string; avatar: string } => Boolean(item))
          .slice(0, 3)
      : [];
    const participantTip = engineMeta
      ? `参与：${ownerName} · ${engineMeta.label}`
      : partyStack.length > 1
        ? `参与：${partyStack.map((x) => x.name).join('、')}`
        : `参与：${ownerName}`;
    const stamp = showPinnedWord ? formatSessionStamp(sess.updatedAt) : formatSessionStamp(sess.updatedAt);
    const statusDotClass =
      runtime?.status === 'waiting_approval'
        ? 'is-amber'
        : runtime?.status === 'streaming'
          ? 'is-green'
          : runtime?.unreadCompleted
            ? 'is-amber'
            : runtime?.status === 'error'
              ? 'is-err'
              : '';

    return (
      <div
        key={sess.id}
        className={`nisoo-u-sess-row${isActive ? ' is-active' : ''}`}
      >
        {isEditing ? (
          <form
            className="session-item-rename"
            onSubmit={(e) => {
              e.preventDefault();
              void commitRename(sess.id);
            }}
          >
            <input
              type="text"
              value={editingTitle}
              autoFocus
              maxLength={60}
              aria-label="编辑对话标题"
              onChange={(e) => setEditingTitle(e.target.value)}
              onBlur={() => void commitRename(sess.id)}
              onKeyDown={(e) => {
                if (!e.nativeEvent.isComposing && e.key === 'Escape') {
                  e.preventDefault();
                  setEditingId('');
                }
              }}
            />
            <button type="submit" title="保存标题" aria-label="保存标题"><Check size={12} /></button>
            <button type="button" onMouseDown={(e) => e.preventDefault()} onClick={() => setEditingId('')} title="取消" aria-label="取消重命名"><X size={12} /></button>
          </form>
        ) : (
          <>
            <button
              type="button"
              className="nisoo-u-sess-btn"
              onClick={() => void onOpenSession(sess.id)}
              onDoubleClick={() => {
                if (!onRenameSession) return;
                setEditingId(sess.id);
                setEditingTitle(sess.title || '新对话');
              }}
            >
              <span className="nisoo-u-sess-avatars" title={participantTip} aria-label={participantTip}>
                {partyStack.length > 1 ? (
                  partyStack.map((member) => (
                    <span key={member.key} className="nisoo-u-sess-av">
                      {member.avatar ? <img src={member.avatar} alt="" /> : <span>{personaBadgeChar(member.name, member.key)}</span>}
                    </span>
                  ))
                ) : (
                  <>
                    <span className="nisoo-u-sess-av">
                      {ownerAvatar ? <img src={ownerAvatar} alt="" /> : <span>{personaBadgeChar(ownerName, sess.personaId)}</span>}
                    </span>
                    {engineMeta ? (
                      <span className={`nisoo-u-sess-av is-engine is-tone-${engineMeta.tone}`}>
                        <span>{engineMeta.short}</span>
                      </span>
                    ) : null}
                  </>
                )}
              </span>
              <span className="nisoo-u-sess-title">{sess.title || (sess.isEphemeral ? '临时活' : '新对话')}</span>
              <span className="nisoo-u-sess-right">
                {engineMeta ? <span className="nisoo-u-sess-engine-tag">{engineMeta.label}</span> : null}
                {statusDotClass ? <i className={`nisoo-dot ${statusDotClass}`} aria-hidden="true" /> : null}
                {stamp ? <time className="nisoo-u-sess-time tabular-nums">{stamp}</time> : null}
              </span>
            </button>
            <div className="nisoo-u-sess-ops">
              {sess.isEphemeral && onPromoteEphemeralSession ? (
                <button
                  type="button"
                  onClick={() => void onPromoteEphemeralSession(sess.id)}
                  title="转入项目"
                  aria-label="转入项目"
                >
                  <FolderInput size={11} />
                </button>
              ) : null}
              {onRenameSession ? (
                <button
                  type="button"
                  onClick={() => {
                    setEditingId(sess.id);
                    setEditingTitle(sess.title || '新对话');
                  }}
                  title="重命名"
                  aria-label="重命名对话"
                >
                  <Pencil size={11} />
                </button>
              ) : null}
              {!sess.isEphemeral ? (
                <button
                  type="button"
                  onClick={() => void onTogglePin(sess)}
                  title={sess.pinned ? '取消置顶' : '置顶'}
                  aria-label={sess.pinned ? '取消置顶' : '置顶'}
                >
                  <Pin size={11} />
                </button>
              ) : null}
              <UiPopconfirm
                tone="danger"
                title={sess.isEphemeral ? '丢弃这条临时活？' : '删除这段对话？'}
                description="删除后该对话内的消息记录无法恢复。"
                confirmLabel={sess.isEphemeral ? '丢弃' : '删除'}
                cancelLabel="取消"
                onConfirm={() => void onDeleteSession(sess.id)}
                trigger={
                  <button
                    type="button"
                    title={sess.isEphemeral ? '用完丢弃' : '删除对话'}
                    aria-label={sess.isEphemeral ? '丢弃临时活' : '删除对话'}
                  >
                    <Trash2 size={11} />
                  </button>
                }
              />
            </div>
          </>
        )}
      </div>
    );
  };

  return (
    <aside
      className="nisoo-unified-sidebar nisoo-u-session-col"
      aria-label="会话列表"
      style={widthPx ? { width: `${widthPx}px`, flexBasis: `${widthPx}px` } : undefined}
    >
      {/* 1. 顶部紧凑搜索条 + 新建会话图标（对标参考布局） */}
      <header className={`nisoo-u-search-bar${desktopMode ? ' is-desktop-drag' : ''}`}>
        <label className="nisoo-u-search-field">
          <Search size={13} aria-hidden="true" />
          <input
            type="search"
            value={sessionQuery}
            onChange={(e) => onQueryChange(e.target.value)}
            onKeyDown={(e) => {
              if (!e.nativeEvent.isComposing && e.key === 'Escape' && sessionQuery) {
                e.stopPropagation();
                onQueryChange('');
              }
            }}
            placeholder="搜索会话与工作…"
            aria-label="搜索历史对话"
          />
          {sessionQuery ? (
            <button type="button" className="nisoo-u-search-clear" onClick={() => onQueryChange('')} aria-label="清空历史搜索">
              <X size={11} />
            </button>
          ) : null}
        </label>
        <button
          type="button"
          className="nisoo-u-micro-icon"
          disabled={sending}
          onClick={() => void onCreateNewSession()}
          title="开启新对话 (Alt+N)"
          aria-label="开启新对话"
        >
          <SquarePen size={14} strokeWidth={1.9} />
        </button>
      </header>

      {/* 1.5 伙伴实时头像条（多于 1 位伙伴/引擎时才展示筛选条，避免单角色占整行冗余） */}
      {partnerAvatarStrip.length > 1 ? (
        <div className="nisoo-u-partner-strip" role="toolbar" aria-label="活跃伙伴状态">
          {partnerAvatarStrip.map((item) => {
            const isFiltered = partnerFilterKey === item.key;
            const statusText = item.waiting ? '等你确认' : item.busy ? '正在干活' : '空闲';
            return (
              <button
                key={item.key}
                type="button"
                className={`nisoo-u-partner-chip${isFiltered ? ' is-selected' : ''}${item.kind === 'engine' ? ` is-engine is-tone-${item.tone}` : ''}`}
                aria-pressed={isFiltered}
                title={`${item.name} · ${statusText}（单击筛选，双击对话）`}
                aria-label={`${item.name} ${statusText}`}
                onClick={() => setPartnerFilterKey((prev) => (prev === item.key ? '' : item.key))}
                onDoubleClick={() => {
                  if (item.kind === 'role') void onSwitchPersona(item.id);
                  else onStartDirectEngine?.(item.id);
                }}
              >
                <span className="nisoo-u-partner-chip-av">
                  {item.avatarUrl ? (
                    <img src={item.avatarUrl} alt="" />
                  ) : (
                    <span>
                      {item.kind === 'engine'
                        ? (engineBadgeMeta(item.id)?.short || item.name.slice(0, 2))
                        : item.tone === 'muse'
                          ? 'Ms'
                          : personaBadgeChar(item.name, item.id)}
                    </span>
                  )}
                </span>
                {item.waiting ? (
                  <i className="nisoo-u-partner-dot is-waiting" aria-hidden="true" />
                ) : item.busy ? (
                  <i className="nisoo-u-partner-dot is-working" aria-hidden="true" />
                ) : null}
              </button>
            );
          })}
          {partnerFilterKey ? (
            <button
              type="button"
              className="nisoo-u-partner-reset"
              onClick={() => setPartnerFilterKey('')}
              title="显示全部伙伴"
              aria-label="显示全部伙伴"
            >
              <X size={11} />
            </button>
          ) : null}
        </div>
      ) : null}

      {/* 仅在通过 @ 主动进入多人讨论时，展示极轻当前讨论成员条 */}
      {partyMode ? (
        <div className="nisoo-u-party-active-strip" role="region" aria-label="当前多人讨论成员">
          <div className="nisoo-u-party-mentions">
            {groupPickerItems
              .filter((p) => partyPersonaIds.includes(p.id))
              .map((p) => {
                const shortName = p.name.split('·')[0].trim();
                return (
                  <button
                    key={p.id}
                    type="button"
                    className="nisoo-u-mention-pill"
                    onClick={() => onInsertPartyMention?.(shortName)}
                    title={`在输入框点名 @${shortName}`}
                  >
                    @{shortName}
                  </button>
                );
              })}
          </div>
          <button
            type="button"
            className="nisoo-u-party-link is-active"
            onClick={() => {
              if (onExitPartyMode) onExitPartyMode();
              else onTogglePartyMode?.();
            }}
          >
            退出
          </button>
        </div>
      ) : null}

      {/* 2. 全部会话 | 旁聊（仅在存在真实旁聊分支时展示，零空态噪音） */}
      {hasSideChats ? (
        <div className="nisoo-u-filter-seg" role="tablist" aria-label="筛选会话视图">
          <button
            type="button"
            role="tab"
            aria-selected={activeFilterTab === 'all'}
            className={activeFilterTab === 'all' ? 'is-active' : undefined}
            onClick={() => setFilterTab('all')}
          >
            全部会话
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeFilterTab === 'side'}
            className={activeFilterTab === 'side' ? 'is-active' : undefined}
            onClick={() => setFilterTab('side')}
          >
            <GitFork size={12} aria-hidden="true" />
            <span>旁聊</span>
            <em className="nisoo-u-seg-count tabular-nums">{sideChatBranches.length}</em>
          </button>
        </div>
      ) : null}

      {/* 4. 状态优先 + 时间分组工作与会话树（等待你 / 正在干活 / 项目 / 今天 / 昨天 / 更早 / 已完成） */}
      <div className="nisoo-u-sess-scroll">
        {activeFilterTab === 'all' && waitingEntries.items.length > 0 ? (
          <section className="nisoo-u-group is-status-waiting" aria-label="等待你">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('waiting')}
              aria-expanded={openGroups.waiting}
            >
              <span>等待你</span>
              <em className="tabular-nums">{waitingEntries.items.length}</em>
            </button>
            {openGroups.waiting ? (
              <div className="nisoo-u-group-list">
                {waitingEntries.items.map((item) => {
                  const meta = engineBadgeMeta(item.source);
                  const ownerP = personaById.get(item.source) || personaById.get(activePersonaId);
                  return (
                    <div key={item.id} className="nisoo-u-sess-row is-waiting-row">
                      <button
                        type="button"
                        className="nisoo-u-sess-btn"
                        onClick={() => {
                          if (item.sessionId) void onOpenSession(item.sessionId);
                          onOpenBoard?.();
                        }}
                      >
                        <span className="nisoo-u-sess-avatars">
                          <span className={`nisoo-u-sess-av${meta ? ` is-engine is-tone-${meta.tone}` : ''}`}>
                            {!meta && ownerP?.avatarDataUri ? (
                              <img src={ownerP.avatarDataUri} alt="" />
                            ) : (
                              <span>{meta ? meta.short : personaBadgeChar(ownerP?.name || item.source)}</span>
                            )}
                          </span>
                        </span>
                        <span className="nisoo-u-sess-title">{item.title}</span>
                        <span className="nisoo-u-sess-right">
                          <i className="nisoo-dot is-amber" aria-hidden="true" />
                        </span>
                      </button>
                    </div>
                  );
                })}
              </div>
            ) : null}
          </section>
        ) : null}

        {activeFilterTab === 'all' && workingEntries.items.length > 0 ? (
          <section className="nisoo-u-group is-status-working" aria-label="正在干活">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('working')}
              aria-expanded={openGroups.working}
            >
              <span>正在干活</span>
              <em className="tabular-nums">{workingEntries.items.length}</em>
            </button>
            {openGroups.working ? (
              <div className="nisoo-u-group-list">
                {workingEntries.items.map((item) => {
                  const meta = engineBadgeMeta(item.source);
                  const ownerP = personaById.get(item.source) || personaById.get(activePersonaId);
                  return (
                    <div key={item.id} className="nisoo-u-sess-row is-working-row">
                      <button
                        type="button"
                        className="nisoo-u-sess-btn"
                        onClick={() => {
                          if (item.sessionId) void onOpenSession(item.sessionId);
                          else onOpenBoard?.();
                        }}
                      >
                        <span className="nisoo-u-sess-avatars">
                          <span className={`nisoo-u-sess-av${meta ? ` is-engine is-tone-${meta.tone}` : ''}`}>
                            {!meta && ownerP?.avatarDataUri ? (
                              <img src={ownerP.avatarDataUri} alt="" />
                            ) : (
                              <span>{meta ? meta.short : personaBadgeChar(ownerP?.name || item.source)}</span>
                            )}
                          </span>
                        </span>
                        <span className="nisoo-u-sess-title">{item.title}</span>
                        <span className="nisoo-u-sess-right">
                          {item.since ? <time className="nisoo-u-sess-time tabular-nums">{formatCompactElapsed(item.since)}</time> : null}
                          <i className="nisoo-u-spin-ring" aria-hidden="true" />
                        </span>
                      </button>
                    </div>
                  );
                })}
              </div>
            ) : null}
          </section>
        ) : null}
        {activeFilterTab === 'side' && hasSideChats ? (
          <section className="nisoo-u-group">
            <div className="nisoo-u-group-head is-static">
              <span>
                <GitFork size={10} aria-hidden="true" /> 消息旁聊分支{' '}
                <em className="tabular-nums">{sideChatBranches.length}</em>
              </span>
            </div>
            <div className="nisoo-u-group-list">
              {sideChatBranches.map((branch) => {
                const isActiveBranch = branch.id === activeSideChatId;
                return (
                  <div
                    key={branch.id}
                    className={`nisoo-u-sess-row is-side-branch${isActiveBranch ? ' is-active' : ''}`}
                  >
                    <button
                      type="button"
                      className="nisoo-u-side-branch-btn"
                      onClick={() => onResumeSideChat?.(branch)}
                      title={`回到「${branch.sessionTitle}」并打开该条旁聊`}
                    >
                      <span className="nisoo-u-side-branch-title">
                        <GitFork size={11} aria-hidden="true" />
                        <span>{branch.anchorText.slice(0, 26)}</span>
                      </span>
                      <span className="nisoo-u-side-branch-origin">
                        ↳ 来自「{branch.sessionTitle || '日常陪伴'}」
                      </span>
                    </button>
                  </div>
                );
              })}
            </div>
          </section>
        ) : null}

        {/* 项目空间树：项目成果文档 + 项目下并行会话 */}
        {activeFilterTab === 'all' ? (
          <section className="nisoo-u-group nisoo-u-projects-tree" aria-label="项目空间">
            <div className="nisoo-u-group-head-row">
              <button
                type="button"
                className="nisoo-u-group-head"
                onClick={() => toggleGroup('projects')}
                aria-expanded={openGroups.projects}
              >
                <span>
                  <FolderKanban size={10} aria-hidden="true" /> 项目空间{' '}
                  <em className="tabular-nums">{userProjects.length}</em>
                </span>
                {openGroups.projects ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
              </button>
              {onQuickCreateProject ? (
                <button
                  type="button"
                  className="nisoo-u-proj-add-btn"
                  onClick={() => {
                    setOpenGroups((prev) => ({ ...prev, projects: true }));
                    setCreatingProject((v) => !v);
                  }}
                  title="新建一个项目空间"
                  aria-label="新建项目空间"
                >
                  <FolderPlus size={11} />
                </button>
              ) : null}
            </div>

            {openGroups.projects ? (
              <div className="nisoo-u-proj-list">
                {creatingProject && onQuickCreateProject ? (
                  <form
                    className="nisoo-u-proj-inline-form"
                    onSubmit={(e) => {
                      e.preventDefault();
                      const clean = newProjectTitle.trim();
                      if (!clean) return;
                      setNewProjectTitle('');
                      setCreatingProject(false);
                      void onQuickCreateProject(clean);
                    }}
                  >
                    <input
                      type="text"
                      value={newProjectTitle}
                      autoFocus
                      maxLength={48}
                      placeholder="项目名（如：论文 / 新产品）"
                      aria-label="新项目名称"
                      onChange={(e) => setNewProjectTitle(e.target.value)}
                      onKeyDown={(e) => {
                        if (!e.nativeEvent.isComposing && e.key === 'Escape') {
                          setCreatingProject(false);
                        }
                      }}
                    />
                    <button type="submit" title="创建" aria-label="确认创建项目"><Check size={12} /></button>
                  </form>
                ) : null}

                {userProjects.length === 0 ? (
                  <p className="nisoo-u-proj-empty">
                    点右上角新建，或直接让{activePersonaName || '伙伴'}建项目
                  </p>
                ) : (
                  userProjects.map((proj) => {
                    const isExpanded = Boolean(expandedProjects[proj.id]);
                    const isSelected = proj.id === activeProjectId;
                    const pDocs = projectDocsById[proj.id] || [];
                    const pSessions = sessionsByProjectId.get(proj.id) || [];
                    return (
                      <div key={proj.id} className={`nisoo-u-proj-node${isSelected ? ' is-selected' : ''}`}>
                        <div className="nisoo-u-proj-head">
                          <button
                            type="button"
                            className="nisoo-u-proj-toggle"
                            aria-expanded={isExpanded}
                            onClick={() => {
                              onSelectProject(proj.id);
                              void toggleProjectExpand(proj.id);
                            }}
                          >
                            {isExpanded ? <ChevronDown size={11} /> : <ChevronRight size={11} />}
                            <span className="nisoo-u-proj-name">{proj.name}</span>
                            {pSessions.length > 0 ? (
                              <em className="nisoo-u-proj-badge tabular-nums">{pSessions.length}</em>
                            ) : null}
                          </button>
                          {onStartProjectSession ? (
                            <button
                              type="button"
                              className="nisoo-u-proj-new-sess"
                              onClick={() => onStartProjectSession(proj.id)}
                              title={`在「${proj.name}」下新拉一个并行会话`}
                              aria-label={`在 ${proj.name} 下新建并行会话`}
                            >
                              <Plus size={11} />
                            </button>
                          ) : null}
                        </div>
                        {isExpanded ? (
                          <div className="nisoo-u-proj-children">
                            {pDocs.slice(0, 6).map((doc) => (
                              <button
                                key={doc.path}
                                type="button"
                                className="nisoo-u-proj-doc-btn"
                                onClick={() => onInspectProjectDoc?.(proj.id, proj.name, doc.path)}
                                title={`查看或定向精修《${doc.path}》`}
                              >
                                <FileText size={11} aria-hidden="true" />
                                <span>{doc.title || doc.path}</span>
                              </button>
                            ))}
                            {pSessions.map((s) => renderSessionRow(s))}
                            {pDocs.length === 0 && pSessions.length === 0 ? (
                              <div className="nisoo-u-proj-empty-child">暂无文档 · 点右侧 + 开始并行会话</div>
                            ) : null}
                          </div>
                        ) : null}
                      </div>
                    );
                  })
                )}
              </div>
            ) : null}
          </section>
        ) : null}

        {/* 临时活：独立一次性任务，不污染项目与长期记忆，可一键转入项目 */}
        {activeFilterTab === 'all' && (ephemeralSessions.length > 0 || onCreateEphemeralSession) ? (
          <section className="nisoo-u-group nisoo-u-ephemeral-group" aria-label="临时活">
            <div className="nisoo-u-group-head-row">
              <button
                type="button"
                className="nisoo-u-group-head"
                onClick={() => toggleGroup('ephemeral')}
                aria-expanded={openGroups.ephemeral}
              >
                <span>
                  <Zap size={10} aria-hidden="true" /> 临时活{' '}
                  {ephemeralSessions.length > 0 ? <em className="tabular-nums">{ephemeralSessions.length}</em> : null}
                </span>
                {openGroups.ephemeral ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
              </button>
              {onCreateEphemeralSession ? (
                <button
                  type="button"
                  className="nisoo-u-proj-add-btn"
                  disabled={sending}
                  onClick={() => {
                    setOpenGroups((prev) => ({ ...prev, ephemeral: true }));
                    void onCreateEphemeralSession();
                  }}
                  title="新建临时活（不进项目、不写长期记忆）"
                  aria-label="新建临时活"
                >
                  <Plus size={11} />
                </button>
              ) : null}
            </div>
            {openGroups.ephemeral && ephemeralSessions.length > 0 ? (
              <div className="nisoo-u-group-list">
                {ephemeralSessions.map((s) => renderSessionRow(s))}
              </div>
            ) : null}
          </section>
        ) : null}

        {/* 置顶组（仅在存在真实置顶会话时展示，避免伪会话占位） */}
        {activeFilterTab === 'all' && grouped.pinned.length > 0 ? (
        <section className="nisoo-u-group">
          <button
            type="button"
            className="nisoo-u-group-head"
            onClick={() => toggleGroup('pinned')}
            aria-expanded={openGroups.pinned}
          >
            <span>
              <Pin size={10} aria-hidden="true" /> 置顶{' '}
              <em className="tabular-nums">{grouped.pinned.length}</em>
            </span>
            {openGroups.pinned ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
          </button>
          {openGroups.pinned ? (
            <div className="nisoo-u-group-list">
              {grouped.pinned.map((s) => renderSessionRow(s, true))}
            </div>
          ) : null}
        </section>
        ) : null}

        {grouped.today.length > 0 ? (
          <section className="nisoo-u-group">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('today')}
              aria-expanded={openGroups.today}
            >
              <span>今天 <em className="tabular-nums">{grouped.today.length}</em></span>
              {openGroups.today ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
            </button>
            {openGroups.today ? (
              <div className="nisoo-u-group-list">
                {grouped.today.map((s) => renderSessionRow(s))}
              </div>
            ) : null}
          </section>
        ) : null}

        {grouped.yesterday.length > 0 ? (
          <section className="nisoo-u-group">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('yesterday')}
              aria-expanded={openGroups.yesterday}
            >
              <span>昨天 <em className="tabular-nums">{grouped.yesterday.length}</em></span>
              {openGroups.yesterday ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
            </button>
            {openGroups.yesterday ? (
              <div className="nisoo-u-group-list">
                {grouped.yesterday.map((s) => renderSessionRow(s))}
              </div>
            ) : null}
          </section>
        ) : null}

        {grouped.earlier.length > 0 ? (
          <section className="nisoo-u-group">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('earlier')}
              aria-expanded={openGroups.earlier}
            >
              <span>更早 <em className="tabular-nums">{grouped.earlier.length}</em></span>
              {openGroups.earlier ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
            </button>
            {openGroups.earlier ? (
              <div className="nisoo-u-group-list">
                {grouped.earlier.map((s) => renderSessionRow(s))}
              </div>
            ) : null}
          </section>
        ) : null}

        {activeFilterTab === 'all' && completedWorkItems.length > 0 ? (
          <section className="nisoo-u-group" aria-label="已完成">
            <button
              type="button"
              className="nisoo-u-group-head"
              onClick={() => toggleGroup('completed')}
              aria-expanded={openGroups.completed}
            >
              <span>
                <CheckCheck size={11} aria-hidden="true" /> 已完成{' '}
                <em className="tabular-nums">{completedWorkItems.length}</em>
              </span>
              {openGroups.completed ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
            </button>
            {openGroups.completed ? (
              <div className="nisoo-u-group-list">
                {completedWorkItems.map((w) => {
                  const meta = engineBadgeMeta(w.target);
                  return (
                    <div key={w.id} className="nisoo-u-sess-row">
                      <button
                        type="button"
                        className="nisoo-u-sess-btn"
                        onClick={() => {
                          if (w.workSessionId) void onOpenSession(w.workSessionId);
                          else onOpenBoard?.();
                        }}
                      >
                        <span className="nisoo-u-sess-avatars">
                          <span className={`nisoo-u-sess-av${meta ? ` is-engine is-tone-${meta.tone}` : ''}`}>
                            <span>{meta ? meta.short : personaBadgeChar(w.target)}</span>
                          </span>
                        </span>
                        <span className="nisoo-u-sess-title">{w.goal}</span>
                        <span className="nisoo-u-sess-right">
                          <time className="nisoo-u-sess-time tabular-nums">{formatSessionStamp(w.updatedAt)}</time>
                        </span>
                      </button>
                    </div>
                  );
                })}
              </div>
            ) : null}
          </section>
        ) : null}

        {visibleSessions.length === 0 && (activeFilterTab !== 'side' || !hasSideChats) ? (
          sessionQuery ? (
            <UiEmptyState illustration="search" title={`未找到「${sessionQuery}」`} description="">
              <button type="button" className="nisoo-soft-pill-sm" onClick={() => onQueryChange('')}>
                清空筛选
              </button>
            </UiEmptyState>
          ) : activeFilterTab === 'side' ? (
            <p className="nisoo-sb-empty-hint">暂无旁聊分支 · 对任意消息点击「旁聊」即可开启独立支线</p>
          ) : (
            <p className="nisoo-sb-empty-hint">暂无历史会话 · 点右上角「新建」开始</p>
          )
        ) : null}
      </div>
    </aside>
  );
});
