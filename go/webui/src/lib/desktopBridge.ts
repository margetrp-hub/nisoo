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

export function isDesktopQueryOrRuntime(): boolean {
  if (getWailsApp() !== null) return true;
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
  return mini;
}

export async function toggleDesktopAlwaysOnTop(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.ToggleAlwaysOnTop) {
    return app.ToggleAlwaysOnTop();
  }
  return false;
}

export async function readDesktopClipboardText(): Promise<string> {
  const app = getWailsApp();
  if (app?.ReadClipboardText) {
    return app.ReadClipboardText();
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
  return '';
}

export async function openDesktopDataDir(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.OpenDataDir) {
    await app.OpenDataDir();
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
  return false;
}

export async function minimiseDesktopWindow(): Promise<void> {
  const app = getWailsApp();
  if (app?.MinimiseWindow) {
    await app.MinimiseWindow();
  }
}

export async function toggleMaximiseDesktopWindow(): Promise<boolean> {
  const app = getWailsApp();
  if (app?.ToggleMaximiseWindow) {
    return app.ToggleMaximiseWindow();
  }
  return false;
}

export async function showDesktopPetMenu() {
  await getWailsApp()?.ShowPetMenu?.();
}

export async function getCloseAction() {
  return getWailsApp()?.GetCloseAction?.() ?? 'ask';
}

export async function setCloseAction(action: string) {
  const app = getWailsApp();
  if (!app?.SetCloseAction) throw new Error('桌面端不支持关闭偏好');
  await app.SetCloseAction(action);
}

export async function closeDesktopWindow(): Promise<void> {
  const app = getWailsApp();
  if (app?.CloseWindow) {
    await app.CloseWindow();
    return;
  }
  await quitDesktopApp();
}

export async function quitDesktopApp(): Promise<void> {
  const app = getWailsApp();
  if (app?.QuitApp) {
    await app.QuitApp();
  }
}

export async function notifyDesktop(title: string, body: string): Promise<void> {
  const app = getWailsApp();
  if (app?.ShowNotification) {
    await app.ShowNotification(title, body);
    return;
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
  return enabled;
}

export async function setDesktopAutostart(enabled: boolean): Promise<boolean> {
  const app = getWailsApp();
  if (app?.SetAutostart) {
    return app.SetAutostart(enabled);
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
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, mode, remoteUrl: remoteURL };
}

export async function reconnectDesktopRemoteServer(): Promise<DesktopInfo | null> {
  const app = getWailsApp();
  if (app?.ReconnectRemoteServer) {
    return app.ReconnectRemoteServer();
  }
  return null;
}

export function subscribeDesktopQuickFocus(callback: () => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: () => void) => (() => void) | void };
  };
  const off = win.runtime?.EventsOn?.('erdai:quick-focus', callback);
  return typeof off === 'function' ? off : () => {};
}

export function subscribeDesktopQuickScreenshot(callback: (dataUri: string) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: (payload?: { image?: string }) => void) => (() => void) | void };
  };
  const off = win.runtime?.EventsOn?.('erdai:quick-screenshot', (payload) => {
    const img = typeof payload?.image === 'string' ? payload.image.trim() : '';
    if (img) callback(img);
  });
  return typeof off === 'function' ? off : () => {};
}

export async function setDesktopPetMode(pet: boolean): Promise<boolean> {
  const app = getWailsApp();
  if (app?.SetPetMode) {
    return app.SetPetMode(pet);
  }
  return pet;
}

export async function setDesktopPetDisplayMode(mode: PetDisplayMode): Promise<PetDisplayMode> {
  const app = getWailsApp();
  if (app?.SetPetDisplayMode) {
    return app.SetPetDisplayMode(mode);
  }
  return mode;
}

export async function setDesktopStartInPetMode(enabled: boolean): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.SetStartInPetMode) {
    return app.SetStartInPetMode(enabled);
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, startInPetMode: enabled };
}

export async function setDesktopForegroundSense(enabled: boolean): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.SetForegroundSense) {
    return app.SetForegroundSense(enabled);
  }
  return { desktop: isDesktopQueryOrRuntime(), miniMode: false, alwaysOnTop: false, foregroundSenseEnabled: enabled };
}

export async function pauseDesktopForegroundSense(minutes: number): Promise<DesktopInfo> {
  const app = getWailsApp();
  if (app?.PauseForegroundSense) {
    return app.PauseForegroundSense(minutes);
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
  return null;
}

export function subscribeDesktopPetMode(callback: (pet: boolean, displayMode?: PetDisplayMode) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const win = window as unknown as {
    runtime?: {
      EventsOn?: (
        eventName: string,
        cb: (payload?: { pet?: boolean; displayMode?: PetDisplayMode }) => void,
      ) => (() => void) | void;
    };
  };
  const off = win.runtime?.EventsOn?.('erdai:pet-mode', (payload) => {
    callback(Boolean(payload?.pet), payload?.displayMode);
  });
  return typeof off === 'function' ? off : () => {};
}

export function subscribeDesktopCareNudge(callback: (payload: { title: string; body: string }) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const win = window as unknown as {
    runtime?: { EventsOn?: (eventName: string, cb: (payload?: { title?: string; body?: string }) => void) => (() => void) | void };
  };
  const off = win.runtime?.EventsOn?.('erdai:care-nudge', (payload) => {
    if (payload?.body) {
      callback({ title: payload.title || '阿栖护肝提醒', body: payload.body });
    }
  });
  return typeof off === 'function' ? off : () => {};
}
