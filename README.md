# Nisoo

<p align="center">
  <strong>简体中文</strong> · <a href="./README.en.md">English</a> · <a href="./docs/QUICKSTART_API_KEY.md">快速上手</a> · <a href="./CHANGELOG.md">更新日志</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/content-CC%20BY--NC--SA%204.0-f59e0b" alt="Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v2027.102.1-0ea5e9" alt="Release v2027.102.1" /></a>
  <img src="https://img.shields.io/badge/Desktop-Rust%20%C2%B7%20Tauri%202-ea580c" alt="Rust Tauri 2" />
  <img src="https://img.shields.io/badge/Core-Go%20%C2%B7%200%20CGO-00add8" alt="Pure Go Core" />
  <img src="https://img.shields.io/badge/SQLite-Schema%20v91-336791" alt="SQLite Schema v91" />
</p>

**本地优先的个人 AI 工作区，自带受控编程代理与可选陪伴角色。**

默认即可作为本地 AI 工作台使用：在一个桌面窗口里管理本机编程代理（Codex / Claude Code / Gemini CLI 等）、任务看板与长期记忆，所有数据留在本地；需要时切到「闲聊」，按需开启 2.5D 角色、语音、家园或消息渠道。

---

## 界面预览

<p align="center">
  <img src="./docs/screenshots/nisoo-workspace-dark.png" alt="Nisoo 深色工作台" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-workspace-light.png" alt="浅色工作台" />
      <br /><sub><b>浅色工作台</b></sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-work-factory.png" alt="任务看板与审批" />
      <br /><sub><b>任务看板与审批</b></sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-partners-governance.png" alt="伙伴与权限治理" />
      <br /><sub><b>伙伴与权限治理</b></sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-settings-storage.png" alt="设置与自动备份" />
      <br /><sub><b>设置与自动备份</b></sub>
    </td>
  </tr>
</table>

---

## 核心功能

### 干活（默认）
- **多代理调度**：接入本机 Codex、Claude Code、Gemini CLI、OpenCode、Cursor 等代理，隔离工作树写入，高危操作审批后执行。
- **看板与记忆**：统一管理任务进度、长期目标、支线对话与长期记忆，切换模型不丢上下文。
- **本地优先**：数据保存在本地 SQLite，内置每日自动备份与一键恢复，支持按需开启多端同步。
- **原生桌面**：Rust + Tauri 2 桌面端，支持系统托盘、全局热键（`Alt+Space` 快聊、`Alt+Shift+S` 截屏直问）与脱敏诊断导出。

### 闲聊与渠道（按需开启）
- **角色与语音**：自建或导入本地角色、2.5D 外观、语音与家园，与「干活」模式相互隔离。
- **消息渠道**：可选接入 QQ、OneBot、Discord、飞书、Telegram、WebChat。
- **离线模型**：默认贴入任意兼容 API Key 即可使用；离线部署见 [`docs/NISOO_MODELS.md`](./docs/NISOO_MODELS.md)。

---

## 平台支持

| 平台 | 形态 | 当前状态 |
| --- | --- | --- |
| **Windows x64** | Rust (Tauri 2) + Go 核心 (`0 CGO`) | [Releases](https://github.com/ohlao/nisoo/releases) 提供便携 `.zip` 与 `SHA256SUMS`（未签名） |
| **Docker** | Go 单容器 (`0 CGO`) | `compose.lite.yml` / `compose.companion.yml` 可直接自托管 |
| **Android** | Capacitor + 共享前端 | 支持源码构建（[`mobile/README.md`](./mobile/README.md)） |
| **macOS / Linux** | Rust (Tauri 2) + Go 核心 | 支持源码构建（预编译包待后续提供） |

---

## 快速开始

**Windows 桌面版**：在 [Releases](https://github.com/ohlao/nisoo/releases) 下载便携 `.zip`，解压运行 `nisoo-desktop.exe`，贴入任意 API Key 或直接连接本机已登录代理即可（未签名包如遇 SmartScreen，核对 `SHA256SUMS` 后放行）。

**Docker 自托管**：

```bash
cp runtime.lite.env.example runtime.lite.env
docker compose -f compose.lite.yml up -d
# 打开 http://127.0.0.1:6282/chat
```

**开发与验证**：

```bash
npm --prefix go/webui ci && npm --prefix go/webui run build
cd go && go test ./...
npm --prefix go/webui test && npm --prefix go/webui run test:e2e
```

---

## 文档与许可

- 架构与贡献：[`CONTEXT.md`](./CONTEXT.md) · [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md) · [`CONTRIBUTING.md`](./CONTRIBUTING.md) · [`SECURITY.md`](./SECURITY.md)
- 许可协议：源码遵循 **Apache-2.0**（[`LICENSE`](./LICENSE)），官方品牌与角色美术遵循 [`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md)。
