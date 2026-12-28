// desktopBridge —— nisoo 前端与桌面壳之间的唯一桥接层（三壳共用同一份前端）。
//
// 分发顺序（每个导出函数一致）：
//   1. Wails 壳：window.go.main.App 绑定存在时走原有 Wails 调用（双构建期保留）；
//   2. Tauri 壳：检测到 window.__TAURI__ / __TAURI_INTERNALS__ 时走 Tauri command；
//   3. 网页 fallback：两者都不在时保留原有浏览器降级行为。
// 事件订阅同理：优先 Wails runtime.EventsOn，其次 Tauri listen，最后空退订。
//
// Tauri 约定：
//   - command 名与 Rust 侧 #[tauri::command] 函数名一致（snake_case）；
//   - invoke 传参用 camelCase，Tauri v2 自动映射到 Rust 的 snake_case 参数
//     （如 remoteUrl -> remote_url、startHhmm -> start_hhmm）；
//   - 事件名与 Wails 期一致（erdai:*），payload 形状与 Wails EventsOn 相同，
//     Rust 侧 emit 时请保持同样的字段名（如 { image } / { pet, displayMode }）。
//
// 依赖说明：Tauri 分支用动态 import('@tauri-apps/api/...') 懒加载，Wails / 网页
// 运行时不会执行该分支、不会加载对应 chunk；但构建期打包器仍需解析该包，
// 因此 webui 需把 @tauri-apps/api（v2）加入 dependencies 后再构建 Tauri 版。
// 在依赖加入前，下方两处 @ts-ignore 兜底模块解析的类型错误；依赖就位后可移除。
// 另：Tauri capabilities 需含 core:event:allow-listen 才能订阅事件，
// 退订还需 core:event:allow-unlisten（缺失时退订调用会被拒，本层以 disposed
// 守卫保证退订后不再回调，但 Rust 侧监听会残留到窗口关闭）。

export type PetDisplayMode = 'off' | 'medallion' | 'head' | 'expanded';

export type DesktopInfo = {
  desktop: boolean;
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

type WailsAppBinding = {
  GetDesktopInfo?: () => Promise<DesktopInfo>;
  SetMiniMode?: (mini: boolean) => Promise<boolean>;
  SetPetMode?: (pet: boolean) => Promise<boolean>;
  SetPetDisplayMode?: (mode: PetDisplayMode) => Promise<PetDisplayMode>;
  SetStartInPetMode?: (enabled: boolean) => Promise<DesktopInfo>;
  ToggleAlwaysOnTop?: () => Promise<boolean>;
  SetForegroundSense?: (enabled: boolean) => Promise<DesktopInfo>;
  PauseForegroundSense?: (minutes: number) => Promise<DesktopInfo>;
  GetForegroundSnapshot?: () => Promise<ForegroundSnapshot>;
  ReadClipboardText?: () => Promise<string>;
  ReadClipboardImage?: () => Promise<string>;
  CaptureScreenImage?: () => Promise<string>;
  OpenDataDir?: () => Promise<void>;
  HideToTray?: () => Promise<void>;
  MinimiseWindow?: () => Promise<void>;
  ToggleMaximiseWindow?: () => Promise<boolean>;
  CloseWindow?: () => Promise<void>;
  ShowPetMenu?: () => Promise<void>;
  GetCloseAction?: () => Promise<string>;
  SetCloseAction?: (action: string) => Promise<void>;
  QuitApp?: () => Promise<void>;
  ShowNotification?: (title: string, body: string) => Promise<void>;
  SetQuietHours?: (enabled: boolean, startHHMM: string, endHHMM: string) => Promise<boolean>;
  SetAutostart?: (enabled: boolean) => Promise<boolean>;
  TestRemoteServer?: (remoteURL: string) => Promise<RemoteProbeResult>;
  TestRemoteServerWithToken?: (remoteURL: string, remoteToken: string) => Promise<RemoteProbeResult>;
  SaveConnectionMode?: (mode: string, remoteURL: string) => Promise<DesktopInfo>;
  SaveRemoteConnection?: (mode: string, remoteURL: string, remoteToken: string, clearToken: boolean) => Promise<DesktopInfo>;
  ReconnectRemoteServer?: () => Promise<DesktopInfo>;
};

function getWailsApp(): WailsAppBinding | null {
  if (typeof window === 'undefined') return null;
  const win = window as unknown as {
    go?: { main?: { App?: WailsAppBinding } };
  };
  return win.go?.main?.App || null;
}

// ---------------------------------------------------------------------------
// Tauri 分支基础设施
// ---------------------------------------------------------------------------

// 本层用到的 @tauri-apps/api 最小形状，避免与该包的类型强耦合；
// 动态 import 的结果统一收窄到这两个接口。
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
  // __TAURI_INTERNALS__ 在 Tauri v2 webview 中恒存在；__TAURI__ 仅在
  // withGlobalTauri 开启时注入，两者任一命中即视为 Tauri 壳。
  return win.__TAURI__ !== undefined || win.__TAURI_INTERNALS__ !== undefined;
}

let tauriCorePromise: Promise<{ invoke: TauriInvoke }> | null = null;

function loadTauriCore(): Promise<{ invoke: TauriInvoke }> {
  tauriCorePromise ??= (async () => {
    // @ts-ignore -- @tauri-apps/api 尚未加入 webui 依赖时兜底模块解析错误，加入后可移除此行
    const mod = (await import('@tauri-apps/api/core')) as unknown as { invoke: TauriInvoke };
    return mod;
  })().catch((err: unknown) => {
    // 加载失败不缓存，下次调用可重试（例如 chunk 暂时拉取失败）。
    tauriCorePromise = null;
    throw err;
  });
  return tauriCorePromise;
}

let tauriEventPromise: Promise<{ listen: TauriListen }> | null = null;

function loadTauriEvent(): Promise<{ listen: TauriListen }> {
  tauriEventPromise ??= (async () => {
    // @ts-ignore -- @tauri-apps/api 尚未加入 webui 依赖时兜底模块解析错误，加入后可移除此行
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

// Tauri listen 是异步的（返回 Promise<UnlistenFn>），而现有 subscribe* 签名
// 同步返回退订函数。这里处理竞态：退订发生在 listen 落地之前时，落地后立刻
// 调用 unlisten；disposed 守卫同时保证退订后（含 unlisten 被权限拒绝时）
// handler 不再被回调。订阅失败静默降级，与 Wails 无 runtime 时返回空退订一致。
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
    .catch(() => {
      // 订阅失败（模块加载失败 / capabilities 未授权等）：静默，与网页 fallback 一致。
    });
  return () => {
    disposed = true;
    unlisten?.();
    unlisten = null;
  };
}

// ---------------------------------------------------------------------------
// 导出 API（签名与 Wails 期完全一致，仅内部新增 Tauri 分支）
// ---------------------------------------------------------------------------

export function isDesktopQueryOrRuntime(): boolean {
  if (getWailsApp() !== null) return true;
  if (isTauriRuntime()) return true;
  if (typeof window !== 'undefined') {
    const params = new URLSearchParams(window.location.search);
    if (params.get('desktop') === '1') return true;
  }
  return false;
}

export async function getDesktopInfo(): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.GetDesktopInfo) {
    try {
      return await app.GetDesktopInfo();
    } catch {
      // Fallback below.
    }
  }
  if (isTauriRuntime()) {
    try {
      return await tauriInvoke<DesktopInfo>('get_desktop_info');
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
  const app = getWailsApp();
  if (app?.SetMiniMode) {
    return app.SetMiniMode(mini);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('set_mini_mode', { mini });
  }
  return mini;
}

export async function toggleDesktopAlwaysOnTop(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.ToggleAlwaysOnTop) {
    return app.ToggleAlwaysOnTop();
  }
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('toggle_always_on_top');
  }
  return false;
}

export async function readDesktopClipboardText(): Promise<string> {
  const app = getWailsApp();
  if (app?.ReadClipboardText) {
    return app.ReadClipboardText();
  }
  if (isTauriRuntime()) {
    try {
      return await tauriInvoke<string>('read_clipboard_text');
    } catch {
      // 落到下方浏览器剪贴板 fallback。
    }
  }
  if (typeof navigator !== 'undefined' && navigator.clipboard?.readText) {
    return navigator.clipboard.readText();
  }
  return '';
}

export async function readDesktopClipboardImage(): Promise<string> {
  const app = getWailsApp();
  if (app?.ReadClipboardImage) {
    try {
      return (await app.ReadClipboardImage()) || '';
    } catch {
      return '';
    }
  }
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
  const app = getWailsApp();
  if (app?.CaptureScreenImage) {
    try {
      return (await app.CaptureScreenImage()) || '';
    } catch {
      return '';
    }
  }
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
  const app = getWailsApp();
  if (app?.OpenDataDir) {
    await app.OpenDataDir();
    return true;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('open_data_dir');
    return true;
  }
  return false;
}

export async function hideDesktopWindow(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.HideToTray) {
    await app.HideToTray();
    return true;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('hide_to_tray');
    return true;
  }
  return false;
}

export async function minimiseDesktopWindow(): Promise<void> {
  const app = getWailsApp();
  if (app?.MinimiseWindow) {
    await app.MinimiseWindow();
    return;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('minimise_window');
  }
}

export async function toggleMaximiseDesktopWindow(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.ToggleMaximiseWindow) {
    return app.ToggleMaximiseWindow();
  }
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('toggle_maximise_window');
  }
  return false;
}

export async function showDesktopPetMenu() {
  const app = getWailsApp();
  if (app?.ShowPetMenu) {
    await app.ShowPetMenu();
    return;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('show_pet_menu');
  }
}

export async function getCloseAction() {
  const app = getWailsApp();
  if (app?.GetCloseAction) {
    return (await app.GetCloseAction()) ?? 'ask';
  }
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
  const app = getWailsApp();
  if (app?.SetCloseAction) {
    await app.SetCloseAction(action);
    return;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('set_close_action', { action });
    return;
  }
  throw new Error('桌面端不支持关闭偏好');
}

export async function closeDesktopWindow(): Promise<void> {
  const app = getWailsApp();
  if (app?.CloseWindow) {
    await app.CloseWindow();
    return;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('close_window');
    return;
  }
  await quitDesktopApp();
}

export async function quitDesktopApp(): Promise<void> {
  const app = getWailsApp();
  if (app?.QuitApp) {
    await app.QuitApp();
    return;
  }
  if (isTauriRuntime()) {
    await tauriInvoke<void>('quit_app');
  }
}

export async function notifyDesktop(title: string, body: string): Promise<void> {
  const app = getWailsApp();
  if (app?.ShowNotification) {
    await app.ShowNotification(title, body);
    return;
  }
  if (isTauriRuntime()) {
    try {
      await tauriInvoke<void>('show_notification', { title, body });
      return;
    } catch {
      // 落到下方浏览器 Notification fallback。
    }
  }
  if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
    new Notification(title, { body });
  }
}

export async function setDesktopQuietHours(enabled: boolean, startHHMM: string, endHHMM: string): Promise<boolean> {
  const app = getWailsApp();
  if (app?.SetQuietHours) {
    return app.SetQuietHours(enabled, startHHMM, endHHMM);
  }
  if (isTauriRuntime()) {
    // Rust 参数为 start_hhmm / end_hhmm，camelCase 传参自动映射。
    return tauriInvoke<boolean>('set_quiet_hours', { enabled, startHhmm: startHHMM, endHhmm: endHHMM });
  }
  return enabled;
}

export async function setDesktopAutostart(enabled: boolean): Promise<boolean> {
  const app = getWailsApp();
  if (app?.SetAutostart) {
    return app.SetAutostart(enabled);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('set_autostart', { enabled });
  }
  return false;
}

export async function testDesktopRemoteServer(remoteURL: string, remoteToken = ''): Promise<RemoteProbeResult> {
  const app = getWailsApp();
  if (app?.TestRemoteServerWithToken) {
    return app.TestRemoteServerWithToken(remoteURL, remoteToken);
  }
  if (app?.TestRemoteServer) {
    return app.TestRemoteServer(remoteURL);
  }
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
  const app = getWailsApp();
  if (app?.SaveRemoteConnection) {
    return app.SaveRemoteConnection(mode, remoteURL, remoteToken, clearToken);
  }
  if (app?.SaveConnectionMode) {
    return app.SaveConnectionMode(mode, remoteURL);
  }
  if (isTauriRuntime()) {
    // 涉及 token 写入/清除时走完整版 save_remote_connection；
    // 仅切模式/地址时走 save_connection_mode，不触碰已存 token。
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
  const app = getWailsApp();
  if (app?.ReconnectRemoteServer) {
    return app.ReconnectRemoteServer();
  }
  if (isTauriRuntime()) {
    return tauriInvoke<DesktopInfo>('reconnect_remote_server');
  }
  return null;
}

export function subscribeDesktopQuickFocus(callback: () => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: () => void) => (() => void) | void };
  };
  if (win.runtime?.EventsOn) {
    const off = win.runtime.EventsOn('erdai:quick-focus', callback);
    return typeof off === 'function' ? off : () => {};
  }
  if (isTauriRuntime()) {
    return subscribeTauriEvent('erdai:quick-focus', () => callback());
  }
  return () => {};
}

export function subscribeDesktopQuickScreenshot(callback: (dataUri: string) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { image?: string }) => {
    const img = typeof payload?.image === 'string' ? payload.image.trim() : '';
    if (img) callback(img);
  };
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: (payload?: { image?: string }) => void) => (() => void) | void };
  };
  if (win.runtime?.EventsOn) {
    const off = win.runtime.EventsOn('erdai:quick-screenshot', handler);
    return typeof off === 'function' ? off : () => {};
  }
  if (isTauriRuntime()) {
    return subscribeTauriEvent('erdai:quick-screenshot', handler);
  }
  return () => {};
}

export async function setDesktopPetMode(pet: boolean): Promise<boolean> {
  const app = getWailsApp();
  if (app?.SetPetMode) {
    return app.SetPetMode(pet);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<boolean>('set_pet_mode', { pet });
  }
  return pet;
}

export async function setDesktopPetDisplayMode(mode: PetDisplayMode): Promise<PetDisplayMode> {
  const app = getWailsApp();
  if (app?.SetPetDisplayMode) {
    return app.SetPetDisplayMode(mode);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<PetDisplayMode>('set_pet_display_mode', { mode });
  }
  return mode;
}

export async function setDesktopStartInPetMode(enabled: boolean): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.SetStartInPetMode) {
    return app.SetStartInPetMode(enabled);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<DesktopInfo>('set_start_in_pet_mode', { enabled });
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, startInPetMode: enabled };
}

export async function setDesktopForegroundSense(enabled: boolean): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.SetForegroundSense) {
    return app.SetForegroundSense(enabled);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<DesktopInfo>('set_foreground_sense', { enabled });
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, foregroundSenseEnabled: enabled };
}

export async function pauseDesktopForegroundSense(minutes: number): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.PauseForegroundSense) {
    return app.PauseForegroundSense(minutes);
  }
  if (isTauriRuntime()) {
    return tauriInvoke<DesktopInfo>('pause_foreground_sense', { minutes });
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false };
}

export async function getDesktopForegroundSnapshot(): Promise<ForegroundSnapshot | null> {
  const app = getWailsApp();
  if (app?.GetForegroundSnapshot) {
    try {
      return await app.GetForegroundSnapshot();
    } catch {
      return null;
    }
  }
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
  const win = window as unknown as {
    runtime?: {
      EventsOn?: (
        eventName: string,
        cb: (payload?: { pet?: boolean; displayMode?: PetDisplayMode }) => void,
      ) => (() => void) | void;
    };
  };
  if (win.runtime?.EventsOn) {
    const off = win.runtime.EventsOn('erdai:pet-mode', handler);
    return typeof off === 'function' ? off : () => {};
  }
  if (isTauriRuntime()) {
    return subscribeTauriEvent('erdai:pet-mode', handler);
  }
  return () => {};
}

export function subscribeDesktopCareNudge(callback: (payload: { title: string; body: string }) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const handler = (payload?: { title?: string; body?: string }) => {
    if (payload?.body) {
      callback({ title: payload.title || '阿栖护肝提醒', body: payload.body });
    }
  };
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: (payload?: { title?: string; body?: string }) => void) => (() => void) | void };
  };
  if (win.runtime?.EventsOn) {
    const off = win.runtime.EventsOn('erdai:care-nudge', handler);
    return typeof off === 'function' ? off : () => {};
  }
  if (isTauriRuntime()) {
    return subscribeTauriEvent('erdai:care-nudge', handler);
  }
  return () => {};
}
