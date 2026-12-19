# Changelog

All notable changes to **Nisoo** are documented here. See [`CURRENT_RELEASE.md`](./CURRENT_RELEASE.md) for machine-readable release manifests.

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
