import { useSyncExternalStore } from 'react';
import type { ChatMessage } from './types';

export type SessionRunStatus =
  | 'idle'
  | 'streaming'
  | 'waiting_approval'
  | 'waiting_external'
  | 'completed'
  | 'error';

export type SessionRuntimeBadge = {
  sessionId: string;
  status: SessionRunStatus;
  agent: string;
  projectId: string;
  unreadCompleted: boolean;
  messageCount: number;
  updatedAt: number;
};

type SessionSlotInternal = {
  sessionId: string;
  status: SessionRunStatus;
  agent: string;
  projectId: string;
  threads: Record<string, string>;
  messages: ChatMessage[] | null;
  unreadCompleted: boolean;
  error: string;
  updatedAt: number;
  controller: AbortController | null;
};

type Listener = () => void;

class MultiSessionStore {
  private slots = new Map<string, SessionSlotInternal>();
  private listeners = new Set<Listener>();
  private snapshotCache: Record<string, SessionRuntimeBadge> = {};
  private dirty = false;

  subscribe = (listener: Listener): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  private emit(): void {
    this.dirty = true;
    for (const listener of this.listeners) {
      listener();
    }
  }

  getSnapshot = (): Record<string, SessionRuntimeBadge> => {
    if (!this.dirty) return this.snapshotCache;
    const next: Record<string, SessionRuntimeBadge> = {};
    for (const [id, slot] of this.slots.entries()) {
      next[id] = {
        sessionId: id,
        status: slot.status,
        agent: slot.agent,
        projectId: slot.projectId,
        unreadCompleted: slot.unreadCompleted,
        messageCount: slot.messages ? slot.messages.length : 0,
        updatedAt: slot.updatedAt,
      };
    }
    this.snapshotCache = next;
    this.dirty = false;
    return next;
  };

  private ensure(sessionId: string): SessionSlotInternal {
    let slot = this.slots.get(sessionId);
    if (!slot) {
      slot = {
        sessionId,
        status: 'idle',
        agent: 'default',
        projectId: '',
        threads: {},
        messages: null,
        unreadCompleted: false,
        error: '',
        updatedAt: Date.now(),
        controller: null,
      };
      this.slots.set(sessionId, slot);
    }
    return slot;
  }

  getMessages(sessionId: string): ChatMessage[] | null {
    return this.slots.get(sessionId)?.messages ?? null;
  }

  getAgent(sessionId: string): string | undefined {
    return this.slots.get(sessionId)?.agent;
  }

  getProjectId(sessionId: string): string | undefined {
    return this.slots.get(sessionId)?.projectId;
  }

  getThreads(sessionId: string): Record<string, string> {
    return { ...(this.slots.get(sessionId)?.threads || {}) };
  }

  getStatus(sessionId: string): SessionRunStatus {
    return this.slots.get(sessionId)?.status ?? 'idle';
  }

  isStreaming(sessionId: string): boolean {
    const st = this.slots.get(sessionId)?.status;
    return st === 'streaming' || st === 'waiting_approval';
  }

  getError(sessionId: string): string {
    return this.slots.get(sessionId)?.error ?? '';
  }

  setMessages(
    sessionId: string,
    updater: ChatMessage[] | ((prev: ChatMessage[]) => ChatMessage[]),
  ): ChatMessage[] {
    if (!sessionId) return [];
    const slot = this.ensure(sessionId);
    const prev = slot.messages ?? [];
    const next = typeof updater === 'function' ? updater(prev) : updater;
    slot.messages = next;
    slot.updatedAt = Date.now();
    this.emit();
    return next;
  }

  hydrateFromServer(sessionId: string, messages: ChatMessage[]): ChatMessage[] {
    if (!sessionId) return messages;
    const slot = this.ensure(sessionId);
    // Never clobber an actively streaming session with older server rows.
    if (slot.status === 'streaming' && slot.messages && slot.messages.length > 0) {
      return slot.messages;
    }
    slot.messages = messages;
    slot.unreadCompleted = false;
    slot.updatedAt = Date.now();
    this.emit();
    return messages;
  }

  setSessionMeta(
    sessionId: string,
    patch: { agent?: string; projectId?: string; threadAgent?: string; threadId?: string },
  ): void {
    if (!sessionId) return;
    const slot = this.ensure(sessionId);
    let changed = false;
    if (patch.agent !== undefined && slot.agent !== patch.agent) {
      slot.agent = patch.agent;
      changed = true;
    }
    if (patch.projectId !== undefined && slot.projectId !== patch.projectId) {
      slot.projectId = patch.projectId;
      changed = true;
    }
    if (patch.threadAgent && patch.threadId !== undefined) {
      if (slot.threads[patch.threadAgent] !== patch.threadId) {
        slot.threads = { ...slot.threads, [patch.threadAgent]: patch.threadId };
        changed = true;
      }
    }
    if (changed) {
      slot.updatedAt = Date.now();
      this.emit();
    }
  }

  beginRun(sessionId: string, agent: string, controller: AbortController): void {
    if (!sessionId) return;
    const slot = this.ensure(sessionId);
    slot.agent = agent || slot.agent || 'default';
    slot.status = 'streaming';
    slot.unreadCompleted = false;
    slot.error = '';
    slot.controller = controller;
    slot.updatedAt = Date.now();
    this.emit();
  }

  setWaitingApproval(sessionId: string, waiting: boolean): void {
    const slot = this.slots.get(sessionId);
    if (!slot) return;
    const nextStatus: SessionRunStatus = waiting ? 'waiting_approval' : 'streaming';
    if (slot.status !== nextStatus) {
      slot.status = nextStatus;
      slot.updatedAt = Date.now();
      this.emit();
    }
  }

  finishRun(
    sessionId: string,
    finalStatus: Exclude<SessionRunStatus, 'streaming'>,
    isActiveNow: boolean,
    errorMessage = '',
  ): void {
    const slot = this.slots.get(sessionId);
    if (!slot) return;
    slot.controller = null;
    slot.status = finalStatus;
    slot.error = errorMessage;
    slot.unreadCompleted = !isActiveNow && (finalStatus === 'completed' || finalStatus === 'waiting_external');
    slot.updatedAt = Date.now();
    this.emit();
  }

  abortSession(sessionId: string): boolean {
    const slot = this.slots.get(sessionId);
    if (!slot) return false;
    const hadController = Boolean(slot.controller);
    slot.controller?.abort();
    slot.controller = null;
    if (slot.status === 'streaming' || slot.status === 'waiting_approval') {
      slot.status = 'idle';
      slot.updatedAt = Date.now();
      this.emit();
    }
    return hadController;
  }

  markRead(sessionId: string): void {
    const slot = this.slots.get(sessionId);
    if (!slot) return;
    if (slot.unreadCompleted || slot.status === 'completed') {
      slot.unreadCompleted = false;
      if (slot.status === 'completed') slot.status = 'idle';
      this.emit();
    }
  }

  deleteSlot(sessionId: string): void {
    const slot = this.slots.get(sessionId);
    if (!slot) return;
    slot.controller?.abort();
    this.slots.delete(sessionId);
    this.emit();
  }

  activeRunningCount(): number {
    let count = 0;
    for (const slot of this.slots.values()) {
      if (slot.status === 'streaming' || slot.status === 'waiting_approval') count += 1;
    }
    return count;
  }

  reset(): void {
    for (const slot of this.slots.values()) {
      slot.controller?.abort();
    }
    this.slots.clear();
    this.emit();
  }
}

export const multiSessionStore = new MultiSessionStore();

export function useMultiSessionStatuses(): Record<string, SessionRuntimeBadge> {
  return useSyncExternalStore(
    multiSessionStore.subscribe,
    multiSessionStore.getSnapshot,
    multiSessionStore.getSnapshot,
  );
}
