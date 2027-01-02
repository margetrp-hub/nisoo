# Changelog

All notable changes to **Nisoo** are documented here. See [`CURRENT_RELEASE.md`](./CURRENT_RELEASE.md) for machine-readable release manifests.

## [2027.102.1] - 2027-01-02

### Added & Changed
- **Public Repository Sync & Positioning Focus**: Synced `ohlao/nisoo` directly to the Rust + Tauri 2 / Craft UI `v27.101.1` mainline; switched all default GHCR image, updater repository, and doc URLs from legacy `margetrp-hub/nisoo` to `ohlao/nisoo`; focused `README.md` / `README.en.md` on the core local-first AI workspace with optional companion/channel modules and honest platform availability matrix; replaced legacy E2E-fixture screenshots with clean `v2027.102.1` Dark/Light demos.
- **Anti-Drift Doc Guardrails & Core E2E Suite**: Extended `go/version_and_license_guard_test.go` to lock README Schema/Release/Craft-UI badges, zero legacy `margetrp-hub/` defaults, and live screenshot references; promoted interactive Playwright verification into `scripts/e2e-webui-core.mjs` (`npm --prefix go/webui run test:e2e`) and CI.

## [2027.101.1] - 2027-01-01

### Added & Fixed
- **Craft UI `v27.101.1` Upgrade & Guardrail Hygiene (`go/webui/`)**: Upgraded `@ai-design-system/*` 5 packages to `v27.101.1` (toast portal z-order lift, flush `ios`/`glass` drawer edges, aligned mixed-metric `UiStepper`), replaced undefined `--ui-warn` tokens in `workbench-shell.css` with canonical `--ui-warning`, removed button hover scale shift in `nisoo-unified-v2.css`, and passed `ui audit --downstream` (0 issues) + `48/48` WebUI contract tests.
- **Durable Persistence, Desktop Polish & UX Overhaul**: Bundled durable goals/sidechats/notifications/rolling backups, shell logs & custom hotkeys, stream resume, runtime `--ui-*` star-map Canvas rendering, right-side detail drawers, and `UiPopconfirm` destructive guards.

## [2026.1231.1] - 2026-12-31

### Added
- **Work Factory Kanban & Overview Map UI (`NisooWorkFactoryBoard.tsx`, `NisooUnifiedSidebar.tsx`)**: Shipped compact status-grouped sidebar (`等待你 / 正在干活 / 今天 / 昨天 / 已完成`) with live partner avatar strip and centered empty-state composer; upgraded Goals view with 5-column Kanban (`待排 / 进行中 / 验收中 / 等你拍板 [Approve All] / 已完成`), quiet-worker (`>=6m`) alerts, Overview Map (`You → Partners → Projects`), and multi-account subscription usage strip.
- **ACP + Codync + OpenFactory Execution Layer (`runner/codync.go`, `go/factory_spec.go`, `go/partner_team_tool.go`, `go/dispatch_work.go`)**: Added built-in `opencode`, `cursor`, `grok` ACP 1 adapters and `codync-host` CLI bridge (`codync:<bot>`); added execution-time Git push lock (`LockGitPushEnv`), automatic isolated `git worktree` runs for write-mode work, second-agent cross-review (`proving` → merge `approval_card`), `GET /api/v1/projects/{id}/factory` 9-row audit, `GET /api/v1/subscriptions/usage` non-secret usage reader, and bounded `ask_partner` peer collaboration tool.
- **First-Class `TurnMode` & Unified `dispatch_work` (`go/turn_mode.go`, `go/dispatch_work.go`)**: Separated `work` vs `chitchat` compilation cleanly with shared honesty floor, interactive mid-turn `approval_card` pause/resume, unified `/api/v1/work-items` board API, and Craft UI `<UiTabs>` / paged drawer polish across companion surfaces.

### Fixed
- **Clean-Slate Zero-Legacy-Idol Boot & Sync Boundary**: Gated all legacy idol auto-seeds and warm-boot `seedIdolPersonaTuningAll` behind `NISOO_SEED_LEGACY_IDOLS=1` (default off) guarded by `TestCleanFreshDatabaseSeedsZeroLegacyIdols`; removed all 16 execution-layer tables from cross-device brain sync; retired 0-caller `partner_chats*`/`partner_rooms*`, `swarm_invoke`, dead UI modules, and all Wails v2 frontend branches.
- **Desktop Maximize, Composer Overlap & Codex Shim**: Fixed Windows Tauri 2 maximize button click handling (`win32_chrome.rs`), floating composer overlap (`--nisoo-island-h`), partner form grid alignment, and Windows Codex npm `.cmd` shim unwrapping (`>=0.1.0`).

## [2026.1230.1] - 2026-12-30

### Added
- **Seamless Three-Node Shared Brain Sync (`go/brain_sync.go`)**: Schema-driven row-level incremental sync across 66 user-visible brain tables (roles, sessions/messages, memories, providers, routing pools, `bot2api`, BOT/Agent governance, projects, knowledge, homestead, appearance, settings) with AES-256-GCM encrypted credential vault merging, on-demand peer media lazy hydration with local disk caching, strict node-local channel/secret isolation (`channel_runtime`, `qq_official`, `mobile_relay_config`, admin/peer tokens), and the `BrainSyncPanel` under `Settings → 跨端`.
- **Android Standalone Pure-Go Core Support**: Added pure-Go DNS fallback (`go/android_dns.go`), `--android` node mode, `NisooLocalCorePlugin.java` / `MainActivity.java` Capacitor auto-boot plugin, loopback-only cleartext policy (`network-policy.mjs` / `verify-release.py`), and `linux/arm64` cross-compilation in `scripts/build-android.ps1` and `.github/workflows/android-apk.yml`.
- **First-Class `bot2api` 8-Platform Gateway (`go/bot2api_gateway.go`)**: Added native gateway configuration and one-click partner onboarding (Meta Muse, Grok Bot, Hark, Cue, Dot, Xiaodou, Hermes, Gemini) plus private/Tailscale HTTP provider base allowlisting.

### Fixed
- **2.5D WebGL2 Crispness & Wails Same-Origin Proxy**: Upgraded 2.5D puppet WebGL2 rendering to 2× SSAA trilinear mipmaps with premultiplied alpha and removed `scale(1.55)` blur on `puppet` mode; fixed Wails `ReverseProxy` `X-Forwarded-Host` CSRF handling, styled native `<select>` controls, and removed remaining legacy `阿栖` UI strings.

## [2026.1229.1] - 2026-12-29

### Added
- **Personal Local BOT Governance Hub (`Schema v90`)**: Cleanly separated **Roles** (local 2.5D companions with Homestead residency and primary eligibility), **Agents** (own subscription CLI harnesses such as Codex / Claude / Gemini with parallel threads), and **BOTs** (external native bots such as Grok / Meta Muse), with per-partner `memoryScope`, `permissionLevel`, and `preferredEngine` governance controls.
- **Parallel Multi-Thread Dispatch, Inter-Session Handoff & Ephemeral Tasks**: Added `@` category badges in the unified composer, dual-view session threads (Sidebar project tree + Partner detail threads), cross-session deliverable transfer (`POST /api/v1/companion/sessions/{id}/handoff`), throwaway ephemeral tasks (`临时活`), and one-click promotion to full projects (`POST /api/v1/companion/sessions/{id}/promote-project`).
- **Rust + Tauri 2 Modular Desktop Shell (`desktop-tauri/`)**: Refactored the Tauri 2 desktop shell into 9 focused Rust modules (`main`, `config`, `sidecar`, `window`, `win32_chrome`, `foreground`, `media`, `remote`, `assets_protocol`) with Win32 DWM/Snap Layouts, Job Object child-process cleanup, zero-copy `nisoo-assets://` asset streaming, and build-time `NISOO_TAURI_UPDATER_PUBKEY` gating.
- **Pre-Tuned 2.5D Registry & Per-Turn Checkpoints**: Shipped data-driven `public/puppets/registry.json` zero-slider 2.5D presence selection (parking 3D stage behind `experimental3DStage: false`), PR #5 `ChatPresenceDock` + `turnDots` rail, inline generative UI widgets, Nisoo Toolbox guardrails/rule distillation, and single-turn Checkpoints with chat-only / chat+files Rewind.
- **Full-Page Codex-Style Settings & Magpie Semantic Routing Pools**: Rebuilt Settings into 17 single-noun grouped pages (`应用` / `模型` / `集成` / `数据`), unified semantic routing pools (`主力` / `重活` / `轻量`) with automatic failover strategies, and centered the 48px dark rail with `角色`, `BOT 与 Agent`, and pinned live seats.

### Changed
- **CalVer Baseline & Hardcoded Persona Retirement**: Unified versioning to `YYYY.MMDD.N` (`2026.1229.1`) across `VERSION`, Go, WebUI, Mobile, Wails, and Tauri 2; retired hardcoded legacy `阿栖 / aqi` defaults in favor of user-chosen or imported local roles.
- **Full-Repo Quality & Modularity Sweep**: Eliminated all `golangci-lint` issues across `go/`, `runner/`, `bridge/`, and `desktop/` with a canonical `go/.golangci.yml`, tokenized CSS to pass `css-ratchet.mjs` cleanly (`directColors -43`, `important -3`, `backdrop 0`), split `nisoo-unified-v2.css` into 3 cohesive style modules, eliminated Vite chunk warnings, and updated `.github/workflows/verify.yml` to run all WebUI contracts, Go linters, and Rust Tauri checks.

## [1.4.0] - 2026-12-19

### Added
- **Streaming Native ACP Assistants & Live Mid-Turn Approvals**: Upgraded `runner/acp_generic.go` (`AskACPStream`) and `POST /api/v1/chat/native-turn` (`Accept: text/event-stream`) with live token deltas, structured `diff_card` receipts, and mid-turn interactive `approval_card` resolution wired into Core's single-authority `/api/v1/approvals/decide` queue.
- **Expanded Multi-ACP Candidate Matrix & Custom Manifests**: Added `antigravity (agy acp)`, `workbuddy (buddy --acp)`, `claude (--acp)`, `gemini (--experimental-acp)`, custom declarative ACP 1 stdio manifests (`POST /api/v1/adapters/manifests`, Schema `v89`), and A34 `409 resume_unsupported` draft preservation.
- **Agent Swarm P1 (`F12 / A25–A27`)**: Added automatic execution mode planner with single-executor collapse, bounded parallel subtasks (`<= 2`), shared budget reservation & revocation partial drafts (`【缺项标记】`), single-submitter lease (`200`/`409`), handoff cycle detection, and late-receipt quarantine.
- **2nd 3D Homestead Room (`明亮现代公寓`)**: Generated PBR `room-modern-loft.glb` via headless Blender with dynamic shell switching (`bg_modern_loft` / `bg_cyber_penthouse` vs cozy wood rooms).
- **Official Windows MSI Installer & Multi-Platform CI**: Added `scripts/installer.wxs` (`Nisoo-1.4.0-win-x64.msi`), embedded Warm-Window `oo` icon across all Windows desktop executables, macOS `Nisoo.app` bundle packaging, multi-arch GHCR Docker release publishing, and optional Release keystore signing for Android APK.
- **Open-Source Community Baseline**: Added bilingual `README.md` / `README.en.md`, fresh `v1.4.0` screenshots, `CONTRIBUTING.md`, `SECURITY.md`, GitHub issue/PR templates, and `scripts/prepare-public-repo.py`.
- **10,000-Row FTS5 Latency Gate & `go/internal/textguard`**: Extracted command receipt redaction & bounded 1/3-head + 2/3-tail truncation into `go/internal/textguard` and added an automated 10k-row SQLite FTS5 P95 latency gate (`<= 500ms`).

### Changed
- **De-privatized Fresh-Install Baseline**: Removed private default endpoints, retired points/lottery seed plugins, and private credential templates from clean installs; expanded `阿栖 (aqi)` starter pack to 16 dialogue scenarios and added zero-key free Edge TTS voice audition in the voice modal.
- **Desktop Data Path & Brand Convergence**: New installs default to `%LOCALAPPDATA%\Nisoo` (macOS `Application Support/Nisoo`, Linux `~/.local/share/nisoo`) and autostart key `Nisoo`, while automatically preserving compatibility with existing `%LOCALAPPDATA%\ErDai` directories; unified tray tooltips without `PRO` badges.
- **UI & CSS Modularization**: Retired 4 redundant modal dialogs (`InstanceModelsDialog`, `QuickSetupDialog`, `DesktopSettingsDialog`, `StyleStudioDialog`), removed duplicate `NisooPackDialog` from `System → Sync`, retired the visible `积分` console tab (preserving legacy `/control/points` explanation route), and split `muse-layout.css` into 4 domain CSS modules with `0` CSS ratchet delta.

## [1.3.0] - 2026-12-18

- Converged Nisoo Console IA to 5 groups, 10 pages, and Simple/Pro visibility switch with `Ctrl+K` global search.
- Added `Nisoo Pack v1` zero-secret character package export, preview, atomic import, CCv3 compatibility, and snapshot rollback.
- Delivered PRD v1.7 Core foundation (`Schema v88`): `NISOO_*` primary env vars, 4-form capability manifest, desktop Safe Mode recovery, shared workspace projects (`/mcp` grants & revocation), single-memory traceability & revocation tombstones, and Core single-authority approvals.

## [1.2.3] - 2026-12-17

- Split software license (`Apache-2.0`) from official brand & character content license (`CONTENT_LICENSE.md`).
- Unified `Nisoo · 阿栖` branding and Warm-Window House (`oo`) visual mark across Web, Desktop, and Android.
- Added SQLite pre-migration online snapshots, Windows DPAPI remote token encryption, and client/server compatibility gates.
