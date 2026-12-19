# Nisoo

<p align="center">
  <a href="./README.md">简体中文</a> · <strong>English</strong> · <a href="./SYSTEM_GUIDE.md">System Guide</a> · <a href="./CHANGELOG.md">Changelog</a> · <a href="./docs/WORKSHOP.md">Workshop Spec</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Code License: Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/official%20content-CC%20BY--NC--SA%204.0-f59e0b" alt="Official Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v1.4.0-0ea5e9" alt="Release v1.4.0" /></a>
  <img src="https://img.shields.io/badge/Go-Pure%20Go%20%C2%B7%200%20CGO-00add8" alt="Pure Go 0 CGO" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20%C2%B7%20Schema%20v89-336791" alt="SQLite WAL Schema v89" />
</p>

**Nisoo** is an **open-source, local-first personal AI workspace and multi-character companion platform** powered by a single pure-Go (`0 CGO`) runtime, SQLite WAL storage, and one shared React 19 UI across **Windows Desktop (Wails v2)**, **macOS**, **Android (Capacitor)**, and **Docker**.

Use **Codex, DSH, Antigravity, WorkBuddy, Claude Code, Gemini CLI**, or any custom **ACP 1 / MCP** assistant inside one workspace while keeping your project rules, procedures, knowledge, and receipts in local storage — or live alongside custom AI companions with persistent memory, voice, 3D homesteads, and IM connectors (Discord / Telegram / Feishu / QQ).

> **Dual-License Separation**: All software source code is licensed under **Apache-2.0** ([`LICENSE`](./LICENSE)) — free to self-host, modify, and use commercially with your own characters. Official brand marks (`Nisoo`, `Nisoo · 阿栖`, Warm-Window House `oo`) and official character assets are governed separately under [`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md).

---

## Highlights (`v1.4.0`)

- **One Workspace, Multiple Native Assistants (ACP 1 & MCP)**: Stream live output (`Accept: text/event-stream`) from Codex, DSH, Antigravity (`agy acp`), WorkBuddy (`buddy --acp`), Claude (`--acp`), Gemini (`--experimental-acp`), or declarative custom ACP 1 stdio adapters. Approve or reject tool permissions interactively in chat with dual-track evidence cards (Approval / Diff / Redacted Command Receipt) that persona styles can never rewrite.
- **Scoped Cross-Session Project Sharing (`/mcp`)**: Grant external MCP clients `readonly` or `candidate_write` access per project, revoke immediately at any time, and inspect single-memory lineage with revocation tombstones.
- **Agent Swarm P1**: Automatic execution planner with single-executor collapse when parallelism adds no value, bounded concurrent subtasks (`<= 2`), shared budget reservation, permission revocation with explicit missing-source partial drafts, single-submitter lease (`200`/`409`), and handoff cycle blocking.
- **Custom Personas, Zero-Key Voice & 3D Homestead**: Portable `Nisoo Pack v1` packages (zero secrets, CCv3 compatible, atomic import & snapshot rollback), zero-key Microsoft Edge Neural TTS alongside Fish Audio / Gemini / Grok / OpenAI TTS, and two PBR 3D room styles (Warm Oak Study & Modern Loft) with 14 placeable furniture items.
- **Safe, Local-First Operations**: Windows per-user MSI installer (`Nisoo-1.4.0-win-x64.msi`), desktop `Safe Mode` recovery UI (`Shift` on launch), Windows DPAPI remote token encryption, hardened Android Release WebView policy (`mobile/verify-release.py`), and `read_only` / `cap_drop: ALL` production Docker Compose.

---

## Quick Start

### 1. Windows Desktop

Download `Nisoo-1.4.0-win-x64.msi` or portable `nisoo-desktop.exe` from [Releases](../../releases), or build locally:

```powershell
npm --prefix go/webui ci
powershell -ExecutionPolicy Bypass -File scripts/build-desktop.ps1 -Installer
```

### 2. Docker (Self-Hosted / 24h Cloud Core)

```bash
cp runtime.lite.env.example runtime.lite.env
docker compose -f compose.lite.yml up -d
# Open http://127.0.0.1:6282/chat (initial secret generated in data/lite-secrets.env)
```

### 3. Single Pure-Go Binary

```bash
cd go/webui && npm ci && npm run build
cd .. && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o nisoo-agent .
./nisoo-agent --lite --data-dir ./data
```

---

## Contributing & Security

- Read [`CONTRIBUTING.md`](./CONTRIBUTING.md) for Go/WebUI checks and the zero-regression CSS ratchet.
- Report vulnerabilities privately per [`SECURITY.md`](./SECURITY.md).
