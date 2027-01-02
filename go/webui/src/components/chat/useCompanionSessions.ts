import { useToast } from '@ai-design-system/react';
import { type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '../../lib/api';
import { pushUndoableToast } from '../ui';
import { multiSessionStore } from './multiSessionStore';
import type { ChatAttachment, ChatMessage, ChatToolStep, CompanionSession } from './types';

export function useCompanionSessions({
  personaId,
  activeStyleId,
  bubbleMode,
  autoTts,
  setPersonaId,
  setBubbleMode,
  setAutoTts,
  setMessages,
  setError,
}: {
  personaId: string;
  activeStyleId: string;
  bubbleMode: boolean;
  autoTts: boolean;
  setPersonaId: Dispatch<SetStateAction<string>>;
  setBubbleMode: Dispatch<SetStateAction<boolean>>;
  setAutoTts: Dispatch<SetStateAction<boolean>>;
  setMessages: Dispatch<SetStateAction<ChatMessage[]>>;
  setError: Dispatch<SetStateAction<string>>;
}) {
  const toast = useToast();
  const [sessions, setSessions] = useState<CompanionSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState('');
  const [sessionQuery, setSessionQuery] = useState('');
  const listAbortRef = useRef<AbortController | null>(null);
  const listSeqRef = useRef(0);
  const openAbortRef = useRef<AbortController | null>(null);
  const openSeqRef = useRef(0);
  const didMountQueryRef = useRef(false);
  const sessionsRef = useRef(sessions);
  sessionsRef.current = sessions;
  const activeSessionIdRef = useRef(activeSessionId);
  activeSessionIdRef.current = activeSessionId;
  const pendingDeletesRef = useRef<Map<string, { commitNow: () => void }>>(new Map());

  const flushPendingSessionDeletes = useCallback(() => {
    const map = pendingDeletesRef.current;
    if (!map.size) return;
    const entries = Array.from(map.values());
    map.clear();
    for (const entry of entries) entry.commitNow();
  }, []);

  useEffect(() => {
    window.addEventListener('pagehide', flushPendingSessionDeletes);
    return () => {
      window.removeEventListener('pagehide', flushPendingSessionDeletes);
      flushPendingSessionDeletes();
      listAbortRef.current?.abort();
      openAbortRef.current?.abort();
    };
  }, [flushPendingSessionDeletes]);

  const loadSessionsList = useCallback(async (q?: string) => {
    listAbortRef.current?.abort();
    const controller = new AbortController();
    listAbortRef.current = controller;
    const seq = ++listSeqRef.current;
    try {
      const qs = new URLSearchParams();
      qs.set('excludeEmpty', '1');
      if (q && q.trim()) qs.set('q', q.trim());
      const res = await apiRequest<{ items?: CompanionSession[] }>(
        `/api/v1/chat/sessions?${qs.toString()}`,
        { signal: controller.signal },
      );
      if (controller.signal.aborted || listSeqRef.current !== seq) return [];
      const list = Array.isArray(res.items) ? res.items : [];
      setSessions(list);
      return list;
    } catch {
      return [];
    }
  }, []);

  const openSession = useCallback(async (sessionId: string) => {
    if (!sessionId) return;
    openAbortRef.current?.abort();
    const controller = new AbortController();
    openAbortRef.current = controller;
    const seq = ++openSeqRef.current;
    multiSessionStore.markRead(sessionId);
    setError(multiSessionStore.getError(sessionId));
    // 0ms instant switch from hot multi-session pool (preserves live background streams without flicker).
    const cachedMsgs = multiSessionStore.getMessages(sessionId);
    if (cachedMsgs) {
      setActiveSessionId(sessionId);
      setMessages(cachedMsgs);
      if (multiSessionStore.isStreaming(sessionId)) {
        return;
      }
    }
    try {
      const cleanSessionId = sessionId.replace(/^mobile:/, '');
      const detail = await apiRequest<{
        session: CompanionSession;
        messages: Array<{
          id: string;
          role: 'user' | 'assistant';
          content: string;
          mood?: string;
          innerThought?: string;
          segments?: string[];
          images?: string[];
          attachments?: ChatAttachment[];
          toolSteps?: ChatToolStep[];
          createdAt: string;
        }>;
      }>(`/api/v1/chat/sessions/${encodeURIComponent(cleanSessionId)}`, { signal: controller.signal });
      if (controller.signal.aborted || openSeqRef.current !== seq) return;
      setActiveSessionId(detail.session.id);
      if (detail.session.personaId) setPersonaId(detail.session.personaId);
      setBubbleMode(detail.session.bubbleMode);
      setAutoTts(detail.session.autoTts);
      if (detail.session.engineId) {
        multiSessionStore.setSessionMeta(detail.session.id, {
          agent: detail.session.engineId,
          projectId: detail.session.projectId || '',
          ...(detail.session.nativeThreadId
            ? { threadAgent: detail.session.engineId, threadId: detail.session.nativeThreadId }
            : {}),
        });
      }
      setSessions((prev) =>
        prev.some((s) => s.id === detail.session.id)
          ? prev.map((s) => (s.id === detail.session.id ? { ...s, ...detail.session } : s))
          : [detail.session, ...prev],
      );
      const mapped: ChatMessage[] = (detail.messages || []).map((m) => ({
        id: m.id,
        role: m.role,
        text: m.content,
        mood: m.mood,
        innerThought: m.innerThought,
        segments: m.segments,
        images: m.images,
        attachments: m.attachments,
        toolSteps: Array.isArray(m.toolSteps) && m.toolSteps.length > 0 ? m.toolSteps : undefined,
        createdAt: Date.parse(m.createdAt) || Date.now(),
      }));
      const effective = multiSessionStore.hydrateFromServer(detail.session.id, mapped);
      setMessages(effective);
    } catch (err) {
      if (err instanceof Error && err.name === 'AbortError') return;
      if (openSeqRef.current === seq) {
        setError(err instanceof Error ? err.message : '打开历史会话失败');
      }
    }
  }, [setAutoTts, setBubbleMode, setError, setMessages, setPersonaId]);

  // Draft-first: switch into an unsaved empty canvas without persisting a zombie "新对话" row.
  const startDraftSession = useCallback((overridePersona?: string) => {
    openAbortRef.current?.abort();
    setError('');
    if (overridePersona) {
      setPersonaId(overridePersona);
    }
    setActiveSessionId('');
    setMessages([]);
  }, [setError, setMessages, setPersonaId]);

  const createNewSession = useCallback(async (
    overridePersona?: string,
    initialAgent?: string,
    projectId?: string,
    opts?: { isEphemeral?: boolean; engineId?: string; title?: string },
  ) => {
    setError('');
    const targetPersona = overridePersona || personaId;
    const resolvedEngine = (opts?.engineId || (initialAgent && initialAgent !== 'default' ? initialAgent : '')).trim().toLowerCase();
    try {
      const created = await apiRequest<CompanionSession>('/api/v1/chat/sessions', {
        method: 'POST',
        body: JSON.stringify({
          personaId: targetPersona,
          projectId: opts?.isEphemeral ? '' : (projectId || ''),
          engineId: resolvedEngine,
          isEphemeral: Boolean(opts?.isEphemeral),
          title: opts?.title || '',
          styleId: activeStyleId,
          bubbleMode,
          autoTts,
        }),
      });
      multiSessionStore.setMessages(created.id, []);
      if (resolvedEngine) {
        multiSessionStore.setSessionMeta(created.id, { agent: resolvedEngine, projectId: created.projectId || '' });
      }
      setActiveSessionId(created.id);
      setMessages([]);
      setSessions((prev) => [created, ...prev.filter((s) => s.id !== created.id)]);
      return created.id;
    } catch {
      setActiveSessionId('');
      setMessages([]);
      return '';
    }
  }, [activeStyleId, autoTts, bubbleMode, personaId, setError, setMessages]);

  const promoteEphemeralSession = useCallback(async (sessId: string, projectId: string) => {
    if (!sessId) return null;
    try {
      const res = await apiRequest<{ session: CompanionSession }>(
        `/api/v1/chat/sessions/${encodeURIComponent(sessId)}/promote-project`,
        {
          method: 'POST',
          body: JSON.stringify({ projectId: projectId || 'default' }),
        },
      );
      const updated = res.session;
      if (updated?.id) {
        setSessions((prev) =>
          prev.map((s) =>
            s.id === updated.id ? { ...s, ...updated, isEphemeral: Boolean(updated.isEphemeral) } : s,
          ),
        );
      }
      return updated || null;
    } catch (err) {
      setError(err instanceof Error ? err.message : '转入项目失败');
      return null;
    }
  }, [setError]);

  const handoffSessionDeliverable = useCallback(async (
    sourceSessionId: string,
    payload: {
      targetSessionId?: string;
      targetPersonaId?: string;
      targetEngineId?: string;
      targetProjectId?: string;
      messageText?: string;
      openNewSession?: boolean;
      title?: string;
    },
  ) => {
    if (!sourceSessionId) return null;
    try {
      const res = await apiRequest<{
        sourceSessionId: string;
        targetSession: CompanionSession;
      }>(`/api/v1/chat/sessions/${encodeURIComponent(sourceSessionId)}/handoff`, {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      if (res.targetSession?.id) {
        setSessions((prev) => [res.targetSession, ...prev.filter((s) => s.id !== res.targetSession.id)]);
      }
      return res.targetSession || null;
    } catch (err) {
      setError(err instanceof Error ? err.message : '交接失败');
      return null;
    }
  }, [setError]);

  const assignSessionProject = useCallback(async (sessId: string, nextProjectId: string) => {
    if (!sessId) return false;
    setSessions((prev) => prev.map((s) => (s.id === sessId ? { ...s, projectId: nextProjectId } : s)));
    try {
      await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sessId)}`, {
        method: 'PUT',
        body: JSON.stringify({ projectId: nextProjectId }),
      });
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : '归类会话到项目失败');
      void loadSessionsList(sessionQuery);
      return false;
    }
  }, [loadSessionsList, sessionQuery, setError]);

  const toggleSessionPin = useCallback(async (sess: CompanionSession) => {
    const nextPinned = !sess.pinned;
    setSessions((prev) =>
      prev
        .map((s) => (s.id === sess.id ? { ...s, pinned: nextPinned } : s))
        .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned))),
    );
    try {
      await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sess.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ pinned: nextPinned }),
      });
    } catch {
      setSessions((prev) =>
        prev
          .map((s) => (s.id === sess.id ? { ...s, pinned: sess.pinned } : s))
          .sort((a, b) => Number(Boolean(b.pinned)) - Number(Boolean(a.pinned))),
      );
      setError('更新对话置顶状态失败');
    }
  }, [setError]);

  const renameSessionItem = useCallback(async (sessId: string, nextTitle: string) => {
    const trimmed = nextTitle.trim();
    if (!sessId || !trimmed) return false;
    try {
      await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sessId)}`, {
        method: 'PUT',
        body: JSON.stringify({ title: trimmed }),
      });
      setSessions((prev) => prev.map((s) => (s.id === sessId ? { ...s, title: trimmed } : s)));
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : '重命名会话失败');
      return false;
    }
  }, [setError]);

  const deleteSessionItem = useCallback(async (sessId: string) => {
    const snapshot = sessionsRef.current;
    const prevIndex = snapshot.findIndex((s) => s.id === sessId);
    const target = prevIndex >= 0 ? snapshot[prevIndex] : null;
    if (!target) return;

    const wasActive = sessId === activeSessionIdRef.current;
    const remaining = snapshot.filter((s) => s.id !== sessId);
    setSessions(remaining);

    if (wasActive) {
      if (remaining.length > 0) {
        void openSession(remaining[0].id);
      } else {
        setActiveSessionId('');
        setMessages([]);
      }
    }

    const restore = () => {
      setSessions((prev) => {
        if (prev.some((s) => s.id === sessId)) return prev;
        const restored = [...prev];
        restored.splice(Math.min(prevIndex, restored.length), 0, target);
        return restored;
      });
    };

    const handle = pushUndoableToast(toast, {
      title: '已删除对话',
      description: target.title || '新对话',
      duration: 5500,
      undoLabel: '撤销',
      onUndo: () => {
        pendingDeletesRef.current.delete(sessId);
        restore();
        if (wasActive) {
          void openSession(sessId);
        }
      },
      onCommit: async () => {
        pendingDeletesRef.current.delete(sessId);
        multiSessionStore.deleteSlot(sessId);
        await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sessId)}`, { method: 'DELETE' });
      },
      onCommitError: (err) => {
        restore();
        setError(err instanceof Error ? err.message : '删除历史对话失败');
      },
    });

    pendingDeletesRef.current.set(sessId, {
      commitNow: () => {
        handle.cancel();
        void apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sessId)}`, { method: 'DELETE' }).catch(() => {});
      },
    });
  }, [openSession, setError, setMessages, toast]);

  useEffect(() => {
    if (!didMountQueryRef.current) {
      didMountQueryRef.current = true;
      return;
    }
    const timer = window.setTimeout(() => {
      void loadSessionsList(sessionQuery);
    }, 200);
    return () => window.clearTimeout(timer);
  }, [sessionQuery, loadSessionsList]);

  return {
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
    assignSessionProject,
    toggleSessionPin,
    renameSessionItem,
    deleteSessionItem,
  };
}
