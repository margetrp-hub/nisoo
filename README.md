# Nisoo

<p align="center">
  <strong>简体中文</strong> · <a href="./README.en.md">English</a> · <a href="./CONTEXT.md">架构与术语真源</a> · <a href="./docs/QUICKSTART_API_KEY.md">30 秒填 Key 上手</a> · <a href="./SYSTEM_GUIDE.md">系统架构说明</a> · <a href="./CHANGELOG.md">更新日志</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Code License: Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/official%20content-CC%20BY--NC--SA%204.0-f59e0b" alt="Official Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v2027.102.1-0ea5e9" alt="Release v2027.102.1" /></a>
  <img src="https://img.shields.io/badge/Desktop-Rust%20%C2%B7%20Tauri%202-ea580c" alt="Rust Tauri 2 Desktop" />
  <img src="https://img.shields.io/badge/Core-Pure%20Go%20%C2%B7%200%20CGO-00add8" alt="Core Pure Go 0 CGO" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20%C2%B7%20Schema%20v91-336791" alt="SQLite WAL Schema v91" />
</p>

**Nisoo 是一款本地优先（Local-First）的个人 AI 工作区——自带受控编程代理与可选陪伴角色。**

你可以从第一天就把它当成**本地 AI 协作与编程代理工作台**来用：一个桌面窗口管住本机编程代理（Codex / Claude Code / Gemini CLI / ACP 1 / MCP）、并行会话、工作工厂看板与审批、长期记忆和项目文档，所有数据留在你自己的 SQLite WAL（Schema v91）里，**换任何模型或代理资产不丢**；如果你也想要有温度的搭档，随时切到「闲聊」打开可选的 2.5D 伙伴、语音、家园或社群通知渠道，两者**共享大脑但规则硬隔离**，绝不互相污染。

> **双许可边界清晰**：全部软件源码遵循 **Apache 2.0**（[`LICENSE`](./LICENSE)），可自由自托管、二次开发并搭配你自己的原创角色商用；官方品牌标识与官方美术/角色内容遵循独立内容许可（[`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md)）。架构边界见 [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md)。

---

## 实机界面预览（`v2027.102.1`）

<p align="center">
  <img src="./docs/screenshots/nisoo-workspace-dark.png" alt="Nisoo 主工作台（深色黑金主题）" width="100%" />
</p>
<p align="center"><sub>主工作台（深色主题）：左侧状态分组会话栏、中央对话与流式回执、顶部「干活 / 闲聊」双段切换、右侧可收起任务看板与 `Ctrl+K` 顶部 Spotlight 命令面板</sub></p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-workspace-light.png" alt="Nisoo 温润纸墨浅色主题与右侧面板" />
      <br />
      <sub><b>温润纸墨浅色主题</b><br />深浅双色统一 Token，支持支线旁聊持久化、断流续写与防丢草稿</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-work-factory.png" alt="工作工厂看板与总览" />
      <br />
      <sub><b>工作工厂看板 & 总览</b><br />待排 / 进行中 / 验收中 / 等你拍板（支持审批与一键批准）/ 已完成</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-partners-governance.png" alt="本地角色、执行代理与外部 BOT 分层治理" />
      <br />
      <sub><b>伙伴与代理分层治理</b><br />按实体硬隔离记忆范围、执行权限（只读 / 危险先批 / 自动）与模型路由</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-settings-storage.png" alt="整页设置中心、每日自动滚动快照与二次确认" />
      <br />
      <sub><b>整页设置 · 自动滚动热备 · 二次确认</b><br />每日 `VACUUM INTO` 滚动快照、安全无锁恢复、脱敏诊断包与全站 `UiPopconfirm` 护栏</sub>
    </td>
  </tr>
</table>

---

## 第一天怎么用：核心工作区 vs 可选模块

为了让新用户第一眼看清主线，Nisoo 在产品与运行时层面严格拆成两层（完整契约见 [`CONTEXT.md`](./CONTEXT.md) 与 [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md)）：

### 1. 核心工作区（默认启用 · 干活模式）
- **统一对话与多代理并行派活（ACP 1 / MCP）**：接入本机已有订阅代理（Codex、Claude Code、Gemini CLI、Antigravity、WorkBuddy、OpenCode、Cursor 或自定义 stdio ACP 适配器），支持同引擎多活并行、独立 `git worktree` 写隔离、执行期 Git 推送锁与回合内交互审批卡。
- **工作工厂看板与可信持久化**：内置 `待排 / 进行中 / 验收中 / 等你拍板 / 已完成` 看板、可同步目标（`workspace_goals`）、支线旁聊持久化（`companion_side_chats`）、防丢草稿、流式断连续写与单轮对话/文件双模式回退（Checkpoints）。
- **本地优先数据安全与三端共享大脑**：单一 SQLite WAL（Schema v91），内置每日自动 `VACUUM INTO` 滚动快照（保留 5 份）与重启前安全无锁恢复；高危删除/恢复/归档操作统一带二次确认；支持电脑 / 云端 / 手机三端增量大脑同步（执行层 16 张物理表与密钥严格隔离不入同步，由 `go/boundary_guard_test.go` 自动化锁死）。
- **原生桌面体验**：Rust + Tauri 2 桌面壳，提供系统托盘、自定义全局热键（默认 `Alt+Space` 快聊、`Alt+Shift+S` 截屏直问）、Win32 DWM 标题栏同步与 Snap Layouts、7 天轮转壳日志与一键脱敏诊断包导出。

### 2. 可选模块（按需开启 · 闲聊与通知渠道）
- **陪伴角色、2.5D 外观与语音**：支持新建或导入自有角色（`Nisoo Pack v1` / 兼容 SillyTavern CCv3 JSON），提供零滑块 2.5D 纸偶注册表、免 Key Microsoft Edge Neural / Fish Audio / Gemini / OpenAI 语音矩阵，以及可选的家园空间；仅在「闲聊」模式下加载角色口吻与互动规则，绝不污染「干活」模式。
- **社群通知渠道（可选插件模式）**：按需启用 QQ 官方 / OneBot v11 / Discord / 飞书 / Telegram / WebChat 渠道，将后台任务回执或闲聊分身接到常用聊天工具。
- **离线本地模型套件（100% 可选）**：大多数用户只需贴 1 个任意兼容 OpenAI/Anthropic/Gemini 的 API Key 即可开用；有纯离线需求时可选配 [`docs/NISOO_MODELS.md`](./docs/NISOO_MODELS.md)。

---

## 平台与发布状态说明（精确口径）

> **架构口径**：**核心运行时**（`go/`）为纯 Go（`CGO_ENABLED=0`）单体二进制；**桌面外壳**（`desktop-tauri/`）为 Rust + Tauri 2（调用操作系统原生窗口/热键/凭据库 API，并非纯 Go）；CI 中部分平台竞态测试（`-race`）会按需开启 CGO。

| 平台 | 构建形态 | 当前发版状态 | 说明 |
| --- | --- | --- | --- |
| **Windows x64** | Rust + Tauri 2 壳 + 纯 Go Core Sidecar | **Release 直接提供便携版 `.zip` + `SHA256SUMS`** | 未购买商业代码签名证书，首次运行可能弹出 SmartScreen，请核对校验和后放行 |
| **Docker（Linux）** | 纯 Go（`0 CGO`）单容器 | **`compose.lite.yml` / `compose.companion.yml` 可直接自托管** | 支持只读根文件系统与 `cap_drop: ALL` 生产加固（[`compose.production.yml`](./compose.production.yml)） |
| **Android** | Capacitor + 共享 WebUI（可选内嵌纯 Go ARM64 内核） | **支持源码构建与独立发版 APK** | 详见 [`mobile/README.md`](./mobile/README.md)，Release 强制校验禁用非回环明文 HTTP |
| **macOS / Linux 桌面** | Rust + Tauri 2 壳 + 纯 Go Core Sidecar | **源码可编 & CI 持续校验（公证安装包待后续发版）** | macOS 已内置原生 Overlay 标题栏、App 菜单与 Keychain 存储，需本地 `cargo`/Tauri 构建 |

---

## 快速开始

### 方式一：Windows 桌面版（30 秒填 Key 上手）

从 [Releases](https://github.com/ohlao/nisoo/releases) 下载最新 `Nisoo-v2027.102.1-windows-amd64-portable.zip`，解压后双击 `nisoo-desktop.exe`：
- 粘贴任意主流服务商 API Key（DeepSeek / GLM / 通义千问 / Gemini / OpenAI / OpenRouter / Kimi / Grok / 自定义中转）或直接发现本机已登录的 Codex / Claude Code / Gemini CLI 即可开始干活；详见 [30 秒填 Key 上手指南](./docs/QUICKSTART_API_KEY.md)。
- 本地数据默认保存在 `%LOCALAPPDATA%\Nisoo`，远程连接令牌经 Windows DPAPI 加密存储。

从源码构建桌面端：

```powershell
npm --prefix go/webui ci
powershell -ExecutionPolicy Bypass -File scripts/build-desktop-tauri.ps1
```

### 方式二：Docker 自托管 / 24h 云端大脑

```bash
cp runtime.lite.env.example runtime.lite.env
docker compose -f compose.lite.yml up -d
# 打开 http://127.0.0.1:6282/chat（初始化管理员密钥位于 data/lite-secrets.env）
```

### 方式三：纯 Go 单二进制编译

```bash
cd go/webui && npm ci && npm run build
cd .. && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o nisoo-runtime .
./nisoo-runtime --lite --data-dir ./data
```

---

## 仓库结构与自动化测试

```text
nisoo/
├── go/                      # 纯 Go (0 CGO) 核心运行时、SQLite WAL (Schema v91) 与 API 网关
│   └── webui/               # React 19 + TypeScript + Craft UI v27.101.1 单主界面前端
├── desktop-tauri/           # Rust + Tauri 2 唯一桌面壳（托盘 / 热键 / DWM / 日志 / Keyring）
├── mobile/                  # Android Capacitor 原生壳（复用同一份 go/webui/dist）
├── bridge/                  # 本地任务队列与隔离 git worktree 执行桥接
├── runner/                  # Codex / DSH / ACP 1 / Codync 流式适配器
├── scripts/                 # 桌面构建、公开仓干净导出与 Playwright E2E 回归脚本
└── docs/                    # 架构边界、命名规范、上手文档与实机演示截图
```

本地验证命令：

```bash
# Go 核心单测、数据边界棘轮与文档同步门禁
cd go && go test ./...

# WebUI 类型检查、契约单测与构建
npm --prefix go/webui run typecheck
npm --prefix go/webui test
npm --prefix go/webui run build

# Playwright 核心业务 E2E（持久化、滚动热备、二次确认、Spotlight 几何）
npm --prefix go/webui run test:e2e

# Rust Tauri 2 桌面壳检查与单测
cd desktop-tauri/src-tauri && cargo fmt --check && cargo clippy --all-targets -- -D warnings && cargo test
```

---

## 贡献与安全

- 请阅读 [`CONTRIBUTING.md`](./CONTRIBUTING.md) 与 [`CONTEXT.md`](./CONTEXT.md) 了解代码规范、CSS Token 棘轮与三层数据同步边界。
- 发现安全漏洞请按 [`SECURITY.md`](./SECURITY.md) 私下报告。
