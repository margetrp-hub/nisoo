# Nisoo — Architecture & Terminology Context (`CONTEXT.md`)

> 本文件是 Nisoo 仓库的架构总入口。系统边界契约见 [docs/BOUNDARIES.md](docs/BOUNDARIES.md)，全量技术债清单见 [docs/TECH-DEBT.md](docs/TECH-DEBT.md)，命名基线见 [docs/NAMING.md](docs/NAMING.md)。新增表、工具、页面、同步项或派活路径前，必须先核对上述三份文件。

## 1. 产品定位

Nisoo = **个人本地的伙伴中枢**：**伙伴长期懂你，自己能答的自己答，干活交给借来的最强 Harness，你随时能看到谁在干什么；记忆和项目归你。**

- **双模式共用大脑**：同一个伙伴分 **干活**（主人私聊、派活、看工作、诚实调用工具）与 **闲聊**（女团、家园、2.5D、群聊机器人）两种模式，规则隔离、互不污染，共用诚实底线（详见 [docs/BOUNDARIES.md](docs/BOUNDARIES.md) §3）。
- **三层数据边界**：**大脑**（记忆、伙伴人设、项目、治理回执）三端同步；**执行**（Harness、模型、路由池、MCP、节点凭据）只属本节点、永不同步；**表现（闲聊）**（2.5D、家园、贴纸、语音）独立为可选同步组（详见 [docs/BOUNDARIES.md](docs/BOUNDARIES.md) §4）。
- **一个工作模型**：主控工具 `dispatch_work` 与 HTTP `native-turn` 共用统一 `dispatchWork()`，统一落台账、统一走 `execution_receipts` 审批（详见 [docs/BOUNDARIES.md](docs/BOUNDARIES.md) §5）。

## 2. 三大用户名词（目标术语）

| 标准名词 | 唯一职责 | 归并的旧词（仅内部或过渡页面残留，待按 TECH-DEBT W3 收口） |
| --- | --- | --- |
| **伙伴** | 谁在帮你：本地角色（如用户导入的哈吉米）、借来的 Harness（Codex / Claude Code / Gemini CLI / ACP）、外部 Bot（Grok / Meta Muse 经 `bot2api`） | ~~硬编码阿栖~~、角色、主控、常驻、BOT、Agent、外部代理 |
| **干活 / 闲聊** | 伙伴当前的运行模式：干活不设字数上限且按权限放开工具；闲聊承载女团、家园、2.5D、群聊机器人 | 工作模式、纯闲聊模式、沉浸、串门 |
| **工作** | 派给 Harness 或 Bot 的一条并行线程，带工作卡、回执、审批，可独立打开 | 派单、委派、swarm、任务卡、临时活、房间任务 |

- 基础设施名词（`项目`、`记忆`、`看板`、`设置`）沿用；页面标题与导航统一使用单个名词，不再造“X 与 Y”复合标题。
- 过渡说明：当前部分前端入口仍在拆分态（如左暗轨 `角色` / `BOT 与 Agent`），统一由 [docs/TECH-DEBT.md](docs/TECH-DEBT.md) 中的 `W3` 跟踪收口，禁止继续新增概念。

## 3. 全端唯一入口约束（禁止重复入口）

- **单界面工作台**：历史多壳 `/control` 后台已永久退役删除，禁止复活（由 `TestSingleSurfaceWorkspaceArchitectureGuard` 守卫）。
- **整页设置**：4 组单名词分组（`应用` / `模型` / `集成` / `数据`），不回退到窄浮层或二级嵌套子 Tab；`通知渠道`（QQ / 飞书 / Telegram / Discord）默认仅作通知推送与私信触达，**群聊机器人仅作为其下的可选模式**（默认关闭）。
- **右侧看板**：统一承接审批待确认、提醒、进行中工作与回执（待按 `E7` 接通统一工作项源）。
- **文件大脑与三环进化**：`<workspace>/brain/` 确定性裸 `[[wikilink]]` 索引 + `/reflect` `/meditate` `/ruminate`，由 `设置 → 模型 → 护栏` 承接，不用 LLM 维护索引。

## 4. 代码库与运行时边界

| 目录 / 模块 | 角色 | 状态与约束 |
| --- | --- | --- |
| `desktop-tauri/` | **唯一桌面壳**（Rust + Tauri 2 + Win32 Chrome / Job Object / `nisoo-assets://` / 透明桌宠窗） | 唯一桌面壳；原 Wails `desktop/` 已永久退役删除；构建入口 `scripts/build-desktop-tauri.ps1` |
| `go/` | 纯 Go 核心引擎（`module nisoo-core`；HTTP + SQLite + SSE + `bot2api` + 三端大脑同步 + Checkpoints + 护栏） | 唯一后端真源；已统一 `X-Nisoo-Admin-Token` / `nisoo_admin_session` / `NISOO_DESKTOP_READY:`（兼容旧头读取） |
| `go/webui/` | React 19 前端（OHLao Craft UI `@ai-design-system/*`，统一 `Nisoo*` 组件与 `nisoo-*` / `--nisoo-*`） | 消费端零滑块 2.5D；3D 暂冻结于 `NISOO_FEATURES.experimental3DStage = false` |
| `runner/` / `bridge/` | 本机 CLI / ACP 执行器与可选 MCP 开发桥 | 与 `go/` 共享执行边界，收敛至统一 worktree 与版本范围检测（`E3`、`E10`） |
| `mobile/` | Android 壳（Capacitor + 内嵌纯 Go ARM64 内核） | 复用 `go/webui/dist` |

## 5. 版本、守卫与验证红线

- **版本号格式**：CalVer `YYYY.MMDD.N`（由根目录 `VERSION` 单真源控制，经 `TestVersionSingleSourceOfTruth` 校验）。
- **边界守卫**：同步层棘轮、脚本版本变量、边界文档一致性由 [`go/boundary_guard_test.go`](go/boundary_guard_test.go) 强制执行。
- **验证红线**：Playwright 与自动化测试一律使用独立临时 `--data-dir`，禁止触碰本机真实 `%LOCALAPPDATA%\Nisoo\` 数据。
