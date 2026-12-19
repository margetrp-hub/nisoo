import { useEffect, useRef } from 'react';

/**
 * Visibility-aware, non-overlapping, abortable polling interval.
 * Skips ticks while document.hidden or a prior tick is still in flight,
 * runs an immediate catch-up tick when the tab becomes visible again,
 * and aborts any in-flight request on unmount or disable.
 */
export function useVisibleInterval(
  callback: (signal: AbortSignal) => void | Promise<void>,
  intervalMs: number,
  enabled = true,
) {
  const cbRef = useRef(callback);
  cbRef.current = callback;

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;
    let alive = true;
    let inFlight = false;
    let activeCtrl: AbortController | null = null;

    const runTick = async () => {
      if (!alive || inFlight || (typeof document !== 'undefined' && document.hidden)) return;
      inFlight = true;
      const ctrl = new AbortController();
      activeCtrl = ctrl;
      try {
        await cbRef.current(ctrl.signal);
      } catch {
        // Callers handle their own error reporting; ignore unhandled rejections here.
      } finally {
        if (activeCtrl === ctrl) activeCtrl = null;
        inFlight = false;
      }
    };

    const timer = window.setInterval(() => {
      void runTick();
    }, intervalMs);

    const onVisibilityChange = () => {
      if (typeof document !== 'undefined' && !document.hidden) {
        void runTick();
      }
    };

    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', onVisibilityChange);
    }

    return () => {
      alive = false;
      window.clearInterval(timer);
      if (typeof document !== 'undefined') {
        document.removeEventListener('visibilitychange', onVisibilityChange);
      }
      activeCtrl?.abort();
      activeCtrl = null;
    };
  }, [intervalMs, enabled]);
}
