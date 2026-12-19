# Nisoo Naming & Terminology Single Source of Truth

> Effective baseline: `2026-12-17` · Version source: [`VERSION`](../VERSION)

## 1. Canonical Brand & Product Names

| Concept | Canonical Form | Notes |
| :--- | :--- | :--- |
| Product / Platform | **Nisoo** | Never write `NISOO` or `nisoo` in user-facing UI copy (code identifiers excluded). |
| Default Companion | **阿栖** (`aqi`) | 阿栖 is the default companion character, not the platform name. |
| Full Brand Signature | **Nisoo · 阿栖** | Use spaces on both sides of `·`. Avoid redundant forms like `Nisoo · 阿栖 (阿栖)`. |
| Brand Mark | **Warm-Window House (`oo`)** | Neutral charcoal / warm-paper palette (no indigo/purple gradient). Generated from a single SVG source across Web, Desktop `.ico`/tray, and Android icons. |
| Desktop Client | **Nisoo 桌面端** (`nisoo-desktop.exe`) | Replaces `ErDai Desktop`. |
| Mobile Client | **Nisoo 安卓端** (`nisoo-android`) | Capacitor shell sharing the exact same `go/webui/dist` bundle. |
| Management Console | **Nisoo 控制台** | Replaces mixed labels (`阿栖控制中心` / `管理后台` / `高级工作台`). |
| Companion Surface | **Nisoo 伴侣** | Page title: `Nisoo · 阿栖`. Replaces `阿栖主舱` / `伴侣工作台`. |
| Companion Diary vs Console Memory | **日记**（伴侣端） / **记忆**（控制台） | Keep warm naming (`日记`) in companion UI and structured naming (`记忆`) in console management. |
| Data Location Modes | **本机 / 云端** | No third "本机 + 云端" hybrid sync mode; desktop connecting to cloud is simply **云端模式**. Remove user-facing `PRO` / `LITE` badges. |
| Workshop | **Nisoo 工坊** | Character editing remains **角色工坊**. |

## 2. Deployment & Client Matrix

1. **本机桌面端** (`desktop_standalone`): Local embedded Go core + local SQLite.
2. **云端桌面端** (`remote` desktop shell): Single source of truth on cloud core; desktop provides tray/hotkeys/workbench UI.
3. **云端安卓端** (Capacitor APK): Connects to cloud core; companion-first UI with heavy workbench collapsed by default.
4. **自托管浏览器** (`server_standalone` with `ERDAI_HEADLESS_CLOUD=0`): Default open-source Docker entry; production personal/managed clouds may enable `ERDAI_HEADLESS_CLOUD=1` to serve only native clients.

## 3. Compatibility Boundaries (Machine Identifiers)

Legacy machine identifiers (`ERDAI_*` env vars, `X-Erdai-Admin-Token`, `erdai_admin_session`, `erdai-agent-core.sqlite3`, `erdai-pro-sync-v1`, `erdai` OpenAI model alias) remain supported through explicit compatibility layers until the v2 migration window. Never run blind global search-and-replace across user data or historical archives.

## 4. Local Workspace & Documentation Baseline

| Scope | Canonical Path / Filename | Legacy Alias (Retired) |
| :--- | :--- | :--- |
| Main source repository | `lab/repos/nisoo/` | `lab/repos/doubao-agent-core/` |
| Active Wiki project folder | `projects/active/nisoo/` | `projects/active/erdai-agent/` |
| Project overview & plans | `Nisoo-项目全景照.md`, `Nisoo-品牌统一与体验优化方案-2026-12-15.md`, `Nisoo-角色工坊与LoRA三层解耦架构.md`, `Nisoo-闭源商业化与AI写作吸收蓝图.md` | `erdai-agent-*.md`, `erdai-角色工坊*.md` |
| Private training foundry | `lab/ops/nisoo-persona-foundry/` | `lab/ops/erdai-persona-foundry/` |
| Console IA source of truth | `go/webui/src/lib/consoleNav.ts` (5 groups, 10 pages, 36 tabs) | 6×13 / 5×11 legacy docs |
