# Nisoo

<p align="center">
  <a href="./README.md">简体中文</a> · <strong>English</strong> · <a href="./CONTEXT.md">Architecture Context</a> · <a href="./SYSTEM_GUIDE.md">System Guide</a> · <a href="./CHANGELOG.md">Changelog</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Code License: Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/official%20content-CC%20BY--NC--SA%204.0-f59e0b" alt="Official Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v2027.102.1-0ea5e9" alt="Release v2027.102.1" /></a>
  <img src="https://img.shields.io/badge/Desktop-Rust%20%2B%20Tauri%202-f97316" alt="Rust Tauri 2 Desktop" />
  <img src="https://img.shields.io/badge/Core-Pure%20Go%20%C2%B7%200%20CGO-00add8" alt="Core Pure Go 0 CGO" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20%C2%B7%20Schema%20v91-336791" alt="SQLite WAL Schema v91" />
</p>

**Nisoo is a local-first personal AI workspace — combining governed coding agents with optional companion roles.**

Start on Day 1 as a **local AI coding & work hub**: drive your existing CLI/ACP agents (Codex, Claude Code, Gemini CLI, OpenCode, Cursor, or custom ACP 1 adapters) from one desktop window with isolated `git worktree` runs, interactive approval cards, a Work Factory Kanban board, durable side-chats/goals, and automatic daily SQLite WAL (`Schema v91`) backups — powered by a pure-Go (`0 CGO`) core, a **Rust + Tauri 2** desktop shell, and one shared React 19 UI (**OHLao Craft UI v27.101.1**). When you want a conversational companion, switch to **Chitchat** mode to enable optional 2.5D roles, voice, Homestead, or chat-channel connectors — sharing memory cleanly without polluting work prompts.

> **Dual-License Separation**: All software source code is licensed under **Apache-2.0** ([`LICENSE`](./LICENSE)) — free to self-host, modify, and use commercially with your own roles and bots. Official brand marks and official character assets are governed separately under [`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md).

---

## Preview (`v2027.102.1`)

<p align="center">
  <img src="./docs/screenshots/nisoo-workspace-dark.png" alt="Nisoo Main Workspace (Dark Frost-Gold)" width="100%" />
</p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-workspace-light.png" alt="Nisoo Warm Paper Light Theme" />
      <br />
      <sub><b>Warm Paper Light Theme</b><br />Unified Light/Dark tokens, persistent side-chats, draft recovery & interrupted stream resume</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-work-factory.png" alt="Work Factory Kanban and Overview" />
      <br />
      <sub><b>Work Factory Kanban & Overview</b><br />Track queued, active, proving, pending-approval, and completed work in one view</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-partners-governance.png" alt="Role, Agent, and BOT Governance" />
      <br />
      <sub><b>Role / Agent / BOT Governance</b><br />Per-entity memory scope, execution permission tier, and routing isolation</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-settings-storage.png" alt="Full-Page Settings, Rolling Backups, and Secondary Confirmation" />
      <br />
      <sub><b>Rolling Backups, Diagnostics & Safeguards</b><br />Daily SQLite `VACUUM INTO` snapshots, safe lock-free restore, and `UiPopconfirm` guards</sub>
    </td>
  </tr>
</table>

---

## Day-1 Core vs Optional Modules

### Core Workspace (Default — `work` Mode)
- **Governed Multi-Agent Execution (ACP 1 & MCP)**: Stream live output from Codex, Claude Code, Gemini CLI, Antigravity, WorkBuddy, OpenCode, Cursor, or custom ACP 1 stdio adapters with per-turn Checkpoints/Rewind, isolated `git worktree` writes, execution-time Git push lock, and structured Approval / Diff / Command receipts.
- **Work Factory & Durable Local State**: 5-column Kanban + Overview map, SQLite-backed goals (`workspace_goals`), durable side-chat branches (`companion_side_chats`), LRU draft recovery, partial-stream resume, and automated daily rolling SQLite `VACUUM INTO` backups (retaining 5 snapshots) with pre-restore safety snapshots.
- **Three-Layer Sync Boundary**: Optional incremental brain sync across desktop, cloud, and mobile while keeping all 16 physical execution-layer tables and node-local secrets strictly out of sync (ratcheted by `go/boundary_guard_test.go`).
- **Native Rust + Tauri 2 Desktop Shell**: Customizable global hotkeys (`Alt+Space`, `Alt+Shift+S`), 7-day rotating shell logs, zero-secret diagnostic bundle export, OS keyring token storage (`Win DPAPI` / `macOS Keychain`), and Win32 DWM/Snap Layouts.

### Optional Modules (Opt-In — `chitchat` & Channels)
- **Companion Roles, 2.5D Presence & Voice**: Bring or create local roles (`Nisoo Pack v1` / SillyTavern CCv3 compatible), zero-slider 2.5D puppet packs, Edge Neural / Fish Audio / Gemini / OpenAI TTS, and optional Homestead spaces — strictly isolated from `work` mode.
- **Chat Channel Connectors**: Optional QQ, OneBot v11, Discord, Feishu, Telegram, and WebChat bridges.

---

## Platform & Release Matrix

> **Build Transparency**: Only the **Go Core runtime** (`go/`) is pure Go (`CGO_ENABLED=0`). The **desktop shell** (`desktop-tauri/`) is built with **Rust + Tauri 2** using native OS window/hotkey/keyring APIs.

| Platform | Runtime & Shell | Current Release Availability | Notes |
| --- | --- | --- | --- |
| **Windows x64** | Rust Tauri 2 + Pure-Go Core sidecar | **Portable `.zip` + `SHA256SUMS` on GitHub Releases** | Binaries are currently unsigned (may trigger Windows SmartScreen; verify SHA-256) |
| **Docker (Linux)** | Pure-Go (`0 CGO`) single container | **`compose.lite.yml` / `compose.companion.yml`** | Production hardened `read_only` + `cap_drop: ALL` compose included |
| **Android** | Capacitor + shared WebUI (+ optional ARM64 pure-Go core) | **Source build / standalone APK releases** | See [`mobile/README.md`](./mobile/README.md) |
| **macOS / Linux Desktop** | Rust Tauri 2 + Pure-Go Core sidecar | **Source build & CI-checked (signed installers planned)** | macOS includes native Overlay titlebar, App Menu, and Keychain integration |

---

## Quick Start

### 1. Desktop (Windows Portable or Source Build)

Download the latest Windows portable archive from [Releases](https://github.com/ohlao/nisoo/releases) and launch `nisoo-desktop.exe`, or build from source:

```powershell
npm --prefix go/webui ci
powershell -ExecutionPolicy Bypass -File scripts/build-desktop-tauri.ps1
```

### 2. Docker (Self-Hosted / 24h Cloud Core)

```bash
cp runtime.lite.env.example runtime.lite.env
docker compose -f compose.lite.yml up -d
# Open http://127.0.0.1:6282/chat (initial admin token in data/lite-secrets.env)
```

### 3. Single Pure-Go Core Binary

```bash
cd go/webui && npm ci && npm run build
cd .. && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o nisoo-runtime .
./nisoo-runtime --lite --data-dir ./data
```

---

## Verification & Contributing

```bash
cd go && go test ./...
npm --prefix go/webui run typecheck && npm --prefix go/webui test && npm --prefix go/webui run build
npm --prefix go/webui run test:e2e
cd desktop-tauri/src-tauri && cargo fmt --check && cargo clippy --all-targets -- -D warnings && cargo test
```

- Read [`CONTRIBUTING.md`](./CONTRIBUTING.md) and [`CONTEXT.md`](./CONTEXT.md) for architecture boundaries, doc-sync guards, and the zero-regression CSS ratchet.
- Report security issues privately per [`SECURITY.md`](./SECURITY.md).
