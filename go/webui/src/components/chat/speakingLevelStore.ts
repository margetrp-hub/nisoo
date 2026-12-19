import { useSyncExternalStore } from 'react';

type Listener = () => void;

const listeners = new Set<Listener>();
let currentLevel = 0;

function subscribe(listener: Listener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

function subscribeNoop(): () => void {
  return () => {};
}

function getZero(): number {
  return 0;
}

export const speakingLevelStore = {
  get(): number {
    return currentLevel;
  },
  set(next: number): void {
    const normalized = next <= 0.005 ? 0 : Math.min(1, next);
    if (normalized === currentLevel) return;
    currentLevel = normalized;
    listeners.forEach((fn) => fn());
  },
  subscribe,
};

/**
 * Subscribe to real-time TTS/voice audio level ONLY when `active` is true.
 * Returns 0 without subscribing when inactive, avoiding parent re-renders.
 */
export function useSpeakingLevel(active: boolean): number {
  return useSyncExternalStore(
    active ? subscribe : subscribeNoop,
    active ? speakingLevelStore.get : getZero,
    getZero,
  );
}
