# Nisoo 技术债清单（TECH-DEBT）

> 基线：`b5323e2`（2026-12-31），由五路只读审计汇总，证据为 `文件:行`。共 **49** 项（P0 13 项、P1 21 项、P2 15 项；已完成 40 项：`S1–S7` / `S9` / `S10` / `W1` / `W3–W5` / `W7` / `W8` / `D1–D8` / `M1–M8` / `E1–E9`，另 `M9` / `M10` / `D10` / `E10` / `W2` / `W6` / `W9` / `S8` 阶段收敛，剩余待清项见下表）。
> 对照的目标态见 [BOUNDARIES.md](BOUNDARIES.md)；同步边界、版本标识与文档一致性已写入自动化守卫 [`go/boundary_guard_test.go`](../go/boundary_guard_test.go)。条目完成后标 ✅ 并写上提交号；禁止新增与目标态冲突的代码。
> 优先级：**P0** 挡住主线（干活闭环）或用户已遇到的问题；**P1** 结构性风险；**P2** 清理。
> 编号前缀：M=模式/运行时、D=数据/同步、E=执行/派活、W=前端、S=壳/部署/文档。

## P0

| ID | 问题 | 证据 | 方向 |
| --- | --- | --- | --- |
| M1 | 没有一等的模式字段，干活/闲聊靠关键词临时判断 | `runRecord.TurnMode`、`companion_sessions.mode`、流式请求 `mode` 字段 | ✅ 新增 `go/turn_mode.go` 一等 `TurnMode` 与单一解析器，贯穿会话/请求/运行上下文 |
| M2 | 群聊/女团规则进入主人私聊 | `prompt_compiler.go`、`role_runtime.go`、`native_prepare.go` | ✅ 拆出干活/闲聊双模板；干活模式剔除群聊说话习惯、110 字上限、社交定位与 `/角色` 样本 |
| M3 | 防破防和泄漏改写把诚实陈述当违规处理 | `tool_runtime.go`、`reply_quality.go` | ✅ 干活模式放行诚实能力/故障陈述且不改写不截断；双模式强制注入诚实底线 |
| M4 | 工具/MCP 失败对用户不可见 | `mcp_bridge.go`、`tool_runtime.go`、`tool_dispatch.go` | ✅ `discoverCoreMCPToolsDetailed` 显式返回失败，写 `run_stages` + `execution_receipts` + SSE 提示 + `<runtime_tool_status>`；工具失败带脱敏详情 |
| D1 | 16 张执行层表进入三端同步，导致云端 Docker 内网地址出现在桌面库 | `brainSyncTables` 第 2 组（`go/brain_sync.go:74-92`）；本机实测 `local-erdai-reranker-v1`（`execution_kind='llm'`）连向 `http://erdai-patch-sidecar:8092/v1` 触发 `provider API base is invalid` | ✅ 已从 `brainSyncTables` 移出全部 16 张执行表，`go/boundary_guard_test.go` 棘轮锁死为 0；本机库已备份并清理 2 条 Docker 内网连接及历史 oplog |
| D2 | `integration_settings` 用排除名单；加密金库会同步渠道和 sidecar 令牌 | 原先只排除 8 个 ID，且入站 `applyRemoteBrainOps` 未校验行过滤；金库未拦渠道与 sidecar 令牌 | ✅ 改为 `brainSyncAllowedIntegrationIDs`（8 项大脑策略白名单）并在出站/入站双向强制；金库拦截渠道/sidecar/runtime/ops 令牌 |
| D3 | `erdai-pro-sync-v1` 默认导出节点拓扑 | 默认导出/导入 `provider_connections`、`model_endpoints`、`mcp_servers`、`routing_*` | ✅ 导出/导入默认排除执行层，仅显式 `includeNodeTopology` 才带出并剔除单标签 Docker 内网 URL（`isNodeLocalDockerURL`） |
| E1 | 主控没有派活工具；派活只能在输入框 `@` | `go/dispatch_work.go`、`go/native_prepare.go`、`go/tool_dispatch.go` | ✅ 抽出统一 `dispatchWork()` 与 `dispatch_work` 工具；自动创建独立 `mode=work` 子会话、凭据出站拦截、写操作审批门，并推回执与 SSE `work_updated` 到看板 |
| E2 | “危险先批”变成静默失败 | `go/tool_dispatch.go`、`go/dispatch_work.go` | ✅ `authorizedToolDefinitionsForTurnMode` 对主人放行 `approval_required` 工具，执行时调用 `awaitInteractiveToolApproval` 生成 `approval_card` 暂停等待 `/api/v1/approvals/decide` |
| E3 | 本机 Harness 默认不可用 | `runner/probe.go`、`runner/codex_local.go`、`runner/probe_test.go` | ✅ Codex 版本改为 `>=0.1.0` 范围匹配，新增 `resolveNpmCmdShim` 安全拆解 Windows npm `.cmd` shim 直启 `node.exe`（防路径穿越、免 `cmd.exe` 注入） |
| W1 | 「回到底部」按钮压在输入框上，末条消息被悬浮输入框遮挡 | `nisoo-routing-docs.css` 覆写 `bottom`、`--nisoo-island-h` 未写入、`listBottomRef.scrollIntoView` 未滚过 `padding-bottom` | ✅ 接入 `ResizeObserver` 动态写入 `--nisoo-island-h`、改为滚容器至 `scrollHeight`、修正 sticky 双重偏移；Playwright 1440×900/720×800 实测净空 41px、按钮距输入框 34–36px |
| S1 | 桌面最大化按钮无反应 | `win32_chrome.rs` 返回 `HTMAXBUTTON` 后吞掉 `WM_NCLBUTTONDOWN` 且未捕获，阻断 DOM 点击并丢失 `WM_NCLBUTTONUP`；顶栏右侧按钮略贴边 | ✅ 移除阻断性 `HTMAXBUTTON` 子类劫持、`tauri.conf.json` 显式 `maximizable: true`、`toggle_maximise_window` 兼顾迷你/全屏态、前端补充状态反馈与防冒泡；Windows 实机验证最大化/还原与 `WM_NCHITTEST=HTCLIENT` 通过 |
| S2 | 发布脚本引用已改名的版本变量 | `scripts/build-release.sh:20`、`.github/workflows/verify.yml:129`、`.github/workflows/desktop-release.yml:114` 仍用 `erdaiRuntimeVersion` | ✅ 已修复（`c284f48`），由 `TestNoStaleErdaiRuntimeVersionInScriptsAndCI` 守卫 |

## P1

| ID | 问题 | 证据 | 方向 |
| --- | --- | --- | --- |
| M5 | LoRA 精简模板丢掉安全规则 | `compilePersonaFineTunedSystemPrompt`（`go/prompt_compiler.go`） | ✅ 强制注入安全底线与双模式共用诚实底线 |
| M6 | 工具可用性由二十多处关键词门控决定，行为不可预测 | `tool_dispatch.go`、`tool_runtime.go`、`runtime_chat.go` | ✅ 主人干活模式跳过闲聊过滤、MCP 关键词过滤与工具中文关键词白名单，只保留权限/风险/审批门 |
| M7 | 女团世界书常驻注入，包括强制自拍合规条款 | `native_prepare.go`、`openai_gateway.go` | ✅ `isChitchatOnlyWorldbookEntry` 与内心独白提示仅在闲聊模式加载 |
| M8 | 检索、记忆、OOC 指令、持久化的错误被吞掉，记忆检索失败仍记 `success:true` | `go/runtime_chat.go`、`go/web_reader.go`、`go/companion_party.go` | ✅ RAG/记忆检索错误如实脱敏记录到 `rag_recall`/`memory_recall` 阶段（失败记 `success:false` + `errors`）并推 SSE 降级提示；自动网页净读与圆桌非首轮成员失败显式落日志并推 SSE 状态提示 |
| D4 | 大脑数据未同步，形成分裂 | `go/brain_sync.go`、`go/boundary_guard_test.go`、`go/brain_sync_test.go` | ✅ 补齐 13 张大脑核心表（`execution_receipts`、`knowledge_documents`、`agent_memories`、`memory_revocations`、`conversation_*`、`member_relationship_state`、`relationship_reply_events`、`persona_dialogue_feedback`、`admin_directives`、`knowledge_candidates`、`memory_capture_queue`）归入 `Layer: "brain"`，并收紧 `TestBrainSyncLayerBoundaryRatchet`（退役的 `partner_chat_*` 不再纳入） |
| D5 | 同步实现依赖全表扫描，合并时关闭外键，冲突按字符串时间比较 | `go/brain_sync.go`、`go/brain_sync_test.go` | ✅ 接入 SQLite `AFTER INSERT/UPDATE/DELETE` 脏表触发器（`brain_dirty_tables` + `brain_sync_control`，稳态 0 表扫描）、单调 HLC 逻辑时钟（`<16d unixMs>-<4d logical>-<nodeId>`）+ 数值 UTC 时间比较，并以 `PRAGMA defer_foreign_keys = ON` 保持外键开启 + 提交前 `PRAGMA foreign_key_check` 孤儿行清理 |
| D6 | 表现层数据和大脑一起强制同步 | `go/brain_sync.go`、`go/webui/src/components/BrainSyncPanel.tsx` | ✅ 将 16 张闲聊表现层表归入 `Layer: "presentation"`，在 `brain_sync_peers` 新增 `sync_presentation`（按对端可选开关，`/changes?includePresentation=0|1` + `applyRemoteBrainOpsFiltered` 出入站双向过滤），并在 `BrainSyncPanel` 提供“同步闲聊表现层”开关与 `仅大脑`/`含表现层` 标识 |
| D7 | 同一张表存在两份不一致的建表语句 | `go/core_schema.go`、`go/provider_usage.go`、`go/companion_store.go` | ✅ 已对齐 `model_usage_events` 与 `companion_persona_voices` 全部列定义与索引 |
| E4 | 约 3.3k 行的 bot2api 伙伴聊天与房间子系统前端无人调用 | `go/partner_chats.go`、`go/partner_rooms.go`（已删）；保留 `partner_dispatch.go`、`partner_hardening.go`、`partner_ledger.go` | ✅ 已彻底删除 0 调用的 `partner_chats*.go` / `partner_rooms*.go` 与 `/api/v1/partners/chats*` 路由，保留出站扫描/脱敏硬化供 `dispatchWork()` 复用 |
| E5 | 五条审批路径并存 | `/approvals/decide`、`/decisions/answer`、`/partners/decide`、`/jobs/{id}/approve`、`/workbench/bridge-approve` | ✅ `partner_dispatch` / `durable_job` / `dev_bridge` 审批全量镜像并结算到 `execution_receipts`，可统一经 `/api/v1/approvals/decide` 带 `actionVersion` 与 `resultHash` 原子裁决（旧路由保持兼容并同步结算同一回执，由 `TestE5UnifiedApprovalConvergence` 守卫） |
| E6 | 治理规则分裂，且有缺口 | `go/governance_policy.go`、`chat_native_dispatch.go`、`native_prepare.go`、`runtime_chat.go`、`local_harness_tools.go`、`dispatch_work.go`、`runner/dsh_local.go`、`runner/acp_generic.go` | ✅ 统一服务端 `partnerGovernancePolicy` 归一三套权限词表与 `memoryScope`，覆盖聊天/工具（`project_write` 目录边界 + `project`/`isolated` 知识检索隔离）、native-turn（阻断越权大脑索引注入并向 Codex/DSH/ACP 全量透传 `AllowWorkspaceWrite`）及 `dispatchWork()`（由 `TestE6UnifiedGovernancePolicy` 守卫） |
| E7 | 看板不读工作项，会话里的线程状态只在浏览器内存 | `go/dispatch_work.go`、`NisooRightBoardPanel.tsx`、`useCompanionEvents.ts`、`AssistantChatPage.tsx` | ✅ 新增统一 `/api/v1/work-items`（合并并行工作卡与全局待确认审批/决策卡 + 服务端 `riskTier`），接入 `approval_required`/`work_updated` SSE 实时刷新与顶栏 `干活/闲聊` 切换 |
| E8 | 安全相关状态只在内存，重启即丢 | `go/runtime_security_state.go`、`go/internal/swarmguard/swarmguard.go`、`go/swarm_runtime.go`、`go/partner_dispatch.go`、`bridge/jobs.go` | ✅ 新增本机执行层 SQLite 表 `runtime_security_kv`（不进入同步）持久化 `swarmguard` 防环/配额状态与 `partnerIdempotency`（7 天/1000 条自动裁剪）；`bridge/jobs.go` 原子持久化 `jobs-state.json` 并在重启后自动回收中断任务（`TestE8SecurityStatePersistsAcrossRestart` + `TestBridgeJobsPersistAcrossRestart` 守卫） |
| W2 | `AssistantChatPage.tsx` 5952 行 | `AssistantChatPage.tsx`（5952 → ~5320 行）、`chatPageHelpers.tsx`、`ChatWorkspaceHeader.tsx`、`CommandPaletteDialog.tsx`、`useChatDesktopAndShortcuts.ts` | 🟡 已拆出标题栏、命令/快捷键弹窗、命令辅助与全局快捷键/桌面桥接 Hooks；后续按发送流式编排与斜杠命令继续减薄 |
| W3 | 概念和命名膨胀：顶层导航与标题出现“X 与 Y”式复合词 | `NisooDarkRail.tsx`、`PartnersHubView.tsx`、`NisooGoalsView.tsx`、`NisooRightBoardPanel.tsx`、`AssistantChatPage.tsx` | ✅ 顶层导航轨、页头、看板与命令面板收敛为单个名词（`对话 / 项目 / 伙伴 / 代理 / 目标`），并写入 `v15-companion-contracts.test.mjs` 负向守卫 |
| W4 | CSS 37 个文件 2.2 万行，同一选择器多处定义 | `styles/app-layers.css`、`styles/workspace-layers.css`、`nisoo-layout.css`、`nisoo-shell.css`、`nisoo-composer-chat.css`、`tests/css-layers-architecture.test.mjs` | ✅ 建立扁平 8 层 CSS `@layer` 清单（`nisoo-base` → `nisoo-theme` → `craft-ui` → `nisoo-legacy` → `nisoo-shell` → `nisoo-components` → `nisoo-workspace` → `nisoo-overrides`），剥离嵌套 `@import` 与退役 `.nisoo-icon-rail` 死样式并消除 9 处冗余 `!important`，经 `css-layers-architecture.test.mjs` 与 `css-ratchet.mjs` 守卫 |
| W5 | Wails 已退役，前端仍留着分支 | `desktopBridge.ts`、`styles.css`、`admin-console-bootstrap.css`、`components/pet-mode.css` | ✅ 已彻底移除 `getWailsApp`/`WailsAppBinding`/`window.runtime?.EventsOn` 与全部 `--wails-draggable`，并写入契约测试守卫 |
| S3 | E2E 冒烟测试选择器已失效 | `scripts/e2e-webui-smoke.mjs` | ✅ 全部更新为当前 DOM（`data-nisoo-theme`、`.nisoo-studio`、`.nisoo-composer-dock textarea`、`目标`） |
| S4 | CI 只在 Linux 上跑 Tauri 检查，Windows 专属代码没被编译 | `.github/workflows/verify.yml` | ✅ 新增 `desktop-tauri-windows-check`（`windows-latest`）运行 `cargo fmt/clippy -D warnings/test` |
| S5 | 文档与现状矛盾 | `README.md`、`SYSTEM_GUIDE.md`、`CONTRIBUTING.md`、`SECURITY.md`、`docs/desktop-bridge-protocol.md`、`desktop-tauri/README.md`、`docs/NAMING.md` | ✅ 已逐份对齐至 Tauri 2 唯一桌面壳、CalVer `2026.x`、单主界面与 `docs/BOUNDARIES.md` |
| S6 | 云端安装目录两套并存 | `scripts/deploy-release.sh`、`erdai-backup.sh`、`erdai-update-agent.sh`、`install-update-agent.sh`、`set-channel-mode.sh`、`switch-embedding-model.sh`、`verify-production.sh` | ✅ 全部 7 个云端运维脚本统一参数化根目录解析顺序（`NISOO_INSTALL_ROOT` > `ERDAI_INSTALL_ROOT` > 探测 `/opt/stacks/erdai` > `/opt/erdai-agent`），`verify-production.sh` 兼容两种 compose 路径，`set-channel-mode.sh` 优先读 `NISOO_ADMIN_TOKEN` |

## P2

| ID | 问题 | 证据 | 方向 |
| --- | --- | --- | --- |
| M9 | 姐妹团花名册、身份别名、兜底台词写死在 7 个以上 Go 文件 | `go/native_seed.go`、`go/core_schema_seed.go`、`go/boundary_guard_test.go` | 🟡 已关停新库默认女团自动种子（`shouldSeedLegacyIdols()` 默认 false，由 `TestCleanFreshDatabaseSeedsZeroLegacyIdols` 守卫）并堵住干活模式 `LiveFewShots` 泄漏；历史文本别名待彻底外置 |
| M10 | 聊天链路仍用 `erdai` 模型别名和 `ERDAI_*` 环境变量；`companion_party.go:79` 把 `erdai`、`doubao` 映射成“阿栖” | `go/openai_gateway.go`、`go/companion_party.go` | 🟡 聊天与圆桌主模型别名已切 `nisoo` / `nisoo/<id>`（兼容读取旧 `erdai/`）并移除 `阿栖` 兜底；`ERDAI_*` 环境变量保持兼容读取 |
| D8 | 10 张死表，另有 4 张积分/分销表重复定义 | `go/core_schema.go`（v91 `dropRetiredCoreTables`）、`go/runtime_schema_init.go` | ✅ Schema v91 一次性删除全部 10 张死表并移除重复建表定义，由 `core_schema_test.go` 回归守卫 |
| D9 | 建表语句分散在 27 个文件；种子迁移的版本分支不单调（v70-79 排在 v12-63 前面） | `go/core_schema_seed.go`（65 个版本分支）、`go/core_schema_migrations.go` | 基线 schema + 单调编号的迁移注册表 |
| D10 | 非测试代码中有 250 处 `ERDAI_*`（93 个变量名），30 处 `"erdai"` 字面量 | `go/env_aliases.go`、`go/boundary_guard_test.go`、`go/webui/src/components/ChatChannelsPanel.tsx`、`bridge/main.go`、`runtime.env.example` | 🟡 生产 Go 代码直调 `os.Getenv("ERDAI_*")` 已清零（全量走 `nisooEnv()`，由 `TestNoDirectLegacyErdaiEnvReads` 守卫），WebUI 渠道默认凭据引用与 `runtime.env.example` 已切 `NISOO_*`；`credential_config.go` 默认表与 `env_aliases.go` 保持只读兼容 |
| E9 | `swarm_delegations` 被四个子系统混用；`swarm_invoke` 与 `dispatch_work` 并存 | `go/swarm_runtime.go`、`go/native_prepare.go`、`go/tool_dispatch.go` | ✅ 已从主控工具表与 `swarm_runtime.go` 彻底退役 `swarm_invoke`（旧调用名透明路由至 `dispatch_work`） |
| E10 | worktree、引导流程、Codex 调用各有两份 | `bridge/jobs.go`（已统一 `.nisoo-worktrees` 与 `nisoo-bridge/`）、`go/webui/src/lib/bot2apiClient.ts`（合并 `NativeBotsPanel` 与 `PartnersHubView` 重复配置逻辑）；剩余 `work_codex.go` 与 `chat_native_dispatch.go`、`/onboarding/*` 与 `/system/onboarding-discover` | 🟡 worktree 目录与 `bot2api` 前端客户端已合并，其余两条 Go 入口待低风险收敛 |
| W6 | 另有 10 个超过 1200 行的大组件 | `ChatMessageList`（2017 → 844）、`NisooSettingsModal`（1687 → 1013）、`PartnersHubView`（2198 → 1671）、`PersonaWorkshopPanel`（1981 → 1677） | 🟡 已拆出 `VoiceCallStage`、`HarnessToolTimeline`、`ChatMessageItem`、`chatMessageHelpers`、`SettingsAppearanceSection`、`SettingsShortcutsSection`、`SettingsStorageSection`、`settingsCatalog`、`PartnerDetailAside`、`partnersTypes`、`personaWorkshopTypes` 共 11 个子模块（`ChatMessageList` / `NisooSettingsModal` 已压至 1200 行以内），其余按页签续拆 |
| W7 | 死文件 | `console-modules.css`（1319 行）、`TaskDetailDialog.tsx` + `task-optimization.css`、`lib/useVisibleInterval.ts`、`.nisoo-chat-list-wrap` | ✅ 全部删除，WebUI 构建与 CSS 棘轮验证通过 |
| W8 | 存储键、事件名与动画仍带 `erdai`；`theme.ts` 写 `data-erdai-theme` 漏写 `data-nisoo-theme` | `theme.ts`、`AssistantChatPage.tsx`、`chat-motion.css` 等 23 个文件 | ✅ 前端全部 `erdai:*` 存储/事件、`@keyframes erdai*`、`data-erdai-theme`、`阿栖`/`Wails` 注释已归零并加 `v15-companion-contracts.test.mjs` 负向守卫 |
| W9 | 2.5D 立绘发糊；新建角色表单字段错位 | `PartnersHubView.tsx`、`nisoo-routing-docs.css`；2.5D 立绘源素材分辨率待重制 | 🟡 新建伙伴表单栅格与 `<select>` 样式错位已修复（`.nisoo-tp-field > span:first-child`、`box-sizing: border-box`、`nisoo-native-select`）；2.5D 源素材清晰度需重制美术资源 |
| S7 | compose 快速启动的默认镜像仍是 `:v1.4.0` | `compose.lite.yml:5`、`compose.companion.yml:13` | ✅ 已同步至 `nisoo:v2026.1230.1` 并加入 `TestVersionSingleSourceOfTruth` 守卫 |
| S8 | go 目录外还有 846 处 `erdai` | `compose.production.yml`、`scripts/deploy-release.sh`、`runtime.env.example`、`Dockerfile` | 🟡 `Dockerfile` OCI 标签、`go/version.go` 内部变量与 Android 鉴权头已切 `Nisoo`；线上容器名与 `ERDAI_*` 环境变量保留向下兼容待 v2 迁移窗口统一断代 |
| S9 | `sync-muse-chibi` 脚本无人调用 | `scripts/sync-muse-chibi.*`、`scripts/test-sync-muse-chibi.py` | ✅ 已删除 |
| S10 | 桌面发版工作流不上传到 GitHub Release | `.github/workflows/desktop-release.yml` | ✅ 新增 `publish-desktop-release` 作业（依赖 Windows + macOS 构建产物），自动生成 `SHA256SUMS-desktop-<tag>.txt` 并在缺省时创建 Release 后经 `gh release upload --clobber` 上传全量安装包与校验和 |

## 建议的偿还顺序

1. **止血**：S1、W1、D1 到 D3（同步边界）、本机清理。
2. **分模式**：M1 到 M4，再做 M5、M7。
3. **派活闭环**：E3、E1、E2，再做 E7、E5、E6、E4。
4. **收口**：W3、W5、W7、S3 到 S5，然后处理其余 P2。
