import {
  ArrowLeft, AtSign, Check, ChevronDown, DoorOpen, FileText, FolderOpen, LoaderCircle,
  MessageCircle, MessagesSquare, Pin, Play, Plus, RefreshCw, RotateCcw, Search, Send,
  SquareKanban, Undo2, Users,
} from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  PERSONA_LEAD_ID, applyMention, calledOutNote, chatPreview, chatTitle, createChat,
  createRoomTask, decidePartner, directChatFor, dispatchPartner, fetchChat, fetchChats,
  fetchLedger, fetchPartners, fetchRoomFile, fetchRoomTasks, fetchRoomWorkspace,
  filterMentionCandidates, filterPartners, formatChatTime, formatDuration, formatFileSize,
  groupRoomTasks, ledgerBillingLine, ledgerItemBillingLine, ledgerStateLabel, mentionQueryAt,
  mergeChatMessages, parseLedgerDetail,
  parseMentions, roomLeadId, roomMessageDisplay, roomMessageTag, roomTaskStatusLabel, roomTaskTransitions,
  runRoomTask, sendChatMessage, setRoomLead, sortPartners, toggleSelectedMember,
  updateRoomTask, upsertChat, upsertRoomTask,
  type DispatchResult, type LedgerItem, type MentionCandidate, type Partner, type PartnerChat,
  type PartnerChatMessage, type RoomFile, type RoomTask, type RoomTaskStatus,
} from '../../lib/partners';
import { LocalPrivacyCard } from '../LocalPrivacyCard';
import './partner-wall.css';
import './partner-chat.css';

const PIN_KEY = 'nisoo.partners.pinned';
const RECENT_KEY = 'nisoo.partners.recent';
function loadList(key: string): string[] {
  try { const v = JSON.parse(localStorage.getItem(key) || '[]'); return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []; }
  catch { return []; }
}
function saveList(key: string, v: string[]) { try { localStorage.setItem(key, JSON.stringify(v)); } catch { /* ignore */ } }
const initials = (name: string) => name.replace(/[（(].*$/, '').trim().slice(0, 2) || '伙';

/* 聊天优先，一屏一焦点：伙伴墙（直接聊 / 开房间 / 最近聊过）是主入口；
   让她派活 / 等你拍板 / 成长账本保留为次要页签。直达、房间、新建房间各自独占一屏。
   房间专做一个项目：消息 / 看板 / 工作区三页签切换，房间有个「主」来安排。 */
type PwView = 'wall' | 'chat' | 'room-new' | 'dispatch' | 'decision' | 'ledger';
type ChatSession = { chat: PartnerChat | null; partner?: Partner };

export function PartnerWallView({ personaId, personaName, personaAvatarUrl }: {
  personaId: string; personaName: string; personaAvatarUrl?: string;
}) {
  const [view, setView] = useState<PwView>('wall');
  const [partners, setPartners] = useState<Partner[] | null>(null);
  const [ledger, setLedger] = useState<LedgerItem[]>([]);
  const [chats, setChats] = useState<PartnerChat[]>([]);
  const [chatsError, setChatsError] = useState('');
  const [chatsLoaded, setChatsLoaded] = useState(false);
  const [showAllChats, setShowAllChats] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [capability, setCapability] = useState('');
  const [pinned, setPinned] = useState<string[]>(() => loadList(PIN_KEY));
  const [recent, setRecent] = useState<string[]>(() => loadList(RECENT_KEY));
  const [goal, setGoal] = useState('');
  const [context, setContext] = useState('');
  const [partnerId, setPartnerId] = useState(''); // '' = 让她选
  const [cap, setCap] = useState('');
  const [stream, setStream] = useState(true);
  const [dispatching, setDispatching] = useState(false);
  const [elapsed, setElapsed] = useState(0);
  const [result, setResult] = useState<DispatchResult | null>(null);
  const [decided, setDecided] = useState<'approved' | 'rejected' | ''>('');
  const [note, setNote] = useState('');
  const [deciding, setDeciding] = useState(false);
  const [openLedger, setOpenLedger] = useState('');
  const [openDetail, setOpenDetail] = useState('');
  // 聊天
  const [session, setSession] = useState<ChatSession | null>(null);
  const [messages, setMessages] = useState<PartnerChatMessage[]>([]);
  const [chatLoading, setChatLoading] = useState(false);
  const [chatError, setChatError] = useState('');
  const [draft, setDraft] = useState('');
  const [sending, setSending] = useState(false);
  const [failedIds, setFailedIds] = useState<string[]>([]);
  const [roomTitle, setRoomTitle] = useState('');
  const [roomMembers, setRoomMembers] = useState<string[]>([]);
  const [newRoomLeadId, setNewRoomLeadId] = useState<string>(PERSONA_LEAD_ID); // 默认她当主
  const [creatingRoom, setCreatingRoom] = useState(false);
  const [roomError, setRoomError] = useState('');
  // 房间内：页签 / 看板 / 工作区 / 换主 / @ 点名
  const [roomTab, setRoomTab] = useState<'messages' | 'board' | 'workspace'>('messages');
  const [tasks, setTasks] = useState<RoomTask[]>([]);
  const [tasksLoaded, setTasksLoaded] = useState(false);
  const [tasksLoading, setTasksLoading] = useState(false);
  const [tasksError, setTasksError] = useState('');
  const [newTaskTitle, setNewTaskTitle] = useState('');
  const [newTaskAssignee, setNewTaskAssignee] = useState('');
  const [creatingTask, setCreatingTask] = useState(false);
  const [runningTaskId, setRunningTaskId] = useState('');
  const [busyTaskId, setBusyTaskId] = useState('');
  const [files, setFiles] = useState<RoomFile[]>([]);
  const [filesLoaded, setFilesLoaded] = useState(false);
  const [filesLoading, setFilesLoading] = useState(false);
  const [filesError, setFilesError] = useState('');
  const [openFile, setOpenFile] = useState<{ name: string; content: string } | null>(null);
  const [fileLoading, setFileLoading] = useState('');
  const [leadPickerOpen, setLeadPickerOpen] = useState(false);
  const [changingLead, setChangingLead] = useState(false);
  const [leadError, setLeadError] = useState('');
  const [mention, setMention] = useState<{ start: number; query: string } | null>(null);
  const [mentionIndex, setMentionIndex] = useState(0);
  const [callNote, setCallNote] = useState('');
  const [sendingTo, setSendingTo] = useState('');
  const messagesEndRef = useRef<HTMLDivElement | null>(null);
  const composerRef = useRef<HTMLTextAreaElement | null>(null);

  const refreshChats = useCallback(async (): Promise<PartnerChat[]> => {
    try {
      const list = await fetchChats();
      setChats(list); setChatsError(''); setChatsLoaded(true);
      return list;
    } catch {
      setChatsError('最近的聊天暂时拉不到，刷新页面或稍后再试。');
      return [];
    }
  }, []);
  const refresh = useCallback(async () => {
    setError('');
    void refreshChats();
    try {
      const [ps, items] = await Promise.all([fetchPartners(), fetchLedger().catch(() => [])]);
      setPartners(ps); setLedger(items);
    } catch (e) { setError(e instanceof Error ? e.message : '伙伴探活失败'); setPartners((p) => p ?? []); }
  }, [refreshChats]);
  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => {
    if (!dispatching) return;
    const t0 = Date.now(); setElapsed(0);
    const t = setInterval(() => setElapsed(Date.now() - t0), 200);
    return () => clearInterval(t);
  }, [dispatching]);
  useEffect(() => {
    if (view === 'chat' && roomTab === 'messages') messagesEndRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, [view, roomTab, messages.length, sending]);

  const capabilities = useMemo(
    () => [...new Set((partners || []).flatMap((p) => p.capabilities || []))].sort(), [partners]);
  const visible = useMemo(
    () => sortPartners(filterPartners(partners || [], query, capability), pinned, recent),
    [partners, query, capability, pinned, recent]);
  const pendingCount = useMemo(
    () => ledger.filter((i) => i.state === 'waiting_human').length,
    [ledger]);
  const partnerById = useMemo(
    () => new Map((partners || []).map((p) => [p.id, p])), [partners]);
  const onlinePartners = useMemo(() => (partners || []).filter((p) => p.available), [partners]);

  const togglePin = (id: string) => {
    const next = pinned.includes(id) ? pinned.filter((x) => x !== id) : [id, ...pinned];
    setPinned(next); saveList(PIN_KEY, next);
  };
  const touchRecent = (id: string) => {
    const next = [id, ...recent.filter((x) => x !== id)].slice(0, 8);
    setRecent(next); saveList(RECENT_KEY, next);
  };
  const openDispatch = (p?: Partner) => {
    setPartnerId(p ? p.id : '');
    setError('');
    setView('dispatch');
  };
  const backToWall = () => { setView('wall'); void refreshChats(); };

  /* ---- 聊天：单个直达 / 房间 ---- */
  const enterChat = (next: ChatSession) => {
    setSession(next); setMessages([]); setDraft(''); setFailedIds([]); setChatError('');
    setRoomTab('messages'); setTasks([]); setTasksLoaded(false); setTasksError('');
    setFiles([]); setFilesLoaded(false); setFilesError(''); setOpenFile(null);
    setLeadPickerOpen(false); setLeadError(''); setMention(null); setCallNote(''); setSendingTo('');
    setNewTaskTitle(''); setNewTaskAssignee('');
    setView('chat');
  };
  const loadInto = async (chat: PartnerChat, partner?: Partner) => {
    setChatLoading(true); setChatError('');
    try {
      const detail = await fetchChat(chat.id);
      if (detail.chat) {
        setSession({ chat: detail.chat, partner });
        setChats((cs) => upsertChat(cs, detail.chat as PartnerChat));
      }
      setMessages(detail.messages);
    } catch (e) {
      setChatError(e instanceof Error ? `这段聊天没拉回来：${e.message}` : '这段聊天没拉回来，稍后再试。');
    } finally { setChatLoading(false); }
  };
  const loadChat = (chat: PartnerChat, partner?: Partner) => {
    enterChat({ chat, partner });
    void loadInto(chat, partner);
  };
  const createDirect = async (p: Partner) => {
    setChatLoading(true); setChatError('');
    try {
      const detail = await createChat({ kind: 'direct', partnerId: p.id, personaId: personaId || undefined });
      if (!detail.chat) throw new Error('会话没建起来');
      setSession({ chat: detail.chat, partner: p });
      setMessages(detail.messages);
      setChats((cs) => upsertChat(cs, detail.chat as PartnerChat));
    } catch (e) {
      setChatError(p.available
        ? (e instanceof Error ? `还没连上 ${p.name}：${e.message}` : `还没连上 ${p.name}，稍后再试。`)
        : `${p.name} 暂时联系不上${p.detail ? `（${p.detail}）` : ''}，等它回来就能聊了。`);
    } finally { setChatLoading(false); }
  };
  const openDirect = async (p: Partner) => {
    touchRecent(p.id);
    enterChat({ chat: null, partner: p });
    setChatLoading(true);
    // 会话列表还没拉回来时先等它，避免重复建一段直达聊天
    const list = chatsLoaded ? chats : await refreshChats();
    const existing = directChatFor(list, p.id);
    if (existing) {
      setSession({ chat: existing, partner: p });
      void loadInto(existing, p);
      return;
    }
    void createDirect(p);
  };
  const openExistingChat = (chat: PartnerChat) => {
    const partner = chat.kind === 'direct'
      ? partnerById.get(chat.partnerId || chat.memberIds[0] || '') : undefined;
    if (partner) touchRecent(partner.id);
    void loadChat(chat, partner);
  };
  const openRoomNew = () => {
    setRoomMembers((ms) => {
      const kept = ms.filter((id) => partnerById.get(id)?.available);
      setNewRoomLeadId((lead) => (lead === PERSONA_LEAD_ID || kept.includes(lead) ? lead : PERSONA_LEAD_ID));
      return kept;
    });
    setRoomError('');
    setView('room-new');
  };
  const toggleRoomMember = (id: string) => {
    setRoomMembers((ms) => {
      const next = toggleSelectedMember(ms, id);
      if (!next.includes(newRoomLeadId)) setNewRoomLeadId(PERSONA_LEAD_ID);
      return next;
    });
  };
  const submitRoom = async () => {
    if (!roomMembers.length || creatingRoom) return;
    setCreatingRoom(true); setRoomError('');
    try {
      const detail = await createChat({
        kind: 'group', memberIds: roomMembers,
        title: roomTitle.trim() || undefined, personaId: personaId || undefined,
        leadId: newRoomLeadId,
      });
      if (!detail.chat) throw new Error('房间没开起来');
      // 后端还没回 leadId 时，先按用户选的主显示，不让房间看起来没主
      const created = detail.chat.leadId ? detail.chat : { ...detail.chat, leadId: newRoomLeadId };
      enterChat({ chat: created });
      setMessages(detail.messages);
      setChats((cs) => upsertChat(cs, created));
      setRoomTitle(''); setRoomMembers([]); setNewRoomLeadId(PERSONA_LEAD_ID);
    } catch (e) {
      setRoomError(e instanceof Error ? `房间没开起来：${e.message}` : '房间没开起来，稍后再试。');
    } finally { setCreatingRoom(false); }
  };
  const sendMessage = async (retry?: PartnerChatMessage) => {
    const chat = session?.chat;
    const text = (retry ? retry.content : draft).trim();
    if (!chat || !text || sending) return;
    const tempId = `local-${Date.now()}`;
    const optimistic: PartnerChatMessage = {
      id: tempId, role: 'user', authorId: 'me', authorName: '我',
      content: text, createdAt: new Date().toISOString(),
    };
    setMessages((ms) => mergeChatMessages(ms.filter((m) => m.id !== retry?.id), [optimistic]));
    setFailedIds((f) => f.filter((id) => id !== retry?.id));
    if (!retry) setDraft('');
    setMention(null); setCallNote('');
    // 房间里 @ 了谁，这句就只叫谁（后端只触发被点名的）；没 @ 默认给主
    const mentioned = chat.kind === 'group'
      ? parseMentions(text, [
          { id: PERSONA_LEAD_ID, name: personaName, isPersona: true },
          ...chat.memberIds.map((id) => ({ id, name: partnerById.get(id)?.name || id })),
        ])
      : [];
    setSendingTo(mentioned.map((m) => m.name).join('、'));
    setSending(true); setChatError('');
    try {
      const detail = await sendChatMessage(chat.id, text, personaId);
      // 后端本轮新增里若没回带我的消息，就保留本地这一条，不让它消失
      const keepLocal = detail.messages.some((m) => m.role === 'user') ? [] : [optimistic];
      setMessages((ms) => mergeChatMessages(
        [...ms.filter((m) => m.id !== tempId), ...keepLocal], detail.messages));
      // 从本轮实际回复的人推断「只叫了谁」，推不出就不说
      const replyNames = detail.messages
        .filter((m) => m.role === 'partner' || m.role === 'persona')
        .map((m) => m.authorName || (m.role === 'persona' ? personaName : partnerById.get(m.authorId)?.name || ''));
      setCallNote(calledOutNote(mentioned.map((m) => m.name), replyNames));
      // 主可能把活拆进了看板，顺手刷新（失败不打扰聊天）
      if (chat.kind === 'group' && tasksLoaded) {
        void fetchRoomTasks(chat.id).then(setTasks).catch(() => { /* 看板页签里会诚实报错 */ });
      }
      const nextChat = detail.chat || {
        ...chat, updatedAt: new Date().toISOString(),
        lastMessage: detail.messages[detail.messages.length - 1] || optimistic,
      };
      setSession((s) => (s ? { ...s, chat: nextChat } : s));
      setChats((cs) => upsertChat(cs, nextChat));
    } catch (e) {
      setFailedIds((f) => [...f, tempId]);
      setChatError(e instanceof Error ? `这句没发出去：${e.message}` : '这句没发出去，稍后再试。');
    } finally { setSending(false); setSendingTo(''); }
  };

  const submit = async (ev: React.FormEvent) => {
    ev.preventDefault();
    if (!goal.trim() || dispatching) return;
    setDispatching(true); setResult(null); setDecided(''); setNote(''); setError('');
    try {
      const r = await dispatchPartner({
        goal: goal.trim(), context: context.trim() || undefined,
        partnerId: partnerId || undefined, capability: cap || undefined,
        personaId: personaName || personaId, stream,
      });
      setResult(r);
      if (r.partnerId) touchRecent(r.partnerId);
      void refresh();
      setView('decision');
    } catch (e) { setError(e instanceof Error ? e.message : '没交出去，再试一次'); }
    finally { setDispatching(false); }
  };

  const decide = async (decision: 'approve' | 'reject') => {
    if (!result || decided || deciding) return;
    setDeciding(true); setError('');
    try {
      const r = await decidePartner(result.delegationId, decision, note.trim() || undefined, result.resultHash || undefined);
      setDecided(r.state === 'approved' ? 'approved' : 'rejected');
      void refresh();
    } catch (e) { setError(e instanceof Error ? e.message : '决策失败'); }
    finally { setDeciding(false); }
  };

  const secondaryTabs: { id: PwView; label: string; badge?: number }[] = [
    { id: 'dispatch', label: `让${personaName}派活` },
    { id: 'decision', label: '等你拍板', badge: pendingCount },
    { id: 'ledger', label: '成长账本' },
  ];
  const inChat = view === 'chat' || view === 'room-new';
  const chat = session?.chat || null;
  const isRoom = chat?.kind === 'group';
  const directPartner = session?.partner
    || (chat?.kind === 'direct' ? partnerById.get(chat.partnerId || chat.memberIds[0] || '') : undefined);
  const chatName = chat ? chatTitle(chat, partners || []) : (directPartner?.name || '直接聊');
  const memberPartners = (chat?.memberIds || [])
    .map((id) => partnerById.get(id) || ({ id, name: id, available: false, inFlight: 0 } as Partner));
  const shownChats = showAllChats ? chats : chats.slice(0, 8);
  const leadId = chat && isRoom ? roomLeadId(chat) : PERSONA_LEAD_ID;
  const leadName = leadId === PERSONA_LEAD_ID
    ? personaName : (partnerById.get(leadId)?.name || leadId);
  const mentionCandidates: MentionCandidate[] = isRoom ? [
    { id: PERSONA_LEAD_ID, name: personaName, isPersona: true },
    ...memberPartners.map((p) => ({ id: p.id, name: p.name })),
  ] : [];
  const mentionOptions = mention ? filterMentionCandidates(mentionCandidates, mention.query) : [];

  /* ---- 房间：换主 / 看板 / 工作区 ---- */
  const changeLead = async (nextLeadId: string) => {
    if (!chat || changingLead || nextLeadId === leadId) { setLeadPickerOpen(false); return; }
    setChangingLead(true); setLeadError('');
    try {
      const updated = await setRoomLead(chat.id, nextLeadId);
      const nextChat = updated && updated.leadId ? updated : { ...chat, ...(updated || {}), leadId: nextLeadId };
      setSession((s) => (s ? { ...s, chat: nextChat } : s));
      setChats((cs) => upsertChat(cs, nextChat));
      setLeadPickerOpen(false);
    } catch (e) {
      setLeadError(e instanceof Error ? `主没换成：${e.message}` : '主没换成，稍后再试。');
    } finally { setChangingLead(false); }
  };
  const loadTasks = useCallback(async (chatId: string) => {
    setTasksLoading(true); setTasksError('');
    try {
      setTasks(await fetchRoomTasks(chatId));
      setTasksLoaded(true);
    } catch (e) {
      setTasksError(e instanceof Error ? `看板暂时拉不到：${e.message}` : '看板暂时拉不到，稍后再试。');
    } finally { setTasksLoading(false); }
  }, []);
  const loadFiles = useCallback(async (chatId: string) => {
    setFilesLoading(true); setFilesError('');
    try {
      setFiles(await fetchRoomWorkspace(chatId));
      setFilesLoaded(true);
    } catch (e) {
      setFilesError(e instanceof Error ? `工作区暂时拉不到：${e.message}` : '工作区暂时拉不到，稍后再试。');
    } finally { setFilesLoading(false); }
  }, []);
  const openRoomTab = (tab: 'messages' | 'board' | 'workspace') => {
    setRoomTab(tab);
    if (!chat) return;
    if (tab === 'board' && !tasksLoaded && !tasksLoading) void loadTasks(chat.id);
    if (tab === 'workspace' && !filesLoaded && !filesLoading) void loadFiles(chat.id);
  };
  const submitTask = async (ev: React.FormEvent) => {
    ev.preventDefault();
    if (!chat || !newTaskTitle.trim() || creatingTask) return;
    setCreatingTask(true); setTasksError('');
    try {
      const r = await createRoomTask(chat.id, {
        title: newTaskTitle.trim(),
        ...(newTaskAssignee ? { assigneeId: newTaskAssignee } : {}),
      });
      if (r.tasks.length > 1) setTasks(r.tasks);
      else if (r.task) setTasks((ts) => upsertRoomTask(ts, r.task as RoomTask));
      else await loadTasks(chat.id);
      setTasksLoaded(true);
      setNewTaskTitle('');
    } catch (e) {
      setTasksError(e instanceof Error ? `卡没建起来：${e.message}` : '卡没建起来，稍后再试。');
    } finally { setCreatingTask(false); }
  };
  const refreshRoomAfterRun = async (chatId: string) => {
    // 汇报回消息流、看板同步：两边都刷新，任一失败不掩盖另一边
    const [taskList, detail] = await Promise.allSettled([fetchRoomTasks(chatId), fetchChat(chatId)]);
    if (taskList.status === 'fulfilled') { setTasks(taskList.value); setTasksLoaded(true); }
    if (detail.status === 'fulfilled') {
      setMessages((ms) => mergeChatMessages(ms, detail.value.messages));
      if (detail.value.chat) {
        const c = detail.value.chat;
        setSession((s) => (s && s.chat?.id === c.id ? { ...s, chat: c } : s));
        setChats((cs) => upsertChat(cs, c));
      }
    }
  };
  const runTask = async (task: RoomTask) => {
    if (!chat || runningTaskId) return;
    setRunningTaskId(task.id); setTasksError('');
    try {
      const r = await runRoomTask(chat.id, task.id);
      if (r.tasks.length > 1) setTasks(r.tasks);
      else if (r.task) setTasks((ts) => upsertRoomTask(ts, r.task as RoomTask));
      if (r.messages.length) setMessages((ms) => mergeChatMessages(ms, r.messages));
      await refreshRoomAfterRun(chat.id);
    } catch (e) {
      setTasksError(e instanceof Error ? `没开工成：${e.message}` : '没开工成，稍后再试。');
    } finally { setRunningTaskId(''); }
  };
  const moveTask = async (task: RoomTask, status: RoomTaskStatus) => {
    if (!chat || busyTaskId) return;
    setBusyTaskId(task.id); setTasksError('');
    const before = tasks;
    setTasks((ts) => upsertRoomTask(ts, { ...task, status })); // 先动起来，失败回滚
    try {
      const r = await updateRoomTask(chat.id, task.id, { status });
      if (r.tasks.length > 1) setTasks(r.tasks);
      else if (r.task) setTasks((ts) => upsertRoomTask(ts, r.task as RoomTask));
    } catch (e) {
      setTasks(before);
      setTasksError(e instanceof Error ? `状态没改成：${e.message}` : '状态没改成，稍后再试。');
    } finally { setBusyTaskId(''); }
  };
  const openRoomFile = async (file: RoomFile) => {
    if (!chat || fileLoading) return;
    setFileLoading(file.name); setFilesError('');
    try {
      setOpenFile(await fetchRoomFile(chat.id, file.name));
    } catch (e) {
      setFilesError(e instanceof Error ? `这个文件没打开：${e.message}` : '这个文件没打开，稍后再试。');
    } finally { setFileLoading(''); }
  };
  const pickMention = (candidate: MentionCandidate) => {
    if (!mention) return;
    const caret = composerRef.current?.selectionStart ?? draft.length;
    const next = applyMention(draft, mention.start, caret, candidate.name);
    setDraft(next.text);
    setMention(null);
    requestAnimationFrame(() => {
      composerRef.current?.focus();
      composerRef.current?.setSelectionRange(next.caret, next.caret);
    });
  };
  const onDraftChange = (value: string, caret: number) => {
    setDraft(value);
    setCallNote('');
    if (!isRoom) { setMention(null); return; }
    const q = mentionQueryAt(value, caret);
    setMention(q);
    setMentionIndex(0);
  };

  const renderMessage = (m: PartnerChatMessage) => {
    const earlyTag = isRoom && chat ? roomMessageTag(m, chat) : null;
    if (m.role === 'system' && !earlyTag) {
      return <li key={m.id} className="pw-msg-system"><span>{m.content}</span></li>;
    }
    if (m.role === 'user') {
      const failed = failedIds.includes(m.id);
      return (
        <li key={m.id} className="pw-msg is-user">
          <div className="pw-bubble-wrap">
            <div className={`pw-bubble${failed ? ' is-failed' : ''}`}>{m.content}</div>
            <span className="pw-msg-meta">
              {failed ? (
                <button type="button" className="pw-resend" onClick={() => void sendMessage(m)} disabled={sending}>
                  <RotateCcw size={12} />没发出去，点这里重发
                </button>
              ) : formatChatTime(m.createdAt)}
            </span>
          </div>
        </li>
      );
    }
    const isPersona = m.role === 'persona';
    const authorName = m.authorName
      || (isPersona ? personaName : partnerById.get(m.authorId)?.name || directPartner?.name || '伙伴');
    const tag = earlyTag;
    const fromLead = isRoom && (m.authorId === leadId || m.authorId === 'lead'
      || (leadId === PERSONA_LEAD_ID && isPersona));
    return (
      <li key={m.id} className={`pw-msg${isPersona ? ' is-persona' : ''}${tag ? ` is-${tag.tone}` : ''}`}>
        {isPersona && personaAvatarUrl
          ? <img className="pw-msg-avatar" src={personaAvatarUrl} alt="" />
          : <span className="pw-msg-avatar pw-initials" aria-hidden="true">{initials(authorName)}</span>}
        <div className="pw-bubble-wrap">
          <span className="pw-msg-name">
            {authorName}
            {tag ? <em className={`pw-msg-tag is-${tag.tone}`}>{tag.label}</em> : null}
            {!tag && fromLead ? <em>主</em> : null}
            {isPersona && !tag ? <em>{isRoom ? '她也在房间里' : '她在场'} · 她的看法</em> : null}
          </span>
          <div className="pw-bubble">{roomMessageDisplay(m, tag)}</div>
          <span className="pw-msg-meta">{formatChatTime(m.createdAt)}</span>
        </div>
      </li>
    );
  };

  return (
    <section className={`partner-wall${view === 'chat' ? ' is-chat' : ''}`} aria-label="伙伴">
      {!inChat ? (
        <>
          <header className="pw-head">
            <div className="pw-her">
              {personaAvatarUrl
                ? <img className="pw-her-avatar" src={personaAvatarUrl} alt="" />
                : <span className="pw-her-avatar pw-initials" aria-hidden="true">{initials(personaName)}</span>}
              <div>
                <h2>{personaName}和她的伙伴</h2>
                <p>{personaName}在本地陪你一起成长。想聊就点一位伙伴直接聊；要做一个项目，就开个房间——伙伴们在房间里干活、汇报，有自己的看板和工作区，{personaName}也在。伙伴只是可替换的外部手脚，聊过、做过的事都沉淀在本地。</p>
              </div>
            </div>
            <button type="button" className="pw-ghost-btn" onClick={() => void refresh()}>
              <RefreshCw size={15} />重新探活
            </button>
          </header>

          <nav className="pw-tabs" role="tablist" aria-label="伙伴视图">
            <button type="button" role="tab" aria-selected={view === 'wall'}
              className={`is-primary${view === 'wall' ? ' is-active' : ''}`} onClick={() => setView('wall')}>
              <MessageCircle size={15} aria-hidden="true" />伙伴
            </button>
            <span className="pw-tabs-divider" aria-hidden="true" />
            {secondaryTabs.map((t) => (
              <button key={t.id} type="button" role="tab" aria-selected={view === t.id}
                className={`is-secondary${view === t.id ? ' is-active' : ''}`} onClick={() => setView(t.id)}>
                {t.label}
                {t.badge ? <span className="pw-badge" aria-label={`${t.badge} 单等你拍板`}>{t.badge}</span> : null}
              </button>
            ))}
          </nav>
          {error ? <p className="pw-error" role="alert">{error}</p> : null}
        </>
      ) : null}

      {view === 'wall' ? (
        <>
          <div className="pw-growth" aria-label="成长概览">
            <span><strong>{onlinePartners.length}</strong> 位伙伴在线，随时能聊</span>
            <span><strong>{chats.filter((c) => c.kind === 'group').length}</strong> 个房间在做项目</span>
            <span><strong>{chats.length}</strong> 段聊天留在本地</span>
            <span><strong>{ledger.filter((i) => i.state === 'completed').length}</strong> 份经验已沉淀</span>
            <span className="pw-growth-note">聊过、做过的都在成长账本里查得到</span>
          </div>
          <div className="pw-tools">
            <label className="pw-search">
              <Search size={15} aria-hidden="true" />
              <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜伙伴名字或擅长的事" aria-label="搜索伙伴" />
            </label>
            <div className="pw-caps" role="group" aria-label="按擅长筛选">
              <button type="button" className={capability === '' ? 'is-active' : ''} onClick={() => setCapability('')}>全部</button>
              {capabilities.map((c) => (
                <button key={c} type="button" className={capability === c ? 'is-active' : ''} onClick={() => setCapability(c)}>{c}</button>
              ))}
            </div>
            <button type="button" className="pw-primary-btn" onClick={openRoomNew} disabled={partners === null}>
              <DoorOpen size={15} />开个房间
            </button>
            <button type="button" className="pw-ghost-btn pw-tools-secondary" onClick={() => openDispatch()}
              disabled={!onlinePartners.length}>
              让{personaName}派活
            </button>
          </div>

          {chats.length ? (
            <section className="pw-chats" aria-label="最近聊过">
              <h3 className="pw-section-title">最近聊过</h3>
              <ul className="pw-chat-list">
                {shownChats.map((c) => {
                  const title = chatTitle(c, partners || []);
                  const faces = c.kind === 'group'
                    ? [personaName, ...c.memberIds.map((id) => partnerById.get(id)?.name || id)]
                    : [title];
                  const direct = c.kind === 'direct'
                    ? partnerById.get(c.partnerId || c.memberIds[0] || '') : undefined;
                  return (
                    <li key={c.id}>
                      <button type="button" className="pw-chat-row" onClick={() => openExistingChat(c)}
                        aria-label={`继续和 ${title} 聊`}>
                        <span className="pw-face-stack" aria-hidden="true">
                          {faces.slice(0, 3).map((name, i) => (
                            <span key={i} className={`pw-face pw-initials${c.kind === 'group' && i === 0 ? ' is-persona' : ''}`}>{initials(name)}</span>
                          ))}
                          {direct ? <span className={`pw-dot${direct.available ? ' is-on' : ''}`} /> : null}
                        </span>
                        <span className="pw-chat-main">
                          <span className="pw-chat-title">
                            <span className="pw-chat-title-text">{title}</span>
                            <em>{c.kind === 'group' ? '房间' : '直接聊'}</em>
                          </span>
                          <span className="pw-chat-preview">{chatPreview(c)}</span>
                        </span>
                        <span className="pw-chat-time">{formatChatTime(c.updatedAt)}</span>
                      </button>
                    </li>
                  );
                })}
              </ul>
              {chats.length > 8 ? (
                <button type="button" className="pw-detail-toggle" onClick={() => setShowAllChats(!showAllChats)}>
                  {showAllChats ? '收起' : `还有 ${chats.length - 8} 段，展开看看`}
                  <ChevronDown size={13} aria-hidden="true" />
                </button>
              ) : null}
            </section>
          ) : chatsError ? (
            <p className="pw-muted" role="status">{chatsError}</p>
          ) : partners?.length ? (
            <p className="pw-muted">还没和伙伴聊过——点一位直接聊，或者开个房间做项目，{personaName}也会在。</p>
          ) : null}

          {partners === null ? (
            <p className="pw-muted"><LoaderCircle className="pw-spin" size={16} /> 正在看看伙伴们在不在…</p>
          ) : partners.length === 0 ? (
            <div className="pw-empty">
              <Users size={28} aria-hidden="true" />
              <strong>这里还空着，等一位伙伴来坐坐</strong>
              <p>把你已经付费的 Bot 接进来，就能直接和它们聊、请它们进房间做项目。启动 nisoo 前设置环境变量
                <code>NISOO_PARTNERS_FILE</code>（伙伴注册表 JSON）或 <code>NISOO_BOT2API_BASE_URL</code>，
                Key 只放环境变量、不进界面。配置说明见仓库 <code>docs/PARTNER-DISPATCH.md</code>。</p>
            </div>
          ) : visible.length === 0 ? (
            <p className="pw-muted">没有符合的伙伴，换个词或清掉筛选试试。</p>
          ) : (
            <>
              <h3 className="pw-section-title">伙伴们，点谁跟谁聊</h3>
              <ul className="pw-grid">
                {visible.map((p) => (
                  <li key={p.id} className={`pw-card${p.available ? '' : ' is-down'}`}>
                    <button type="button" className="pw-card-main" onClick={() => void openDirect(p)}
                      aria-label={p.available ? `直接和 ${p.name} 聊` : `${p.name} 暂时联系不上，点开看看`}>
                      <span className="pw-avatar" aria-hidden="true">{initials(p.name)}
                        <span className={`pw-dot${p.available ? ' is-on' : ''}`} />
                      </span>
                      <span className="pw-name">{p.name}{p.simulated ? <em>模拟</em> : null}</span>
                      <span className="pw-status">
                        {p.available ? (p.inFlight > 0 ? `忙碌中 · 在途 ${p.inFlight} 单` : '在线 · 空闲') : '暂时联系不上'}
                      </span>
                      <span className="pw-tags">{(p.capabilities || []).map((c) => <em key={c}>{c}</em>)}</span>
                    </button>
                    {!p.available && p.detail ? (
                      <div className="pw-detail-wrap">
                        <button type="button" className="pw-detail-toggle" aria-expanded={openDetail === p.id}
                          onClick={() => setOpenDetail(openDetail === p.id ? '' : p.id)}>
                          连接详情<ChevronDown size={13} aria-hidden="true" />
                        </button>
                        {openDetail === p.id ? <p className="pw-detail">{p.detail}</p> : null}
                      </div>
                    ) : null}
                    <div className="pw-card-actions">
                      <button type="button" className="pw-direct-btn" onClick={() => void openDirect(p)}>
                        <MessageCircle size={14} aria-hidden="true" />直接聊
                      </button>
                    </div>
                    <button type="button" className={`pw-pin${pinned.includes(p.id) ? ' is-pinned' : ''}`}
                      onClick={() => togglePin(p.id)} aria-pressed={pinned.includes(p.id)}
                      aria-label={`${pinned.includes(p.id) ? '取消置顶' : '置顶'} ${p.name}`} title="置顶常用伙伴">
                      <Pin size={14} />
                    </button>
                  </li>
                ))}
              </ul>
            </>
          )}
        </>
      ) : null}

      {view === 'room-new' ? (
        <section className="pw-room-new" aria-label="新建房间">
          <div className="pw-view-head">
            <button type="button" className="pw-ghost-btn" onClick={backToWall}>
              <ArrowLeft size={15} />回伙伴墙
            </button>
            <h3>新建房间</h3>
          </div>
          <p className="pw-muted">一个房间专做一个项目：有自己的看板和工作区，伙伴在里面干活、回来汇报。{personaName}的本地脑子也在房间里——她记得你们聊过、做过的事，看着大家聊，时不时插一句她的看法，你不用挨个转述。</p>
          <label className="pw-room-name">房间名（项目名，可选，不填就用成员名字）
            <input value={roomTitle} onChange={(e) => setRoomTitle(e.target.value)}
              maxLength={40} placeholder="例如：官网改版" />
          </label>
          {partners === null ? (
            <p className="pw-muted"><LoaderCircle className="pw-spin" size={16} /> 正在看看伙伴们在不在…</p>
          ) : (partners || []).length === 0 ? (
            <p className="pw-muted">还没有伙伴可请。先把你付费的 Bot 接进来，再回来开房间。</p>
          ) : (
            <ul className="pw-member-picker">
              {(partners || []).map((p) => {
                const selected = roomMembers.includes(p.id);
                return (
                  <li key={p.id}>
                    <button type="button" className={`pw-member${selected ? ' is-selected' : ''}`}
                      disabled={!p.available} aria-pressed={selected}
                      onClick={() => toggleRoomMember(p.id)}>
                      <span className="pw-avatar pw-avatar-sm" aria-hidden="true">{initials(p.name)}
                        <span className={`pw-dot${p.available ? ' is-on' : ''}`} />
                      </span>
                      <span className="pw-member-main">
                        <span className="pw-name">{p.name}{p.simulated ? <em>模拟</em> : null}</span>
                        <span className="pw-status">
                          {p.available
                            ? ((p.capabilities || []).join(' · ') || '在线')
                            : '暂时联系不上，这次先不请它'}
                        </span>
                      </span>
                      <span className="pw-member-check" aria-hidden="true">
                        {selected ? <Check size={15} /> : null}
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
          <div className="pw-lead-pick">
            <span className="pw-lead-pick-title">谁来当主</span>
            <p className="pw-muted">默认由{personaName}当主：她的本地脑子记得上下文，你在房间里说的话先给她，她来安排——把活拆给副手们并行做、汇总回来汇报，也可以不拆，自己做或先和你讨论。想绕过主，@ 某位就行。之后随时能换主，上下文、看板、工作区都不丢。</p>
            <div className="pw-lead-options" role="radiogroup" aria-label="选房间的主">
              <button type="button" role="radio" aria-checked={newRoomLeadId === PERSONA_LEAD_ID}
                className={`pw-lead-option${newRoomLeadId === PERSONA_LEAD_ID ? ' is-selected' : ''}`}
                onClick={() => setNewRoomLeadId(PERSONA_LEAD_ID)}>
                {personaAvatarUrl
                  ? <img className="pw-strip-avatar" src={personaAvatarUrl} alt="" />
                  : <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(personaName)}</span>}
                <span>{personaName}<em>本地脑子 · 默认主</em></span>
                {newRoomLeadId === PERSONA_LEAD_ID ? <Check size={15} aria-hidden="true" /> : null}
              </button>
              {roomMembers.map((id) => {
                const p = partnerById.get(id);
                if (!p) return null;
                const selected = newRoomLeadId === id;
                return (
                  <button key={id} type="button" role="radio" aria-checked={selected}
                    className={`pw-lead-option${selected ? ' is-selected' : ''}`}
                    onClick={() => setNewRoomLeadId(id)}>
                    <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(p.name)}</span>
                    <span>{p.name}</span>
                    {selected ? <Check size={15} aria-hidden="true" /> : null}
                  </button>
                );
              })}
            </div>
            {!roomMembers.length ? <p className="pw-muted">先选伙伴进来，才能请其中一位当主；不选的话就由{personaName}（本地脑子）当主。</p> : null}
          </div>
          {roomError ? <p className="pw-error" role="alert">{roomError}</p> : null}
          <div className="pw-room-foot">
            <span className="pw-muted" role="status">
              {roomMembers.length === 0
                ? `还没选人，${personaName}已经在等了`
                : `已选 ${roomMembers.length} 位，${newRoomLeadId === PERSONA_LEAD_ID ? personaName : (partnerById.get(newRoomLeadId)?.name || personaName)} 当主`}
            </span>
            <button type="button" className="pw-primary-btn" onClick={() => void submitRoom()}
              disabled={!roomMembers.length || creatingRoom}>
              {creatingRoom ? <LoaderCircle className="pw-spin" size={16} /> : <DoorOpen size={16} />}
              {creatingRoom ? '正在开房间…' : '开房间'}
            </button>
          </div>
        </section>
      ) : null}

      {view === 'chat' ? (
        <section className="pw-chat" aria-label={isRoom ? `房间 ${chatName}` : `和 ${chatName} 直接聊`}>
          <header className="pw-chat-head">
            <button type="button" className="pw-ghost-btn pw-back-btn" onClick={backToWall}>
              <ArrowLeft size={15} />伙伴墙
            </button>
            <div className="pw-chat-head-main">
              <h3>{chatName}</h3>
              <p>
                {isRoom
                  ? `${memberPartners.length} 位伙伴 + ${personaName}都在房间里 · ${leadName} 当主`
                  : directPartner
                    ? (directPartner.available ? '在线 · 直接聊，不用经过任何人' : '暂时联系不上')
                    : '直接聊'}
              </p>
            </div>
            {isRoom ? (
              <div className="pw-member-strip" aria-label="房间成员，点一位可以换主">
                <button type="button"
                  className={`pw-strip-member is-persona${leadId === PERSONA_LEAD_ID ? ' is-lead' : ''}`}
                  title={leadId === PERSONA_LEAD_ID ? `${personaName}是主` : `点开换主（现在 ${leadName} 当主）`}
                  aria-label={leadId === PERSONA_LEAD_ID ? `${personaName}，房间的主，点开换主` : `${personaName}，点开换主`}
                  onClick={() => { setLeadError(''); setLeadPickerOpen(!leadPickerOpen); }}>
                  <span className="pw-strip-avatar-wrap">
                    {personaAvatarUrl
                      ? <img className="pw-strip-avatar" src={personaAvatarUrl} alt="" />
                      : <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(personaName)}</span>}
                    {leadId === PERSONA_LEAD_ID ? <span className="pw-lead-badge">主</span> : null}
                  </span>
                  <span>{personaName}</span>
                </button>
                {memberPartners.map((p) => (
                  <button key={p.id} type="button"
                    className={`pw-strip-member${leadId === p.id ? ' is-lead' : ''}`}
                    title={leadId === p.id ? `${p.name}是主` : `${p.name} · ${p.available ? '在线' : '暂时联系不上'} · 点开换主`}
                    aria-label={leadId === p.id ? `${p.name}，房间的主，点开换主` : `${p.name}，点开换主`}
                    onClick={() => { setLeadError(''); setLeadPickerOpen(!leadPickerOpen); }}>
                    <span className="pw-strip-avatar-wrap">
                      <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(p.name)}
                        <span className={`pw-dot${p.available ? ' is-on' : ''}`} />
                      </span>
                      {leadId === p.id ? <span className="pw-lead-badge">主</span> : null}
                    </span>
                    <span>{p.name}</span>
                  </button>
                ))}
              </div>
            ) : directPartner ? (
              <span className="pw-avatar pw-avatar-sm" aria-hidden="true">{initials(directPartner.name)}
                <span className={`pw-dot${directPartner.available ? ' is-on' : ''}`} />
              </span>
            ) : null}
          </header>

          {isRoom && leadPickerOpen ? (
            <div className="pw-lead-panel" aria-label="换主">
              <div className="pw-lead-panel-head">
                <strong>谁来当主</strong>
                <span className="pw-muted">换主不丢上下文、看板和工作区；你说的话默认给主，@ 某位绕过主直达。</span>
              </div>
              <div className="pw-lead-options" role="radiogroup" aria-label="选房间的主">
                <button type="button" role="radio" aria-checked={leadId === PERSONA_LEAD_ID}
                  className={`pw-lead-option${leadId === PERSONA_LEAD_ID ? ' is-selected' : ''}`}
                  disabled={changingLead} onClick={() => void changeLead(PERSONA_LEAD_ID)}>
                  {personaAvatarUrl
                    ? <img className="pw-strip-avatar" src={personaAvatarUrl} alt="" />
                    : <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(personaName)}</span>}
                  <span>{personaName}<em>本地脑子 · 默认主</em></span>
                  {leadId === PERSONA_LEAD_ID ? <span className="pw-lead-badge is-inline">主</span> : null}
                </button>
                {memberPartners.map((p) => (
                  <button key={p.id} type="button" role="radio" aria-checked={leadId === p.id}
                    className={`pw-lead-option${leadId === p.id ? ' is-selected' : ''}`}
                    disabled={changingLead} onClick={() => void changeLead(p.id)}>
                    <span className="pw-strip-avatar pw-initials" aria-hidden="true">{initials(p.name)}</span>
                    <span>{p.name}{p.available ? null : <em>暂时联系不上</em>}</span>
                    {leadId === p.id ? <span className="pw-lead-badge is-inline">主</span> : null}
                  </button>
                ))}
              </div>
              {changingLead ? <p className="pw-muted" role="status"><LoaderCircle className="pw-spin" size={14} /> 正在换主…</p> : null}
              {leadError ? <p className="pw-error" role="alert">{leadError}</p> : null}
            </div>
          ) : null}

          {isRoom ? (
            <nav className="pw-room-tabs" role="tablist" aria-label="房间视图">
              <button type="button" role="tab" aria-selected={roomTab === 'messages'}
                className={roomTab === 'messages' ? 'is-active' : ''} onClick={() => openRoomTab('messages')}>
                <MessagesSquare size={15} aria-hidden="true" />消息
              </button>
              <button type="button" role="tab" aria-selected={roomTab === 'board'}
                className={roomTab === 'board' ? 'is-active' : ''} onClick={() => openRoomTab('board')}>
                <SquareKanban size={15} aria-hidden="true" />看板
                {tasksLoaded && tasks.length ? <span className="pw-badge">{tasks.filter((t) => t.status !== 'done').length}</span> : null}
              </button>
              <button type="button" role="tab" aria-selected={roomTab === 'workspace'}
                className={roomTab === 'workspace' ? 'is-active' : ''} onClick={() => openRoomTab('workspace')}>
                <FolderOpen size={15} aria-hidden="true" />工作区
                {filesLoaded && files.length ? <span className="pw-badge">{files.length}</span> : null}
              </button>
            </nav>
          ) : null}

          {directPartner && !directPartner.available ? (
            <p className="pw-chat-banner" role="status">
              {directPartner.name} 暂时联系不上{chat ? '，发出去的消息可能要等它回来才回' : ''}。
              {directPartner.detail ? <span className="pw-chat-banner-detail">{directPartner.detail}</span> : null}
            </p>
          ) : null}
          {chatError ? (
            <p className="pw-error pw-chat-error" role="alert">
              {chatError}
              {!chat && directPartner ? (
                <button type="button" className="pw-resend" onClick={() => void createDirect(directPartner)} disabled={chatLoading}>
                  <RotateCcw size={12} />再试一次
                </button>
              ) : chat && !messages.length ? (
                <button type="button" className="pw-resend" onClick={() => void loadInto(chat, directPartner)} disabled={chatLoading}>
                  <RotateCcw size={12} />重新拉取
                </button>
              ) : null}
            </p>
          ) : null}

          {!isRoom || roomTab === 'messages' ? (
            <>
              <div className="pw-messages" role="log" aria-label="聊天记录">
                {chatLoading && !messages.length ? (
                  <p className="pw-muted pw-chat-empty"><LoaderCircle className="pw-spin" size={16} /> 正在把聊天拉回来…</p>
                ) : !messages.length ? (
                  <div className="pw-chat-empty">
                    {isRoom ? <DoorOpen size={26} aria-hidden="true" /> : <MessagesSquare size={26} aria-hidden="true" />}
                    <strong>{isRoom ? '房间开好了' : `和 ${chatName} 还没聊过`}</strong>
                    <p>{isRoom
                      ? `这个房间专做「${chatName}」。说说要做成什么样，${leadName}（主）来安排——拆给副手们并行做，或者自己做；想单独叫谁，@ 它就行。干完的活会回来汇报，看板和工作区都在上面。`
                      : '打个招呼，或者直接把想聊的说出来。'}</p>
                  </div>
                ) : (
                  <ul className="pw-msg-list">{messages.map(renderMessage)}</ul>
                )}
                {sending ? (
                  <p className="pw-typing" role="status">
                    <LoaderCircle className="pw-spin" size={14} />
                    {!isRoom
                      ? `${directPartner?.name || chatName} 正在回…`
                      : sendingTo
                        ? `只叫了 ${sendingTo}，正在等它回…`
                        : `${leadName}（主）正在看，${personaName}也在房间里…`}
                  </p>
                ) : null}
                <div ref={messagesEndRef} />
              </div>

              {callNote ? <p className="pw-call-note" role="status"><AtSign size={13} aria-hidden="true" />{callNote}</p> : null}
              <div className="pw-composer-wrap">
                {mention && mentionOptions.length ? (
                  <ul className="pw-mention-list" role="listbox" aria-label="点名一位">
                    {mentionOptions.map((c, i) => (
                      <li key={c.id}>
                        <button type="button" role="option" aria-selected={i === mentionIndex}
                          className={`pw-mention-option${i === mentionIndex ? ' is-active' : ''}`}
                          onMouseDown={(e) => { e.preventDefault(); pickMention(c); }}
                          onMouseEnter={() => setMentionIndex(i)}>
                          {c.isPersona && personaAvatarUrl
                            ? <img className="pw-strip-avatar pw-mention-avatar" src={personaAvatarUrl} alt="" />
                            : <span className="pw-strip-avatar pw-mention-avatar pw-initials" aria-hidden="true">{initials(c.name)}</span>}
                          <span className="pw-mention-name">{c.name}</span>
                          {c.id === leadId ? <span className="pw-lead-badge is-inline">主</span> : null}
                          <span className="pw-mention-hint">{c.isPersona ? '她也在房间里' : c.id === leadId ? '主来安排' : '绕过主，直达它'}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                ) : null}
                <form className="pw-composer" onSubmit={(e) => { e.preventDefault(); void sendMessage(); }}>
                  <textarea
                    ref={composerRef}
                    value={draft}
                    onChange={(e) => onDraftChange(e.target.value, e.target.selectionStart ?? e.target.value.length)}
                    onSelect={(e) => {
                      if (!isRoom) return;
                      const el = e.currentTarget;
                      setMention(mentionQueryAt(el.value, el.selectionStart ?? el.value.length));
                    }}
                    onBlur={() => setMention(null)}
                    rows={2}
                    disabled={!chat || chatLoading}
                    placeholder={!chat
                      ? (chatLoading ? '正在连上…' : '还没连上，上面点再试一次')
                      : isRoom
                        ? `说给 ${leadName}（主）听，它来安排；@ 某位绕过主直达…`
                        : `和 ${chatName} 说点什么…`}
                    aria-label="输入消息"
                    onKeyDown={(e) => {
                      if (mention && mentionOptions.length && !e.nativeEvent.isComposing) {
                        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                          e.preventDefault();
                          const d = e.key === 'ArrowDown' ? 1 : -1;
                          setMentionIndex((i) => (i + d + mentionOptions.length) % mentionOptions.length);
                          return;
                        }
                        if (e.key === 'Enter' || e.key === 'Tab') {
                          e.preventDefault();
                          pickMention(mentionOptions[Math.min(mentionIndex, mentionOptions.length - 1)]);
                          return;
                        }
                        if (e.key === 'Escape') { e.preventDefault(); setMention(null); return; }
                      }
                      if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                        e.preventDefault(); void sendMessage();
                      }
                    }}
                  />
                  <button type="submit" className="pw-primary-btn pw-send-btn"
                    disabled={!chat || chatLoading || sending || !draft.trim()}>
                    {sending ? <LoaderCircle className="pw-spin" size={16} /> : <Send size={16} />}
                    {sending ? '发送中' : '发送'}
                  </button>
                </form>
                {isRoom ? (
                  <p className="pw-composer-hint">不 @ 就发给主（{leadName}），由它安排；输入 @ 点名一位副手，这句只叫它，不打扰其他人。</p>
                ) : null}
              </div>
            </>
          ) : null}

          {isRoom && roomTab === 'board' ? (
            <section className="pw-board" aria-label="任务看板">
              <form className="pw-task-new" onSubmit={(e) => void submitTask(e)}>
                <input value={newTaskTitle} onChange={(e) => setNewTaskTitle(e.target.value)}
                  maxLength={80} placeholder="加一张卡：要做成什么事" aria-label="新卡片标题" />
                <select value={newTaskAssignee} onChange={(e) => setNewTaskAssignee(e.target.value)}
                  aria-label="这张卡交给谁">
                  <option value="">先不指派</option>
                  {memberPartners.map((p) => (
                    <option key={p.id} value={p.id} disabled={!p.available}>
                      交给 {p.name}{p.id === leadId ? '（主）' : ''}{p.available ? '' : '（暂时联系不上）'}
                    </option>
                  ))}
                </select>
                <button type="submit" className="pw-primary-btn" disabled={creatingTask || !newTaskTitle.trim()}>
                  {creatingTask ? <LoaderCircle className="pw-spin" size={15} /> : <Plus size={15} />}建卡
                </button>
                <button type="button" className="pw-ghost-btn" disabled={tasksLoading}
                  onClick={() => chat && void loadTasks(chat.id)}>
                  <RefreshCw size={14} />刷新
                </button>
              </form>
              {tasksError ? (
                <p className="pw-error pw-chat-error" role="alert">{tasksError}
                  <button type="button" className="pw-resend" disabled={tasksLoading}
                    onClick={() => chat && void loadTasks(chat.id)}>
                    <RotateCcw size={12} />再试一次
                  </button>
                </p>
              ) : null}
              {tasksLoading && !tasksLoaded ? (
                <p className="pw-muted pw-chat-empty"><LoaderCircle className="pw-spin" size={16} /> 正在把看板拉回来…</p>
              ) : tasksLoaded && !tasks.length && !tasksError ? (
                <div className="pw-chat-empty">
                  <SquareKanban size={26} aria-hidden="true" />
                  <strong>看板还空着</strong>
                  <p>在上面加第一张卡，或者回消息里跟{leadName}（主）说要做什么，它拆好的活也会落到这块看板上。</p>
                </div>
              ) : (
                <div className="pw-board-cols">
                  {groupRoomTasks(tasks).map((col) => (
                    <section key={col.status} className={`pw-board-col is-${col.status}`} aria-label={`${col.label}，${col.tasks.length} 张`}>
                      <h4>{col.label}<span>{col.tasks.length}</span></h4>
                      {col.tasks.length ? (
                        <ul className="pw-task-list">
                          {col.tasks.map((task) => {
                            const assignee = task.assigneeId
                              ? partnerById.get(task.assigneeId) : undefined;
                            const assigneeName = task.assigneeId === PERSONA_LEAD_ID
                              ? personaName : (assignee?.name || task.assigneeId || '');
                            const running = runningTaskId === task.id;
                            return (
                              <li key={task.id} className="pw-task-card">
                                <strong>{task.title}</strong>
                                {task.detail ? <p>{task.detail}</p> : null}
                                <span className="pw-task-meta">
                                  {assigneeName ? (
                                    <span className="pw-task-assignee">
                                      <span className="pw-task-avatar pw-initials" aria-hidden="true">{initials(assigneeName)}</span>
                                      {assigneeName}{task.assigneeId === leadId ? '（主）' : ''}
                                    </span>
                                  ) : <span>还没指派</span>}
                                  <span>{roomTaskStatusLabel(task.status)}</span>
                                  {task.updatedAt ? <span>{formatChatTime(task.updatedAt)}</span> : null}
                                </span>
                                <span className="pw-task-actions">
                                  <button type="button" className="pw-task-run"
                                    disabled={running || Boolean(runningTaskId) || !task.assigneeId || task.status === 'doing'}
                                    title={!task.assigneeId ? '先指派一位伙伴，才能让它开工' : undefined}
                                    onClick={() => void runTask(task)}>
                                    {running ? <LoaderCircle className="pw-spin" size={13} /> : <Play size={13} />}
                                    {running ? '干活中…' : task.status === 'done' ? '再跑一次' : '让它开工'}
                                  </button>
                                  {roomTaskTransitions(task.status).map((t) => (
                                    <button key={t.status} type="button" className="pw-task-move"
                                      disabled={busyTaskId === task.id}
                                      onClick={() => void moveTask(task, t.status)}>
                                      {t.label}
                                    </button>
                                  ))}
                                </span>
                                {running ? <span className="pw-task-running" role="status">干完会回房间汇报，看板也会同步。</span> : null}
                              </li>
                            );
                          })}
                        </ul>
                      ) : <p className="pw-board-empty">空着</p>}
                    </section>
                  ))}
                </div>
              )}
            </section>
          ) : null}

          {isRoom && roomTab === 'workspace' ? (
            <section className="pw-workspace" aria-label="房间工作区">
              <div className="pw-workspace-head">
                <p className="pw-muted">
                  这个房间自己的工作区，伙伴做出的文件和产物都放在这里（只读查看）。
                  {chat?.room?.workspacePath ? <span className="pw-workspace-path">{chat.room.workspacePath}</span> : null}
                </p>
                <button type="button" className="pw-ghost-btn" disabled={filesLoading}
                  onClick={() => chat && void loadFiles(chat.id)}>
                  <RefreshCw size={14} />刷新
                </button>
              </div>
              {filesError ? (
                <p className="pw-error pw-chat-error" role="alert">{filesError}
                  <button type="button" className="pw-resend" disabled={filesLoading}
                    onClick={() => chat && void loadFiles(chat.id)}>
                    <RotateCcw size={12} />再试一次
                  </button>
                </p>
              ) : null}
              {openFile ? (
                <article className="pw-file-view" aria-label={`文件 ${openFile.name}`}>
                  <header>
                    <button type="button" className="pw-ghost-btn" onClick={() => setOpenFile(null)}>
                      <ArrowLeft size={14} />回文件列表
                    </button>
                    <strong>{openFile.name}</strong>
                  </header>
                  {openFile.content
                    ? <pre>{openFile.content}</pre>
                    : <p className="pw-muted">这个文件是空的，或者不是能直接看的文本。</p>}
                </article>
              ) : filesLoading && !filesLoaded ? (
                <p className="pw-muted pw-chat-empty"><LoaderCircle className="pw-spin" size={16} /> 正在看看工作区里有什么…</p>
              ) : filesLoaded && !files.length && !filesError ? (
                <div className="pw-chat-empty">
                  <FolderOpen size={26} aria-hidden="true" />
                  <strong>工作区还空着</strong>
                  <p>伙伴在这个房间做出的文件会出现在这里。先在消息里跟{leadName}（主）说要做什么，或去看板加一张卡让它开工。</p>
                </div>
              ) : (
                <ul className="pw-file-list">
                  {files.map((f) => (
                    <li key={f.name}>
                      <button type="button" className="pw-file-row" disabled={Boolean(fileLoading)}
                        onClick={() => void openRoomFile(f)} aria-label={`打开文件 ${f.name}`}>
                        <FileText size={17} aria-hidden="true" />
                        <span className="pw-file-main">
                          <span className="pw-file-name">{f.name}</span>
                          <span className="pw-file-meta">
                            {formatFileSize(f.size)}{f.updatedAt ? ` · ${formatChatTime(f.updatedAt)}` : ''}
                          </span>
                        </span>
                        {fileLoading === f.name ? <LoaderCircle className="pw-spin" size={15} /> : null}
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </section>
          ) : null}
        </section>
      ) : null}

      {view === 'dispatch' ? (
        <form className="pw-dispatch" onSubmit={(e) => void submit(e)}>
          <div className="pw-view-head">
            <button type="button" className="pw-ghost-btn" onClick={() => setView('wall')}>
              <ArrowLeft size={15} />回伙伴墙
            </button>
            <h3>让{personaName}派活</h3>
          </div>
          <p className="pw-muted">一屏只填这一单。默认让{personaName}按擅长选人，你不用自己挑 Bot；这一单的结果和你的拍板都会沉淀进成长账本，下次她就更有数。</p>
          <label>这一单要做成什么事（一个可判定的目标）
            <textarea value={goal} onChange={(e) => setGoal(e.target.value)} required rows={3} autoFocus
              placeholder="例如：复核这份方案的风险点，给出结论" />
          </label>
          <label>背景（可选，伙伴只拿到这一单的背景）
            <textarea value={context} onChange={(e) => setContext(e.target.value)} rows={3} />
          </label>
          <div className="pw-form-row">
            <label>交给谁
              <select value={partnerId} onChange={(e) => setPartnerId(e.target.value)}>
                <option value="">让{personaName}选（按擅长匹配）</option>
                {(partners || []).map((p) => (
                  <option key={p.id} value={p.id} disabled={!p.available}>{p.name}{p.available ? '' : '（不可用）'}</option>
                ))}
              </select>
            </label>
            <label>需要擅长
              <select value={cap} onChange={(e) => setCap(e.target.value)}>
                <option value="">不限</option>
                {capabilities.map((c) => <option key={c} value={c}>{c}</option>)}
              </select>
            </label>
            <label className="pw-check">
              <input type="checkbox" checked={stream} onChange={(e) => setStream(e.target.checked)} />流式返回
            </label>
            <button type="submit" className="pw-primary-btn" disabled={dispatching || !goal.trim() || !(partners || []).some((p) => p.available)}>
              {dispatching ? <LoaderCircle className="pw-spin" size={16} /> : <Send size={16} />}
              {dispatching ? `伙伴干活中… ${formatDuration(elapsed)}` : '交出去'}
            </button>
          </div>
          {dispatching ? <p className="pw-muted" role="status">{personaName}已经把单子递出去了，在途 {formatDuration(elapsed)}，回来先给你拍板。</p> : null}
        </form>
      ) : null}

      {view === 'decision' ? (
        result ? (
          <article className="pw-decision" aria-label="等你拍板">
            <h3>{decided === 'approved' ? '已记账落地' : decided === 'rejected' ? '已打回' : '等你拍板'}</h3>
            {result.summary ? <p className="pw-summary">{result.summary}</p> : null}
            <p className="pw-muted">为什么交给它：{result.selectionWhy} · 耗时 {formatDuration(result.durationMs)}
              {result.streamChunks ? ` · 流式 ${result.streamChunks} 段` : ''}</p>
            <p className="pw-muted">{ledgerBillingLine({ usage: result.usage, costEstimate: result.costEstimate, costCurrency: result.costCurrency, costNote: result.costNote })}</p>
            {result.result ? <blockquote className="pw-result">{result.result}</blockquote> : null}
            {result.error ? <p className="pw-error" role="alert">{result.error}</p> : null}
            {result.attempts?.length ? (
              <details className="pw-attempts-wrap">
                <summary>办理过程（{result.attempts.length} 次尝试）</summary>
                <ul className="pw-attempts">
                  {result.attempts.map((a, i) => (
                    <li key={i}>{a.ok ? '✓' : '✗'} {a.partnerId} · {formatDuration(a.durationMs)}{a.error ? ` · ${a.error}` : ''}</li>
                  ))}
                </ul>
              </details>
            ) : null}
            {!decided ? (
              <div className="pw-decide-row">
                <input value={note} onChange={(e) => setNote(e.target.value)} placeholder="打回时说一句原因（可选）" aria-label="打回原因" />
                <button type="button" className="pw-primary-btn" disabled={deciding} onClick={() => void decide('approve')}>
                  <Check size={16} />批准记账
                </button>
                <button type="button" className="pw-ghost-btn" disabled={deciding} onClick={() => void decide('reject')}>
                  <Undo2 size={16} />打回
                </button>
              </div>
            ) : (
              <>
                <p className="pw-muted">{decided === 'approved' ? '这一单已经沉淀进成长账本，下次她会记得。' : '这一单已打回，不记账。'}</p>
                <div className="pw-decide-row">
                  <button type="button" className="pw-primary-btn" onClick={() => { setGoal(''); setContext(''); setView('dispatch'); }}>
                    <Send size={15} />再派一单
                  </button>
                  <button type="button" className="pw-ghost-btn" onClick={() => setView('ledger')}>看成长账本</button>
                </div>
              </>
            )}
          </article>
        ) : (
          <div className="pw-empty">
            <Check size={28} aria-hidden="true" />
            <strong>没有等你拍板的单</strong>
            <p>{pendingCount > 0
              ? `成长账本里有 ${pendingCount} 单还在等拍板（可能是上次没处理完的），去成长账本里看。`
              : `交出去的活回来后，${personaName}会把结果放在这里等你批准或打回。`}</p>
            <button type="button" className="pw-primary-btn" onClick={() => openDispatch()}>
              <Send size={15} />让{personaName}派活
            </button>
          </div>
        )
      ) : null}

      {view === 'ledger' ? (
        <section className="pw-ledger" aria-label="成长账本">
          <h3>成长账本</h3>
          <LocalPrivacyCard variant="compact" />
          {ledger.length === 0 ? <p className="pw-muted">还没有沉淀。派出去的活、谁干的、你批没批、学到了什么，都记在这里——这是她在本地成长的证据，换任何 Bot 都带得走。</p> : (
            <ul>
              {ledger.map((item) => {
                const d = parseLedgerDetail(item);
                const open = openLedger === item.delegationId;
                return (
                  <li key={item.delegationId} className="pw-ledger-item">
                    <button type="button" className="pw-ledger-head" aria-expanded={open}
                      onClick={() => setOpenLedger(open ? '' : item.delegationId)}>
                      <span className={`pw-state is-${item.state}`}>{ledgerStateLabel(item.state)}</span>
                      <span className="pw-ledger-goal">{item.goal}</span>
                      <span className="pw-muted">{item.fromAgent} → {item.toAgent} · {formatDuration(d.durationMs)} · {new Date(item.createdAt).toLocaleString()}</span>
                      <span className="pw-ledger-billing">{ledgerItemBillingLine(item)}</span>
                    </button>
                    {open ? (
                      <div className="pw-ledger-detail">
                        {d.summary ? <p>{d.summary}</p> : null}
                        {d.result ? <blockquote className="pw-result">{d.result}</blockquote> : null}
                        {d.selectionWhy ? <p className="pw-muted">为什么交给它：{d.selectionWhy}</p> : null}
                        {d.attempts?.length ? (
                          <ul className="pw-attempts">{d.attempts.map((a, i) => (
                            <li key={i}>{a.ok ? '✓' : '✗'} {a.partnerId} · {formatDuration(a.durationMs)}{a.error ? ` · ${a.error}` : ''}</li>))}
                          </ul>) : null}
                        <p className="pw-muted">{ledgerItemBillingLine(item)}</p>
                        {item.errorMessage ? <p className="pw-muted">备注：{item.errorMessage}</p> : null}
                      </div>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      ) : null}
    </section>
  );
}
