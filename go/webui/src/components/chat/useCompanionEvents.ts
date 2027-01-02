import { type Dispatch, type SetStateAction, useCallback, useEffect, useRef, useState } from 'react';
import { getCloudConnectionConfig } from '../../lib/api';
import { notifyDesktop } from '../../lib/desktopBridge';
import { emitAvatarPackUpdated, type AvatarPackInfo } from '../stage/avatarPackApi';
import type { ChatMessage, CompanionActivityItem } from './types';

export type UpstreamNotice = {
  title: string;
  text: string;
};

export type BridgeApprovalNotice = {
  id: string;
  jobId?: string;
  runner?: string;
  branch?: string;
  title: string;
  text: string;
  planSummary?: string;
  requiresApproval?: boolean;
};

export function useCompanionEvents({
  personaId,
  personaName,
  activeSessionId,
  setMessages,
  onSessionsChanged,
  onAvatarUpdated,
  onVoiceModeChanged,
  onWorkUpdated,
}: {
  personaId: string;
  personaName?: string;
  activeSessionId?: string;
  setMessages: Dispatch<SetStateAction<ChatMessage[]>>;
  onSessionsChanged?: () => void;
  onAvatarUpdated?: (payload: { personaId?: string; pack?: AvatarPackInfo; activity?: CompanionActivityItem }) => void;
  onVoiceModeChanged?: (payload: { sessionId?: string; personaId?: string; enabled?: boolean }) => void;
  onWorkUpdated?: (payload: { type: string; title?: string; text?: string; sessionId?: string }) => void;
}) {
  const [upstreamNotice, setUpstreamNotice] = useState<UpstreamNotice | null>(null);
  const [pendingApproval, setPendingApproval] = useState<BridgeApprovalNotice | null>(null);
  const [latestBubble, setLatestBubble] = useState<{ title: string; text: string } | null>(null);
  const seenEventsRef = useRef<Set<string>>(new Set());
  const personaIdRef = useRef(personaId);
  const personaNameRef = useRef(personaName);
  const activeSessionIdRef = useRef(activeSessionId);
  const onSessionsChangedRef = useRef(onSessionsChanged);
  const onAvatarUpdatedRef = useRef(onAvatarUpdated);
  const onVoiceModeChangedRef = useRef(onVoiceModeChanged);
  const onWorkUpdatedRef = useRef(onWorkUpdated);
  personaIdRef.current = personaId;
  personaNameRef.current = personaName;
  activeSessionIdRef.current = activeSessionId;
  onSessionsChangedRef.current = onSessionsChanged;
  onAvatarUpdatedRef.current = onAvatarUpdated;
  onVoiceModeChangedRef.current = onVoiceModeChanged;
  onWorkUpdatedRef.current = onWorkUpdated;

  useEffect(() => {
    if (typeof window === 'undefined' || typeof EventSource === 'undefined') return;
    // 跨源直连云端（如 Android APK 使用 Token 鉴权）时原生 EventSource 不支持自定义鉴权头，跳过避免循环 401/404
    if (getCloudConnectionConfig().serverUrl) return;
    const eventNames = [
      'proactive_message',
      'reminder',
      'job_completed',
      'bridge_approval',
      'approval_required',
      'work_updated',
      'dev_bridge_failed',
      'upstream_alert',
      'avatar_updated',
      'voice_mode_changed',
    ] as const;

    const handleEvent = (raw: MessageEvent) => {
      if (!raw.data) return;
      try {
        const evt = JSON.parse(String(raw.data)) as {
          id?: string;
          type?: string;
          title?: string;
          text?: string;
          personaId?: string;
          sessionId?: string;
          data?: {
            messageId?: string;
            jobId?: string;
            runner?: string;
            branch?: string;
            planSummary?: string;
            requiresApproval?: boolean;
            pack?: AvatarPackInfo;
            activity?: CompanionActivityItem;
            enabled?: boolean;
            sessionId?: string;
          };
        };
        if (evt.id && seenEventsRef.current.has(evt.id)) return;
        if (evt.id) {
          seenEventsRef.current.add(evt.id);
          if (seenEventsRef.current.size > 200) {
            const first = seenEventsRef.current.values().next().value;
            if (first) seenEventsRef.current.delete(first);
          }
        }
        const evType = evt.type || raw.type;
        if (evType === 'avatar_updated') {
          const pack = evt.data?.pack;
          if (pack) {
            emitAvatarPackUpdated(pack);
          }
          onAvatarUpdatedRef.current?.({
            personaId: evt.personaId,
            pack,
            activity: evt.data?.activity,
          });
          return;
        }
        if (evType === 'voice_mode_changed') {
          onVoiceModeChangedRef.current?.({
            sessionId: evt.sessionId || evt.data?.sessionId,
            personaId: evt.personaId,
            enabled: typeof evt.data?.enabled === 'boolean' ? evt.data.enabled : undefined,
          });
          onSessionsChangedRef.current?.();
          return;
        }
        if (evType === 'approval_required' || evType === 'work_updated') {
          const evTitle = (evt.title || '').trim();
          const evBody = (evt.text || '').trim();
          onWorkUpdatedRef.current?.({
            type: evType,
            title: evTitle,
            text: evBody,
            sessionId: evt.sessionId,
          });
          onSessionsChangedRef.current?.();
          if (evType === 'approval_required') {
            setLatestBubble({ title: evTitle || '待确认操作', text: evBody.slice(0, 120) });
            if (document.hidden) void notifyDesktop(evTitle || '待确认操作', evBody.slice(0, 90));
          }
          return;
        }
        const title = (evt.title || '').trim();
        const body = (evt.text || '').trim();
        if (!body) return;
        if (evType === 'upstream_alert') {
          setUpstreamNotice({ title: title || '上游通道异常告警', text: body });
          if (document.hidden) void notifyDesktop(title || '上游通道异常', body);
          return;
        }
        const currentPersonaName = personaNameRef.current;
        if (evType === 'bridge_approval') {
          setPendingApproval({
            id: evt.id || `ba_${Date.now()}`,
            jobId: evt.data?.jobId,
            runner: evt.data?.runner,
            branch: evt.data?.branch,
            title: title || '方案待批准',
            text: body,
            planSummary: evt.data?.planSummary,
            requiresApproval: true,
          });
          setLatestBubble({ title: title || '方案待批准', text: body.slice(0, 120) });
        } else if (evType === 'job_completed' || evType === 'dev_bridge_failed') {
          const completedJobId = evt.data?.jobId;
          setPendingApproval((cur) => (cur && (!completedJobId || cur.jobId === completedJobId) ? null : cur));
          setLatestBubble({ title: title || '任务状态更新', text: body.slice(0, 120) });
        } else {
          setLatestBubble({ title: title || currentPersonaName || 'Nisoo 提醒', text: body.slice(0, 120) });
        }

        if (evt.personaId && evt.personaId !== personaIdRef.current) return;
        const targetSid = (evt.sessionId || '').trim();
        const currentSessionId = activeSessionIdRef.current;
        if (targetSid && currentSessionId && targetSid !== currentSessionId) {
          if (document.hidden) {
            void notifyDesktop(title || currentPersonaName || 'Nisoo 提醒', body.slice(0, 90));
          }
          onSessionsChangedRef.current?.();
          return;
        }
        const persistedId = typeof evt.data?.messageId === 'string' && evt.data.messageId.trim()
          ? evt.data.messageId.trim()
          : '';
        const msgId = persistedId || `sse_${evt.id || Date.now()}`;
        const formatted = title ? `**${title}**\n${body}` : body;
        setMessages((prev) => {
          if (persistedId && prev.some((m) => m.id === persistedId)) return prev;
          return [
            ...prev,
            {
              id: msgId,
              role: 'assistant',
              text: formatted,
              createdAt: Date.now(),
            },
          ];
        });
        if (targetSid || persistedId) {
          onSessionsChangedRef.current?.();
        }
        if (document.hidden) {
          void notifyDesktop(title || currentPersonaName || 'Nisoo 提醒', body.slice(0, 90));
        }
      } catch {
        // Ignore malformed event payload.
      }
    };

    let es: EventSource | null = null;
    const closeSource = () => {
      if (!es) return;
      for (const name of eventNames) {
        es.removeEventListener(name, handleEvent as EventListener);
      }
      es.close();
      es = null;
    };

    const openSource = () => {
      closeSource();
      const next = new EventSource('/api/v1/companion/events');
      for (const name of eventNames) {
        next.addEventListener(name, handleEvent as EventListener);
      }
      es = next;
    };

    const onVisibilityChange = () => {
      // 系统休眠/长期后台唤醒后若 SSE 已断开，切回前台自动恢复长连接
      if (!document.hidden && (!es || es.readyState === EventSource.CLOSED)) {
        openSource();
      }
    };
    const onOnline = () => {
      if (!es || es.readyState === EventSource.CLOSED) {
        openSource();
      }
    };

    openSource();
    document.addEventListener('visibilitychange', onVisibilityChange, { passive: true });
    window.addEventListener('online', onOnline, { passive: true });
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
      window.removeEventListener('online', onOnline);
      closeSource();
    };
  }, [setMessages]);

  const dismissUpstreamNotice = useCallback(() => setUpstreamNotice(null), []);
  const dismissPendingApproval = useCallback(() => setPendingApproval(null), []);
  const dismissLatestBubble = useCallback(() => setLatestBubble(null), []);

  return {
    upstreamNotice,
    dismissUpstreamNotice,
    pendingApproval,
    dismissPendingApproval,
    latestBubble,
    dismissLatestBubble,
  };
}
