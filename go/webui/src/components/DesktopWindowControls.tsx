import { useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Minus, Square, X } from 'lucide-react';
import {
  closeDesktopWindow,
  getCloseAction,
  hideDesktopWindow,
  quitDesktopApp,
  setCloseAction,
  minimiseDesktopWindow,
  toggleMaximiseDesktopWindow,
} from '../lib/desktopBridge';

function hasWailsDesktopRuntime(): boolean {
  if (typeof window === 'undefined') return false;
  const win = window as unknown as {
    go?: { main?: { App?: Record<string, unknown> } };
  };
  return Boolean(win.go?.main?.App);
}

export function DesktopWindowControls({
  compact = false,
  hideMaximise = false,
}: {
  compact?: boolean;
  hideMaximise?: boolean;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [remember, setRemember] = useState(false);
  const [error, setError] = useState('');
  // Pure server browser sessions (even if ?desktop=1 is present) hide native window chrome safely.
  if (!hasWailsDesktopRuntime()) {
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
      catch { setError('无法保存偏好。取消勾选后可以仅执行这一次。'); return; }
    }
    dialog.current?.close();
    if (action === 'tray') await hideDesktopWindow();
    else await quitDesktopApp();
  }

  return (
    <div className={`desktop-window-controls${compact ? ' is-compact' : ''}`} role="group" aria-label="窗口控制">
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
          type="button"
          className="desktop-win-btn"
          onClick={() => void toggleMaximiseDesktopWindow()}
          title="最大化 / 还原"
          aria-label="切换窗口最大化"
        >
          <Square size={12} />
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
        <dialog ref={dialog} className="nisoo-close-dialog" aria-label="关闭阿栖" onClick={(e) => e.stopPropagation()}>
          <h2>关闭阿栖</h2>
          <p>隐藏到托盘后，阿栖会继续运行。点击托盘图标或双击桌面快捷方式即可回来。</p>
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
