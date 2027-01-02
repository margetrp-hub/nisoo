# nisoo 桌面桥接协议（冻结版）

日期：2026-12-31
状态：**协议冻结**。React 前端只依赖本协议，不依赖壳实现。
唯一桌面壳实现为 **Tauri 2**（`desktop-tauri/` + `go/webui/src/lib/desktopBridge.ts`，Wails v2 分支已退役删除）。换壳或升级时接口签名不变，只换实现层；新能力先改本协议再写代码。

## 原则

- 前端调用面 = `desktopBridge.ts` 导出的函数与类型，禁止组件直接摸壳的原生绑定
  （Tauri 的 `invoke` / `listen` 都只能出现在桥接层内部）。
- 未实现能力返回明确错误（reject / throw），禁止假成功、禁止静默降级成错误状态；
  纯浏览器环境（无壳）允许返回协议定义的缺省值。
- 事件名保留 `erdai:*` 前缀（历史命名），改名需双发过渡一个版本。

## 类型

```ts
type PetDisplayMode = 'off' | 'medallion' | 'head' | 'expanded';

type DesktopInfo = {
  desktop: boolean;
  miniMode: boolean;
  petMode?: boolean;
  petDisplayMode?: PetDisplayMode;
  startInPetMode?: boolean;
  alwaysOnTop: boolean;
  hiddenToTray?: boolean;
  dataDir?: string;
  version?: string;
  mode?: string;                 // local | remote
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
  hasRemoteToken?: boolean;      // 只暴露有无，永不回传 token 本体
  authRequired?: boolean;
  authVerified?: boolean;
  hotkey?: string;
  trayReady?: boolean;
  quietHoursEnabled?: boolean;
  quietStart?: string;           // HH:MM
  quietEnd?: string;             // HH:MM
  autostartSupported?: boolean;
  autostartEnabled?: boolean;
  foregroundSenseEnabled?: boolean;
  foregroundPausedUntil?: string;
};

type ForegroundSnapshot = {
  enabled: boolean;
  pausedUntil?: string;
  category: string;
  appName?: string;
  safeTitle?: string;            // 脱敏标题，禁止回传完整窗口标题
  blocked: boolean;
  updatedAt: string;
};

type RemoteProbeResult = {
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
```

## 方法（前端 → 壳）

| 桥接函数 | 壳 command | 入参 | 返回 |
|---|---|---|---|
| getDesktopInfo | GetDesktopInfo | — | DesktopInfo |
| setDesktopMiniMode | SetMiniMode | mini: boolean | boolean |
| setDesktopPetMode | SetPetMode | pet: boolean | boolean |
| setDesktopPetDisplayMode | SetPetDisplayMode | mode: PetDisplayMode | PetDisplayMode |
| setDesktopStartInPetMode | SetStartInPetMode | enabled: boolean | DesktopInfo |
| toggleDesktopAlwaysOnTop | ToggleAlwaysOnTop | — | boolean |
| setDesktopForegroundSense | SetForegroundSense | enabled: boolean | DesktopInfo |
| pauseDesktopForegroundSense | PauseForegroundSense | minutes: number | DesktopInfo |
| getDesktopForegroundSnapshot | GetForegroundSnapshot | — | ForegroundSnapshot \| null |
| readDesktopClipboardText | ReadClipboardText | — | string |
| readDesktopClipboardImage | ReadClipboardImage | — | string（data URI，空串=无图） |
| captureDesktopScreen | CaptureScreenImage | — | string（data URI） |
| openDesktopDataDir | OpenDataDir | — | boolean |
| hideDesktopWindow | HideToTray | — | boolean |
| minimiseDesktopWindow | MinimiseWindow | — | void |
| toggleMaximiseDesktopWindow | ToggleMaximiseWindow | — | boolean |
| closeDesktopWindow | CloseWindow | — | void（按关闭偏好执行） |
| showDesktopPetMenu | ShowPetMenu | — | void |
| getCloseAction | GetCloseAction | — | string（ask/tray/quit） |
| setCloseAction | SetCloseAction | action: string | void |
| quitDesktopApp | QuitApp | — | void |
| notifyDesktop | ShowNotification | title, body: string | void |
| setDesktopQuietHours | SetQuietHours | enabled, startHHMM, endHHMM | boolean |
| setDesktopAutostart | SetAutostart | enabled: boolean | boolean |
| testDesktopRemoteServer | TestRemoteServerWithToken | remoteURL, remoteToken | RemoteProbeResult |
| saveDesktopConnectionMode | SaveRemoteConnection | mode, remoteURL, remoteToken, clearToken | DesktopInfo |
| reconnectDesktopRemoteServer | ReconnectRemoteServer | — | DesktopInfo \| null |

注：`TestRemoteServer`（无 token）与 `SaveConnectionMode`（旧签名）为兼容保留，
新实现可合并为带 token 的版本，桥接层负责适配，前端调用面不变。

## 事件（壳 → 前端）

| 事件名 | payload | 触发 |
|---|---|---|
| erdai:quick-focus | — | Alt+Space 全局热键唤起 |
| erdai:quick-screenshot | { image: string }（data URI） | 快速截屏完成 |
| erdai:pet-mode | { pet: boolean, displayMode?: PetDisplayMode } | 桌宠模式变化 |
| erdai:care-nudge | { title: string, body: string } | 护肝提醒（逻辑在 Go Core） |

## 安全边界

- token 只进不出：前端可写入，永不读回本体，状态只暴露 hasRemoteToken。
- 前台感知只回 category/appName/safeTitle，禁止完整窗口标题与内容。
- 截屏与剪贴板读图必须由用户动作触发，禁止后台静默采集。
- 壳权限最小化：Tauri capabilities 逐项授权，禁止开全集。
