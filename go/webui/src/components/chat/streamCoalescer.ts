export interface StreamDeltaCoalescer {
  push: (nextText: string) => void;
  flush: () => void;
  cancel: () => void;
}

/**
 * Coalesces high-frequency SSE token deltas into at most one React state commit
 * per animation frame (or 16ms timer when hidden), with synchronous flush before
 * terminal events (`done` / `error`).
 */
export function createStreamDeltaCoalescer(
  onFlush: (text: string) => void,
): StreamDeltaCoalescer {
  let pendingText = '';
  let dirty = false;
  let rafId = 0;
  let timerId = 0;

  const clearScheduled = () => {
    if (rafId && typeof window !== 'undefined') {
      window.cancelAnimationFrame(rafId);
      rafId = 0;
    }
    if (timerId && typeof window !== 'undefined') {
      window.clearTimeout(timerId);
      timerId = 0;
    }
  };

  const commit = () => {
    rafId = 0;
    timerId = 0;
    if (!dirty) return;
    dirty = false;
    onFlush(pendingText);
  };

  return {
    push(nextText: string) {
      pendingText = nextText;
      dirty = true;
      if (rafId || timerId) return;
      if (typeof window === 'undefined') {
        commit();
        return;
      }
      if (typeof document !== 'undefined' && document.hidden) {
        timerId = window.setTimeout(commit, 16);
      } else {
        rafId = window.requestAnimationFrame(commit);
      }
    },
    flush() {
      clearScheduled();
      commit();
    },
    cancel() {
      clearScheduled();
      dirty = false;
    },
  };
}
