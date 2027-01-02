// desktopBridge —— nisoo 前端与 Tauri 2 桌面壳之间的唯一桥接层（Tauri 2 / Web 共用）。
//
// 分发顺序（每个导出函数一致）：
//   1. Tauri 2 壳：检测到 window.__TAURI__ / __TAURI_INTERNALS__ 时走 Tauri command；
//   2. 网页 fallback：浏览器预览时保留降级行为。

export type PetDisplayMode = 'off' | 'medallion' | 'head' | 'expanded';

export type DesktopInfo = {
  desktop: boolean;
  platform?: 'windows' | 'macos' | 'linux';
  miniMode: boolean;
  petMode?: boolean;
  petDisplayMode?: PetDisplayMode;
  startInPetMode?: boolean;
  alwaysOnTop: boolean;
  hiddenToTray?: boolean;
  dataDir?: string;
  version?: string;
  mode?: string;
  deploymentMode?: string;
  remoteUrl?: string;
  remoteConnected?: boolean;
  remoteEdition?: string;
  remoteVersion?: string;
  proSyncContract?: string;
  remoteCapabilities?: string[];
  remoteLatencyMs?: number;
  remoteLastError?: string;
  remoteLastChecked?: string;
  hasRemoteToken?: boolean;
  authRequired?: boolean;
  authVerified?: boolean;
  hotkey?: string;
  hotkeyFocus?: string;
  hotkeyScreenshot?: string;
  hotkeyFocusOk?: boolean;
  hotkeyScreenshotOk?: boolean;
  trayReady?: boolean;
  quietHoursEnabled?: boolean;
  quietStart?: string;
  quietEnd?: string;
  autostartSupported?: boolean;
  autostartEnabled?: boolean;
  foregroundSenseEnabled?: boolean;
  foregroundPausedUntil?: string;
};

export type ForegroundSnapshot = {
  enabled: boolean;
  pausedUntil?: string;
  category: string;
  appName?: string;
  safeTitle?: string;
  blocked: boolean;
  updatedAt: string;
};

export type RemoteProbeResult = {
  ok: boolean;
  version?: string;
  minClientVersion?: string;
  apiCompatVersion?: number;
  versionIncompatible?: boolean;
  schemaVersion?: number;
  edition?: string;
  deploymentMode?: string;
  proSyncContract?: string;
  capabilities?: string[];
  latencyMs?: number;
  hasRemoteToken?: boolean;
  authRequired?: boolean;
  authVerified?: boolean;
  message?: string;
};

type TauriInvoke = <T>(command: string, args?: Record<string, unknown>) => Promise<T>;
type TauriUnlistenFn = () => void;
type TauriListen = <TPayload>(
  event: string,
  handler: (event: { event: string; id: number; payload: TPayload }) => void,
) => Promise<TauriUnlistenFn>;

function isTauriRuntime(): boolean {
  if (typeof window === 'undefined') return false;
  const win = window as unknown as {
    __TAURI__?: unknown;
    __TAURI_INTERNALS__?: unknown;
  };
  return win.__TAURI__ !== undefined || win.__TAURI_INTERNALS__ !== undefined;
}

let tauriCorePromise: Promise<{ invoke: TauriInvoke }> | null = null;

function loadTauriCore(): Promise<{ invoke: TauriInvoke }> {
  tauriCorePromise ??= (async () => {
    const mod = (await import('@tauri-apps/api/core')) as unknown as { invoke: TauriInvoke };
    return mod;
  })().catch((err: unknown) => {
    tauriCorePromise = null;
    throw err;
  });
  return tauriCorePromise;
}

let tauriEventPromise: Promise<{ listen: TauriListen }> | null = null;

function loadTauriEvent(): Promise<{ listen: TauriListen }> {
  tauriEventPromise ??= (async () => {
    const mod = (await import('@tauri-apps/api/event')) as unknown as { listen: TauriListen };
    return mod;
  })().catch((err: unknown) => {
    tauriEventPromise = null;
    throw err;
  });
  return tauriEventPromise;
}

async function tauriInvoke<T>(command: string, args?: Record<string, unknown>): Promise<T> {
  const { invoke } = await loadTauriCore();
  return invoke<T>(command, args);
}

function subscribeTauriEvent<TPayload>(event: string, handler: (payload: TPayload) => void): () => void {
  let unlisten: TauriUnlistenFn | null = null;
  let disposed = false;
  loadTauriEvent()
    .then(({ listen }) =>
      listen<TPayload>(event, (e) => {
        if (!disposed) handler(e.payload);
      }),
    )
    .then((off) => {
      if (disposed) {
        off();
      } else {
        unlisten = off;
      }
    })
    .catch(() => {});
  return () => {
    disposed = true;
    unlisten?.();
    unlisten = null;
  };
}

export function isNativeDesktopShell(): boolean {
  return isTauriRuntime();
}

let cachedDesktopPlatform: 'windows' | 'macos' | 'linux' | null = null;

export function isMacOSDesktop(): boolean {
  if (!isNativeDesktopShell()) return false;
  if (cachedDesktopPlatform !== null) {
    return cachedDesktopPlatform === 'macos';
  }
  if (typeof navigator !== 'undefined') {
    const sig = `${navigator.platform || ''} ${navigator.userAgent || ''}`;
    if (/mac/i.test(sig)) return true;
  }
  return false;
}

/**
 * 在 Tauri 2 原生桌面壳内将静态 2.5D 纸偶/贴图资产（`/puppets/...`、`/stickers/...`）
 * 转为零回环 `nisoo-assets` 自定义协议 URL，跳过本地 HTTP TCP 握手。
 */
export function resolveDesktopAssetUrl(rawPath: string): string {
  if (!rawPath || !isNativeDesktopShell()) return rawPath;
  if (!rawPath.startsWith('/puppets/') && !rawPath.startsWith('/stickers/')) {
    return rawPath;
  }
  const isWindowsHost =
    cachedDesktopPlatform === 'windows' ||
    (cachedDesktopPlatform === null &&
      typeof navigator !== 'undefined' &&
      /win/i.test(`${navigator.platform || ''} ${navigator.userAgent || ''}`));
  return isWindowsHost
    ? `http://nisoo-assets.localhost${rawPath}`
    : `nisoo-assets://localhost${rawPath}`;
}

export async function markDesktopWindowReady(): Promise<void> {
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('mark_window_ready');
    } catch {
      // Ignore in non-desktop preview or teardown.
    }
  }
}

export async function setDesktopMediaActive(active: boolean): Promise<void> {
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('set_media_active', { active });
    } catch {
      // Ignore in browser preview or unsupported host.
    }
  }
}

export function subscribeDesktopWindowFocus(callback: (focused: boolean) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { focused?: boolean }) => {
    if (typeof payload?.focused === 'boolean') {
      callback(payload.focused);
    }
  };
  if (isTauriRuntime()) return subscribeTauriEvent('nisoo:window-focus', handler);
  return () => {};
}

let desktopPolishGuardsInstalled = false;

/**
 * Complementary native desktop polish guards (paired with Craft UI's installDesktopNativeGuards):
 * - Marks `html.is-macos-desktop` for macOS overlay Traffic Lights inset
 * - Tracks OS focus/blur into `html.is-window-blurred` for inactive window chrome dimming
 * - Blocks accidental file drag-drop navigation outside React upload dropzones
 * - Blocks browser print (Ctrl/Cmd+P) and browser page zoom shortcuts (Ctrl/Cmd + = / - / 0)
 */
export function installDesktopPolishGuards(): () => void {
  if (desktopPolishGuardsInstalled || typeof window === 'undefined' || typeof document === 'undefined') {
    return () => {};
  }
  if (!isDesktopQueryOrRuntime()) {
    return () => {};
  }
  desktopPolishGuardsInstalled = true;

  const root = document.documentElement;
  root.classList.toggle('is-macos-desktop', isMacOSDesktop());

  const applyFocusClass = (focused: boolean) => {
    root.classList.toggle('is-window-blurred', !focused);
  };
  applyFocusClass(document.hasFocus());

  const onWindowFocus = () => applyFocusClass(true);
  const onWindowBlur = () => applyFocusClass(false);
  window.addEventListener('focus', onWindowFocus);
  window.addEventListener('blur', onWindowBlur);
  const unsubFocus = subscribeDesktopWindowFocus(applyFocusClass);

  // Sync authoritative OS platform from Rust shell asynchronously.
  if (isNativeDesktopShell()) {
    void getDesktopInfo()
      .then((info) => {
        if (info.platform) {
          cachedDesktopPlatform = info.platform;
          root.classList.toggle('is-macos-desktop', info.platform === 'macos');
        }
      })
      .catch(() => {});
  }

  // Bubble-phase file drop guard: runs AFTER React #root dropzones so legitimate uploads work normally,
  // while accidental drops on chrome/empty areas never navigate WebView2/WKWebView away to file://.
  const onDragOver = (ev: DragEvent) => {
    if (!ev.defaultPrevented && ev.dataTransfer?.types?.includes('Files')) {
      ev.preventDefault();
      ev.dataTransfer.dropEffect = 'none';
    }
  };
  const onDrop = (ev: DragEvent) => {
    if (!ev.defaultPrevented && ev.dataTransfer?.types?.includes('Files')) {
      ev.preventDefault();
    }
  };
  window.addEventListener('dragover', onDragOver);
  window.addEventListener('drop', onDrop);

  // Block native browser print & page zoom drift (app typography scale lives in Settings -> Appearance).
  const onKeyDown = (ev: KeyboardEvent) => {
    if (!(ev.ctrlKey || ev.metaKey) || ev.altKey) return;
    const key = ev.key.toLowerCase();
    if (!ev.shiftKey && key === 'p') {
      ev.preventDefault();
      return;
    }
    if (key === '=' || key === '+' || key === '-' || key === '_' || key === '0') {
      ev.preventDefault();
    }
  };
  window.addEventListener('keydown', onKeyDown);

  return () => {
    desktopPolishGuardsInstalled = false;
    window.removeEventListener('focus', onWindowFocus);
    window.removeEventListener('blur', onWindowBlur);
    window.removeEventListener('dragover', onDragOver);
    window.removeEventListener('drop', onDrop);
    window.removeEventListener('keydown', onKeyDown);
    unsubFocus();
  };
}

export function isDesktopQueryOrRuntime(): boolean {
  if (isNativeDesktopShell()) return true;
  if (typeof window !== 'undefined') {
    const params = new URLSearchParams(window.location.search);
    if (params.get('desktop') === '1') return true;
  }
  return false;
}

export async function startDesktopWindowDragging(): Promise<void> {
  if (isTauriRuntime()) {
    try {
      await tauriInvoke('start_dragging');
    } catch {
      // Ignore if window unavailable.
    }
  }
}

let tauriDragShimInstalled = false;

/**
 * In frameless Tauri 2 windows, map `.is-desktop-drag` regions (excluding interactive controls)
 * to native OS window dragging and double-click maximize so every titlebar works identically.
 */
export function installTauriDragRegionShim(): void {
  if (tauriDragShimInstalled || typeof document === 'undefined' || !isTauriRuntime()) return;
  tauriDragShimInstalled = true;
  const interactiveSelector = 'button, a, input, select, textarea, [role="button"], [contenteditable="true"], .no-drag, .desktop-window-controls';
  document.addEventListener('mousedown', (ev) => {
    if (ev.button !== 0) return;
    const target = ev.target instanceof Element ? ev.target : null;
    if (!target) return;
    const dragHost = target.closest('.is-desktop-drag, [data-tauri-drag-region]');
    if (!dragHost || target.closest(interactiveSelector)) return;
    if (ev.detail === 2) {
      ev.preventDefault();
      void tauriInvoke<boolean>('toggle_maximise_window').catch(() => {});
      return;
    }
    void startDesktopWindowDragging();
  });
}

export async function getDesktopInfo(): Promise<DesktopInfo> {
  if (isTauriRuntime()) {
    try {
      const info = await tauriInvoke<DesktopInfo>('get_desktop_info');
      if (info.platform) {
        cachedDesktopPlatform = info.platform;
      }
      return info;
    } catch {
      // Fallback below.
    }
  }
  return {
    desktop: isDesktopQueryOrRuntime(),
    miniMode: false,
    alwaysOnTop: false,
  };
}

export async function setDesktopMiniMode(mini: boolean): Promise<boolean> {
  if (isTauriRuntime()) return tauriInvoke<boolean>('set_mini_mode', { mini });
  return mini;
}

export async function toggleDesktopAlwaysOnTop(): Promise<boolean> {
  if (isTauriRuntime()) return tauriInvoke<boolean>('toggle_always_on_top');
  return false;
}

export async function readDesktopClipboardText(): Promise<string> {
  if (isTauriRuntime()) {
    try {
      return await tauriInvoke<string>('read_clipboard_text');
    } catch {
      // Fallback below.
    }
  }
  if (typeof navigator !== 'undefined' && navigator.clipboard?.readText) {
    return navigator.clipboard.readText();
  }
  return '';
}

export async function readDesktopClipboardImage(): Promise<string> {
  if (isTauriRuntime()) {
    try {
      return (await tauriInvoke<string>('read_clipboard_image')) || '';
    } catch {
      return '';
    }
  }
  return '';
}

export async function captureDesktopScreen(): Promise<string> {
  if (isTauriRuntime()) {
    try {
      return (await tauriInvoke<string>('capture_screen_image')) || '';
    } catch {
      return '';
    }
  }
  return '';
}

export async function openDesktopDataDir(): Promise<boolean> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('open_data_dir');
    return true;
  }
  return false;
}

export async function hideDesktopWindow(): Promise<boolean> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('hide_to_tray');
    return true;
  }
  return false;
}

export async function minimiseDesktopWindow(): Promise<void> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('minimise_window');
  }
}

export async function toggleMaximiseDesktopWindow(): Promise<boolean> {
  if (isTauriRuntime()) return tauriInvoke<boolean>('toggle_maximise_window');
  return false;
}

export async function setDesktopMaximizeButtonRect(rect: {
  x: number;
  y: number;
  width: number;
  height: number;
  dpr?: number;
}): Promise<void> {
  const resolvedDpr = rect.dpr ?? (typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1);
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('set_maximize_button_rect', {
        x: rect.x,
        y: rect.y,
        width: rect.width,
        height: rect.height,
        dpr: resolvedDpr,
      });
    } catch {
      // Ignore bridge errors during teardown.
    }
  }
}

export async function showDesktopWindowSystemMenu(): Promise<boolean> {
  if (isTauriRuntime()) {
    try {
      return await tauriInvoke<boolean>('show_window_system_menu');
    } catch {
      return false;
    }
  }
  return false;
}

export async function syncDesktopWindowAppearance(
  isDark: boolean,
  r: number,
  g: number,
  b: number,
): Promise<void> {
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('sync_window_appearance', { isDark, r, g, b });
    } catch {
      // Ignore bridge errors in browser preview.
    }
  }
}

export async function showDesktopPetMenu() {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('show_pet_menu');
  }
}

export async function getCloseAction() {
  if (isTauriRuntime()) {
    try {
      return (await tauriInvoke<string>('get_close_action')) || 'ask';
    } catch {
      return 'ask';
    }
  }
  return 'ask';
}

export async function setCloseAction(action: string) {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('set_close_action', { action });
    return;
  }
  throw new Error('桌面端不支持关闭偏好');
}

export async function closeDesktopWindow(): Promise<void> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('close_window');
    return;
  }
  await quitDesktopApp();
}

export async function quitDesktopApp(): Promise<void> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('quit_app');
  }
}

export async function setDesktopHotkeys(focus: string, screenshot: string): Promise<DesktopInfo> {
  if (isTauriRuntime()) {
    return tauriInvoke<DesktopInfo>('set_desktop_hotkeys', { focus, screenshot });
  }
  throw new Error('仅桌面客户端支持自定义全局热键');
}

export async function openDesktopLogsDir(): Promise<boolean> {
  if (isTauriRuntime()) {
    await tauriInvoke<void>('open_logs_dir');
    return true;
  }
  return false;
}

export async function exportDesktopDiagnostics(): Promise<string> {
  if (isTauriRuntime()) {
    return tauriInvoke<string>('export_diagnostic_bundle');
  }
  throw new Error('仅桌面客户端支持导出壳层诊断包');
}

export async function notifyDesktop(title: string, body: string): Promise<void> {
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('show_notification', { title, body });
      return;
    } catch {
      // Fallback below.
    }
  }
  if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
    new Notification(title, { body });
  }
}

export async function setDesktopQuietHours(enabled: boolean, startHHMM: string, endHHMM: string): Promise<boolean> {
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('set_quiet_hours', { enabled, startHhmm: startHHMM, endHhmm: endHHMM });
  }
  return enabled;
}

export async function setDesktopAutostart(enabled: boolean): Promise<boolean> {
  if (isTauriRuntime()) return tauriInvoke<boolean>('set_autostart', { enabled });
  return false;
}

export async function testDesktopRemoteServer(remoteURL: string, remoteToken = ''): Promise<RemoteProbeResult> {
  if (isTauriRuntime()) {
    return tauriInvoke<RemoteProbeResult>('test_remote_server', { remoteUrl: remoteURL, remoteToken });
  }
  return { ok: false, message: '请在桌面端壳内测试远程服务器' };
}

export async function saveDesktopConnectionMode(
  mode: 'local' | 'remote',
  remoteURL: string,
  remoteToken = '',
  clearToken = false,
): Promise<DesktopInfo> {
  if (isTauriRuntime()) {
    if (remoteToken || clearToken) {
      return tauriInvoke<DesktopInfo>('save_remote_connection', {
        mode,
        remoteUrl: remoteURL,
        remoteToken,
        clearToken,
      });
    }
    return tauriInvoke<DesktopInfo>('save_connection_mode', { mode, remoteUrl: remoteURL });
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, mode, remoteUrl: remoteURL };
}

export async function reconnectDesktopRemoteServer(): Promise<DesktopInfo | null> {
  if (isTauriRuntime()) return tauriInvoke<DesktopInfo>('reconnect_remote_server');
  return null;
}

export function subscribeDesktopQuickFocus(callback: () => void): () => void {
  if (typeof window === 'undefined') return () => {};
  if (isTauriRuntime()) return subscribeTauriEvent('nisoo:quick-focus', () => callback());
  return () => {};
}

export function subscribeDesktopQuickScreenshot(callback: (dataUri: string) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { image?: string }) => {
    const img = typeof payload?.image === 'string' ? payload.image.trim() : '';
    if (img) callback(img);
  };
  if (isTauriRuntime()) return subscribeTauriEvent('nisoo:quick-screenshot', handler);
  return () => {};
}

export async function setDesktopPetMode(pet: boolean): Promise<boolean> {
  if (isTauriRuntime()) return tauriInvoke<boolean>('set_pet_mode', { pet });
  return pet;
}

export async function setDesktopPetDisplayMode(mode: PetDisplayMode): Promise<PetDisplayMode> {
  if (isTauriRuntime()) return tauriInvoke<PetDisplayMode>('set_pet_display_mode', { mode });
  return mode;
}

export async function setDesktopStartInPetMode(enabled: boolean): Promise<DesktopInfo> {
  if (isTauriRuntime()) return tauriInvoke<DesktopInfo>('set_start_in_pet_mode', { enabled });
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, startInPetMode: enabled };
}

export async function setDesktopForegroundSense(enabled: boolean): Promise<DesktopInfo> {
  if (isTauriRuntime()) return tauriInvoke<DesktopInfo>('set_foreground_sense', { enabled });
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, foregroundSenseEnabled: enabled };
}

export async function pauseDesktopForegroundSense(minutes: number): Promise<DesktopInfo> {
  if (isTauriRuntime()) return tauriInvoke<DesktopInfo>('pause_foreground_sense', { minutes });
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false };
}

export async function getDesktopForegroundSnapshot(): Promise<ForegroundSnapshot | null> {
  if (isTauriRuntime()) {
    try {
      return await tauriInvoke<ForegroundSnapshot>('get_foreground_snapshot');
    } catch {
      return null;
    }
  }
  return null;
}

export function subscribeDesktopPetMode(callback: (pet: boolean, displayMode?: PetDisplayMode) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { pet?: boolean; displayMode?: PetDisplayMode }) => {
    callback(Boolean(payload?.pet), payload?.displayMode);
  };
  if (isTauriRuntime()) return subscribeTauriEvent('nisoo:pet-mode', handler);
  return () => {};
}

export function subscribeDesktopCareNudge(callback: (payload: { title: string; body: string }) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { title?: string; body?: string }) => {
    if (payload?.body) {
      callback({ title: payload.title || 'Nisoo 护肝提醒', body: payload.body });
    }
  };
  if (isTauriRuntime()) return subscribeTauriEvent('nisoo:care-nudge', handler);
  return () => {};
}
