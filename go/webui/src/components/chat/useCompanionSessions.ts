import { type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '../../lib/api';
import type { ChatAttachment, ChatMessage, CompanionSession } from './types';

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
  const [sessions, setSessions] = useState<CompanionSession[]>([]);
  const [activeSessionId, setActiveSessionId] = useState('');
  const [sessionQuery, setSessionQuery] = useState('');
  const listAbortRef = useRef<AbortController | null>(null);
  const listSeqRef = useRef(0);
  const openAbortRef = useRef<AbortController | null>(null);
  const openSeqRef = useRef(0);
  const didMountQueryRef = useRef(false);

  useEffect(() => {
    return () => {
      listAbortRef.current?.abort();
      openAbortRef.current?.abort();
    };
  }, []);

  const loadSessionsList = useCallback(async (q?: string) => {
    listAbortRef.current?.abort();
    const controller = new AbortController();
    listAbortRef.current = controller;
    const seq = ++listSeqRef.current;
    try {
      const qs = new URLSearchParams();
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
    setError('');
    try {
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
          createdAt: string;
        }>;
      }>(`/api/v1/chat/sessions/${encodeURIComponent(sessionId)}`, { signal: controller.signal });
      if (controller.signal.aborted || openSeqRef.current !== seq) return;
      setActiveSessionId(detail.session.id);
      if (detail.session.personaId) setPersonaId(detail.session.personaId);
      setBubbleMode(detail.session.bubbleMode);
      setAutoTts(detail.session.autoTts);
      setMessages(
        (detail.messages || []).map((m) => ({
          id: m.id,
          role: m.role,
          text: m.content,
          mood: m.mood,
          innerThought: m.innerThought,
          segments: m.segments,
          images: m.images,
          attachments: m.attachments,
          createdAt: Date.parse(m.createdAt) || Date.now(),
        })),
      );
    } catch (err) {
      if (err instanceof Error && err.name === 'AbortError') return;
      if (openSeqRef.current === seq) {
        setError(err instanceof Error ? err.message : '打开历史会话失败');
      }
    }
  }, [setAutoTts, setBubbleMode, setError, setMessages, setPersonaId]);

  const createNewSession = useCallback(async (overridePersona?: string) => {
    setError('');
    const targetPersona = overridePersona || personaId;
    try {
      const created = await apiRequest<CompanionSession>('/api/v1/chat/sessions', {
        method: 'POST',
        body: JSON.stringify({
          personaId: targetPersona,
          styleId: activeStyleId,
          bubbleMode,
          autoTts,
        }),
      });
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

  const toggleSessionPin = useCallback(async (sess: CompanionSession) => {
    try {
      await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sess.id)}`, {
        method: 'PUT',
        body: JSON.stringify({ pinned: !sess.pinned }),
      });
      await loadSessionsList(sessionQuery);
    } catch {
      // ignore
    }
  }, [loadSessionsList, sessionQuery]);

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
    try {
      await apiRequest(`/api/v1/chat/sessions/${encodeURIComponent(sessId)}`, { method: 'DELETE' });
      const rest = await loadSessionsList(sessionQuery);
      if (sessId === activeSessionId) {
        if (rest.length > 0) {
          await openSession(rest[0].id);
        } else {
          setActiveSessionId('');
          setMessages([]);
        }
      }
    } catch {
      // ignore
    }
  }, [activeSessionId, loadSessionsList, openSession, sessionQuery, setMessages]);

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
    createNewSession,
    toggleSessionPin,
    renameSessionItem,
    deleteSessionItem,
  };
}
