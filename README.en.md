# Nisoo

<p align="center">
  <a href="./README.md">简体中文</a> · <strong>English</strong> · <a href="./CONTEXT.md">Architecture</a> · <a href="./CHANGELOG.md">Changelog</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/content-CC%20BY--NC--SA%204.0-f59e0b" alt="Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v2027.102.1-0ea5e9" alt="Release v2027.102.1" /></a>
  <img src="https://img.shields.io/badge/Desktop-Rust%20%C2%B7%20Tauri%202-ea580c" alt="Rust Tauri 2" />
  <img src="https://img.shields.io/badge/Core-Go%20%C2%B7%200%20CGO-00add8" alt="Pure Go Core" />
  <img src="https://img.shields.io/badge/SQLite-Schema%20v91-336791" alt="SQLite Schema v91" />
  <img src="https://img.shields.io/badge/UI-Craft%20UI%20v27.101.1-6366f1" alt="Craft UI v27.101.1" />
</p>

**A local-first personal AI workspace — governed coding agents with optional companion roles.**

Use it from Day 1 as a local AI & coding workspace: drive Codex, Claude Code, Gemini CLI, and other local agents from one desktop window with a task board, approvals, and local-first memory. Switch to **Chitchat** whenever you want optional 2.5D companions, voice, Homestead, or chat channels.

---

## Preview

<p align="center">
  <img src="./docs/screenshots/nisoo-workspace-dark.png" alt="Nisoo Dark Workspace" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-workspace-light.png" alt="Light Workspace" />
      <br /><sub><b>Light Workspace</b></sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-work-factory.png" alt="Task Board & Approvals" />
      <br /><sub><b>Task Board & Approvals</b></sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-partners-governance.png" alt="Partners & Permissions" />
      <br /><sub><b>Partners & Permissions</b></sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-settings-storage.png" alt="Settings & Local Backups" />
      <br /><sub><b>Settings & Local Backups</b></sub>
    </td>
  </tr>
</table>

---

## Features

### Work (Default)
- **Multi-Agent Control**: Run Codex, Claude Code, Gemini CLI, OpenCode, or Cursor in isolated git worktrees with approval gates for high-risk actions.
- **Board & Memory**: Track tasks, goals, side chats, and long-term memory locally without vendor lock-in.
- **Local-First Storage**: Local SQLite database with automatic daily backups, one-click restore, and optional cross-device sync.
- **Native Desktop**: Rust + Tauri 2 shell with tray, customizable global hotkeys (`Alt+Space`, `Alt+Shift+S`), and zero-secret diagnostics export.

### Chitchat & Channels (Optional)
- **Roles & Voice**: Local 2.5D companions, voice, and Homestead — isolated from work mode.
- **Channels**: Optional QQ, OneBot, Discord, Feishu, Telegram, and WebChat connectors.

---

## Platforms

| Platform | Stack | Status |
| --- | --- | --- |
| **Windows x64** | Rust (Tauri 2) + Go Core (`0 CGO`) | Portable `.zip` + `SHA256SUMS` on [Releases](https://github.com/ohlao/nisoo/releases) (unsigned) |
| **Docker** | Single Go container (`0 CGO`) | Self-host with `compose.lite.yml` / `compose.companion.yml` |
| **Android** | Capacitor + shared UI | Source build ([`mobile/README.md`](./mobile/README.md)) |
| **macOS / Linux** | Rust (Tauri 2) + Go Core | Source build (installers planned) |

---

## Quick Start

**Windows Desktop**: Download the portable `.zip` from [Releases](https://github.com/ohlao/nisoo/releases), run `nisoo-desktop.exe`, and paste any API key or connect local CLI agents. (Unsigned binary: verify `SHA256SUMS` if Windows SmartScreen prompts.)

**Docker**:

```bash
cp runtime.lite.env.example runtime.lite.env
docker compose -f compose.lite.yml up -d
# Open http://127.0.0.1:6282/chat
```

**Build & Test**:

```bash
npm --prefix go/webui ci && npm --prefix go/webui run build
cd go && go test ./...
npm --prefix go/webui test && npm --prefix go/webui run test:e2e
```

---

## Docs & License

- Docs: [`CONTEXT.md`](./CONTEXT.md) · [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md) · [`CONTRIBUTING.md`](./CONTRIBUTING.md) · [`SECURITY.md`](./SECURITY.md)
- License: Source code is **Apache-2.0** ([`LICENSE`](./LICENSE)); official brand & character assets are under [`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md).
