import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Copy, Minus, Square, X } from 'lucide-react';
import {
  closeDesktopWindow,
  getCloseAction,
  hideDesktopWindow,
  isMacOSDesktop,
  isNativeDesktopShell,
  quitDesktopApp,
  setCloseAction,
  setDesktopMaximizeButtonRect,
  minimiseDesktopWindow,
  toggleMaximiseDesktopWindow,
} from '../lib/desktopBridge';

export function DesktopWindowControls({
  compact = false,
  hideMaximise = false,
}: {
  compact?: boolean;
  hideMaximise?: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const maxBtnRef = useRef<HTMLButtonElement>(null);
  const [remember, setRemember] = useState(false);
  const [error, setError] = useState('');
  const [maximized, setMaximized] = useState(false);
  const hasNativeShell = isNativeDesktopShell();
  const useMacTrafficLights = isMacOSDesktop();

  useEffect(() => {
    if (!hasNativeShell || useMacTrafficLights) return;
    if (compact || hideMaximise) {
      void setDesktopMaximizeButtonRect({ x: 0, y: 0, width: 0, height: 0, dpr: 1 });
      return;
    }
    const el = maxBtnRef.current;
    if (!el) return;
    let rafId = 0;
    const report = () => {
      cancelAnimationFrame(rafId);
      rafId = requestAnimationFrame(() => {
        const rect = el.getBoundingClientRect();
        void setDesktopMaximizeButtonRect({
          x: rect.left,
          y: rect.top,
          width: rect.width,
          height: rect.height,
          dpr: window.devicePixelRatio || 1,
        });
      });
    };
    report();
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(report) : null;
    ro?.observe(el);
    window.addEventListener('resize', report);
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
      window.removeEventListener('resize', report);
      void setDesktopMaximizeButtonRect({ x: 0, y: 0, width: 0, height: 0, dpr: 1 });
    };
  }, [compact, hideMaximise, hasNativeShell, useMacTrafficLights]);

  // Pure server browser sessions and macOS (native overlay Traffic Lights) hide custom Windows controls.
  if (!hasNativeShell || useMacTrafficLights) {
    return null;
  }

  async function requestClose() {
    const action = await getCloseAction().catch(() => 'ask');
    if (action !== 'ask') return closeDesktopWindow();
    setRemember(false);
    setError('');
    dialog.current?.showModal();
  }

  async function choose(action: 'tray' | 'quit') {
    if (remember) {
      try { await setCloseAction(action); }
      catch (err) {
        const detail = err instanceof Error ? err.message : typeof err === 'string' ? err : '';
        setError(detail ? `无法保存偏好（${detail}）。取消勾选后可以仅执行这一次。` : '无法保存偏好。取消勾选后可以仅执行这一次。');
        return;
      }
    }
    dialog.current?.close();
    if (action === 'tray') await hideDesktopWindow();
    else await quitDesktopApp();
  }

  return (
    <div
      className={`desktop-window-controls${compact ? ' is-compact' : ''}`}
      role="group"
      aria-label="窗口控制"
      onMouseDown={(e) => e.stopPropagation()}
      onDoubleClick={(e) => e.stopPropagation()}
    >
      {!compact ? (
        <button
          type="button"
          className="desktop-win-btn"
          onClick={() => void minimiseDesktopWindow()}
          title="最小化"
          aria-label="最小化窗口"
        >
          <Minus size={14} />
        </button>
      ) : null}
      {!compact && !hideMaximise ? (
        <button
          ref={maxBtnRef}
          type="button"
          className="desktop-win-btn"
          onClick={() => {
            void toggleMaximiseDesktopWindow()
              .then((next) => setMaximized(Boolean(next)))
              .catch(() => {});
          }}
          title={maximized ? '还原窗口' : '最大化窗口'}
          aria-label={maximized ? '还原窗口' : '最大化窗口'}
          aria-pressed={maximized}
        >
          {maximized ? <Copy size={12} /> : <Square size={12} />}
        </button>
      ) : null}
      <button
        type="button"
        className="desktop-win-btn is-close"
        onClick={() => void requestClose()}
        title="关闭窗口"
        aria-label="关闭窗口"
      >
        <X size={14} />
      </button>
      {createPortal(
        <dialog ref={dialog} className="nisoo-close-dialog" aria-label="关闭 Nisoo" onClick={(e) => e.stopPropagation()}>
          <h2>关闭 Nisoo</h2>
          <p>隐藏到托盘后，Nisoo 会继续在后台运行。点击托盘图标或双击桌面快捷方式即可回来。</p>
          <label><input type="checkbox" checked={remember} onChange={(e) => setRemember(e.target.checked)} />记住我的选择</label>
          {error && <p role="alert">{error}</p>}
          <footer>
            <button type="button" onClick={() => dialog.current?.close()}>取消</button>
            <button type="button" onClick={() => void choose('quit')}>退出程序</button>
            <button type="button" onClick={() => void choose('tray')}>隐藏到托盘</button>
          </footer>
        </dialog>, document.body,
      )}
    </div>
  );
}
