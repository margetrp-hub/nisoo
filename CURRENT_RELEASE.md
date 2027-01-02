# CURRENT_RELEASE - public release manifest

```yaml
current_release: nisoo:v2027.102.1
runtime_version: 2027.102.1
min_client_version: 1.2.0
api_compat_version: 2
author: ohlao
schema_version: 91
code_license: Apache-2.0 (LICENSE)
content_license: CC BY-NC-SA 4.0 + Trademark Reservation (CONTENT_LICENSE.md)
source_repository: ohlao/nisoo
source_tag: v2027.102.1
deployment: Tauri 2 Desktop (Rust · Windows/macOS Source & Portable) / Docker (Pure-Go 0 CGO Core) / Android Capacitor APK
default_stack: erdai-agent
optional_sidecars: erdai-embedding, erdai-media-check, erdai-patch-sidecar (--profile sidecars)
acceptance_level: Go vet/test, Rust fmt/clippy/test (14/14), version/license/brand/doc-sync/boundary guards, WebUI build & 48 contract tests, CSS ratchet, Playwright core E2E (9/9) & dual-theme visual QA, gitleaks clean
stable_updates: NISOO_UPDATE_REPOSITORY / ERDAI_UPDATE_REPOSITORY (default ohlao/nisoo)
```

## v2027.102.1 Highlights（公开仓同步 · 定位收口 · 防漂移门禁 · 干净演示图 · 核心 E2E 入仓）

- **公开仓与默认源全量收口至 `ohlao/nisoo`**：清理 Compose 默认镜像（`ghcr.io/ohlao/nisoo`）、更新检查默认仓、MCP 文档链接、安装脚本与 `CURRENT_RELEASE.md` 中残留的历史旧账号默认值，并写入 `go/version_and_license_guard_test.go` 自动化门禁防止文档 Schema/版本号/Craft UI 版本与旧仓库链接回流。
- **双语 `README` 定位收口与实机演示图换新**：将一句话定位聚焦为「本地优先的个人 AI 工作区，自带受控编程代理与可选陪伴角色」，明确拆出「第一天上手核心工作区」与「可选闲聊/2.5D/社群渠道模块」，准确区分内核纯 Go 0 CGO / 桌面壳 Rust Tauri 2 与各平台实际发版状态；全量替换暴露 E2E 夹具与旧名的历史截图。
- **前端核心业务 Playwright E2E 固化入仓**：新增 `scripts/e2e-webui-core.mjs` 与 `npm --prefix go/webui run test:e2e`（同步接入 `.github/workflows/verify.yml`），端到端验证草稿防丢、目标 SQLite 持久化、SQLite 滚动热备与恢复、自定义热键、`Ctrl+K` Spotlight 几何以及全站 `UiPopconfirm` 命中检测。

## v2027.101.1 Highlights（Craft UI `v27.101.1` · 持久化/热键/恢复全链路 · 全站交互与深浅色精修）

- **Craft UI `v27.101.1` 升级与确定性守卫清零**：同步 `@ai-design-system/*` 5 包至 `v27.101.1`，纳入 Toast 浮层层级防遮挡、`ios`/`glass` 抽屉贴边圆角保护与混排 `UiStepper(dots)` 单轴对齐；清零未定义 `--ui-warn` 词元与侧轨按钮悬停缩放偏移，通过全部下游静态审计（`0` 违规）与 `48/48` WebUI 契约测试。
- **持久化与桌面体验加固**：合并目标/侧聊/通知/滚动备份持久化、桌面壳日志与自定义热键、流式恢复及高危操作 `UiPopconfirm` 二次确认，配合星图运行时 `--ui-*` 词元读取与右侧详情抽屉体系。

## v2026.1231.1 Highlights（架构收口 · 工作工厂看板与总览 · ACP/Codync/OpenFactory 执行底座 · 净库断代）

- **P0–P3 架构边界收口与同步零污染**：确立 [`docs/BOUNDARIES.md`](./docs/BOUNDARIES.md) 三大用户名词（伙伴 / 干活·闲聊 / 工作）与一等 `TurnMode` 双模分流（干活模式剔除群聊规则与女团话术、双模共用诚实底线、MCP 失败显式可见）；16 张执行层表移出三端大脑同步并由 `go/boundary_guard_test.go` 棘轮锁死为 0 泄漏；彻底关停新库默认女团自动种子与热启动 `luna-lab` 复活，删除 0 调用 `partner_chats*`/`partner_rooms*`、退役 `swarm_invoke` 与前端 Wails 残留。
- **工作工厂 `看板` / `总览` UI 与 Craft UI 统一抛光**：落地极简状态分组侧栏（伙伴头像条 + `等待你 / 正在干活 / 今天 / 昨天 / 已完成`）与居中空态输入舱；升级目标页为 `看板`（左栏目标/记忆/在线伙伴 + 5 列含琥珀高亮 `等你拍板` 与一键 `全部批准` + 静默超时提示 + 底部订阅用量条）与 `总览`（人机决策顶点 → 伙伴 → 项目映射 + OpenFactory 9 项巡检徽标 + `+ 新建项目`），并将全站伙伴/设置分段切换、记忆/产物抽屉统一升级至 Craft UI 原语。
- **ACP + Codync + OpenFactory 执行层升级**：内置扩展 `opencode / cursor / grok` ACP 适配器与 `codync-host` 桥接（`codync:<bot>`）；`dispatch_work` 写模式支持执行期 Git 推送硬锁（`LockGitPushEnv`）、独立 `git worktree` 自动隔离与一写一审交叉复核（`proving` → `approval_card`）；新增 `GET /api/v1/projects/{id}/factory` 9 项巡检、`GET /api/v1/subscriptions/usage` 非密订阅用量统计与有跳数熔断的 `ask_partner` 伙伴互助工具。
- **桌面壳稳定性修复**：修复 Windows Tauri 2 最大化按钮点击被 `HTMAXBUTTON` 吞掉与聊天页悬浮输入框遮挡末条消息/`回到底部`按钮重叠缺陷，CI 新增 `windows-latest` Tauri 检查任务。

## v2026.1230.1 Highlights（三端无感共享大脑 · bot2api · 2.5D 高清渲染）

- **云端 / 电脑 / 手机三端独立可用 · 无感共享同一个大脑**：落地全量 66 表行级增量同步引擎（`brain_oplog` + SHA-256 去重 + 软删除墓碑 + 追加型消息无损合流）、AES-256-GCM 端到端加密凭据金库同步与跨端媒体按需自动回源缓存，严格隔离聊天渠道与本机运行密钥；移动端（Android）支持内嵌纯 Go ARM64 大脑内核离线独立运行与切回前台自动同步。
- **原生 `bot2api` 8 平台网关与私网/Tailscale 直连**：新增 `bot2api` 一等接入配置与一键带入（Meta Muse / Grok Bot / Hark / Cue / Dot / 小豆 / Hermes / Gemini），放行私有/Tailscale 内网 HTTP 供应端直连；精调角色/BOT 引导面板与桌面端 Wails 反向代理同源校验。
- **2.5D WebGL2 高清渲染升级**：升级 2× SSAA 三线性 Mipmap 纹理采样与预乘 Alpha 混合，移除 `puppet` 模式过度缩放模糊，角色立绘边缘与细节锐度显著提升。

## v2026.1229.1 Highlights（统一基线）

- **个人本地 BOT 治理中枢与「角色 / BOT / Agent」三分拆**：退役硬编码内置「阿栖」默认强制占位，转向干净本地基线；后端显式区分 `entityKind`（`role` / `agent` / `bot`）并落地硬隔离治理边界（`memory_scope`、`permission_level`、`preferred_engine`），严格限制仅本地「角色」拥有 2.5D 外观、家园入住与主控资格。
- **并行派活 · 跨会话交接 · 临时活隔离**：每个会话独立持久化 `engineId` + `nativeThreadId` 支持同引擎多活并行互不串线；输入框支持 `@` 按色标（`角色 / Agent / BOT`）就地派活；支持跨会话一键结构化「交接」（`POST /api/v1/chat/sessions/{id}/handoff`）与不污染长期记忆的独立「临时活」（一键 `POST /promote-project` 转入项目）；最左 48px 窄轨垂直居中并拆分为「角色」「BOT 与 Agent」双入口与常用席位直达。
- **单名词整页设置 · Magpie 语义路由池 · 2.5D 零滑块注册表**：全端入口收口至 4 组 17 项单名词整页设置与 3 组运行时生效语义路由池（`primary` / `worker` / `lightweight`）；接入单一 `/puppets/registry.json` 真源（消费端零滑块 2.5D，3D 收起至研发开关）、单轮 Checkpoints 对话/文件双模式回退、Nisoo 工具箱与右侧 Markdown 预览编辑分屏。
- **Rust / Tauri 2 主桌面壳模块化**：`desktop-tauri/` 模块化为 9 个子模块，补齐 Win32 Snap Layouts / 系统菜单 / DWM 同步 / Windows Job Object 与 `nisoo-assets://` 协议；原 `desktop/`（Wails v2）已永久退役删除。

## v1.4.3 Highlights

- **统一 4 区陪伴 + Agent 工作台（「聊天即派活」，保留默认伴侣「阿栖」）**：移除旧版「聊天 / 工作」双壳割裂切换，重构为 46px 极深常驻图标轨 + 可折叠/可拖拽（200–420px）左侧会话与伙伴列 + 中央高留白单行顶栏/右上浮动 `阿栖` 陪伴卡/单栏底舱输入框 + 右侧可折叠窄条（`< | N | 待确认`）与可拖拽（260–560px）`看板 | 伙伴` 侧栏；桌面与 `390×844` 移动端（`UiFamilyDrawer` 底部三视图抽屉）通过 11 屏实时 Playwright 像素验收（9.5/10，0 溢出，0 阻塞）。
- **OHLao Craft UI v1.31.0 桌面母版与原生 Win32 增强**：接入 `UiPaneResizer`、`UiFamilyDrawer`、`UiChoicePoll` 与 Win32 Snap Layouts / 系统菜单 / 主题色帧同步；前台彻底移除「创意工坊」入口（收拢至设置 → 声音与陪伴 与 `Ctrl+K`）。

## v1.4.1 Highlights

- **30 秒「填 Key 免部署」极速体验 & `Nisoo-Models v1.0` 进阶自研套件**：首启与模型管理页全面突出零部署填 Key 入口（覆盖 11 家主流模型商 + 自定义兼容站），后台提供 `GET /api/v1/system/nisoo-models/probe` 本机 `Nisoo-Sense`（四合一 ONNX + `tokenizers 1.0+` 双兼容）与离线 Ollama `Nisoo-Chat 4B/14B` 一键探测与校验工具 `scripts/nisoo-models.py`。
- **OHLao Craft UI v1.28 瓷面质感全面升级**：接入 `@ai-design-system/* v1.28.0` 动效与材质原语（`UiCraftCard(porcelain)`、`UiRollingNumber`、`UiBulletBar`、`UiLiveSpreadChart`、`UiTrendChart`），锁定 `v1.28.1` 零卡片悬停缩放/位移铁律，清零全站残留悬停跳动、AI 靛紫与装饰性符号，全量升级首次启动向导、总览页、10 模块指标轨与 `Nisoo-Models` 引擎卡。
- **Muse 提示词库与多模态通道接入**：内置 MIT 许可 126 套 Muse 视频/图片导演提示词库（支持角色身份锚点编译、分页加载与一键导入独立场景库）及 Muse 多模态通道驱动。

## v1.4.0 Highlights

- **产品级去私有化、开源治理与 `go/internal/` 模块化**：新装空库彻底移除私有中转站默认端点、私域抽奖链接与退役积分入口，控制台收敛至 35 现役页签（旧 `/control/points` 保留温和停用说明）；补齐中英双语 `README`、实机截图、`CONTRIBUTING.md`、`SECURITY.md`、`CHANGELOG.md`、Issue/PR 模板与 `scripts/prepare-public-repo.py` 干净单提交公开仓导出工具；完成 `go/internal/textguard`、`go/internal/netguard`、`go/internal/webreader` Phase 1 下沉与 `-race` 覆盖。
- **Codex / DSH / ACP 全助手实时流式 + 项目工作区挂载 + 回合内审批（F14 / A31 / A35）**：`runner` 统一支持 `AskStream`、`AskDSHStream` 与 `AskACPStream` 实时增量文本、Diff 与回合内权限请求（`requestApproval` / `session/request_permission`）直连 Core 单点审批（`/api/v1/approvals/decide`），支持按已授权 F13 项目路径挂载受控工作区；同步扩展 `antigravity` / `workbuddy` / `claude` / `gemini` 与自定义 ACP 1 声明式清单。
- **全新统一工作区侧栏、内置表情交互舞台与第 2 套 3D 公寓房型**：重构伴侣主工作台单列统一侧栏（对比主操作按钮、项目树、角色与声线速听、最近对话、底部助手与连接卡片）及 `/control` 控制台 24 小时微型柱状遥测条；新增 Apache-2.0 内置 2.5D 呼吸/眨眼/口型同步伴侣形象（无外部视频即开即活）；无头 Blender 生成 `room-modern-loft.glb`（明亮现代公寓）并拆分 Three.js 3D 渲染分包；扩充 `阿栖 (aqi)` 16 组场景对话样本并新增免 Key Edge 声线试听。
- **全平台正式发版打包与桌面跨平台能力**：新增官方 Windows MSI 安装器 `scripts/installer.wxs`（`Nisoo-1.4.0-win-x64.msi`）、新装默认数据目录 `%LOCALAPPDATA%\Nisoo`（兼容既有 `ErDai`）、macOS LaunchAgent / Linux XDG 开机自启与剪贴板/前台窗口探测、GHCR 多架构发布流水线与正式签名 `v1.4.0`（`versionCode 10400`）Android APK。

## v1.3.0 Highlights

- **Nisoo 控制台 5 组 10 页信息架构收敛**：建立单一导航配置源 [`consoleNav.ts`](./go/webui/src/lib/consoleNav.ts) 与 Go 自动化架构门禁（`TestConsoleNavigationArchitectureGuard`），支持清洁路径 `/control/<page>`、全量旧链接自动重定向、侧栏「显示专业功能（6 核心页 ↔ 10 完整页）」与 `Ctrl+K` 对象级全局搜索。
- **`Nisoo Pack v1` 角色包导入/导出与原子回滚（[`go/nisoo_pack.go`](./go/nisoo_pack.go)）**：支持单/全角色打包（兼容 SillyTavern `chara_card_v3`）、强制零密钥与聊天隔离、`merge`/`overwrite`/`copy_as_new` 三策略事务写入及一键回滚。
- **Agent Swarm P1 与 PRD v1.7 核心闭环**：新增 `NISOO_` 主前缀与 `ERDAI_` 只读别名、四形态 `/api/v1/system/capabilities` 能力清单、桌面端安全模式 `/__desktop/safe-mode`、F13 项目 `/mcp` 授权与即时撤权、`memory_revocations` 防回放复活与单提交租约。

## v1.2.3 Highlights

- **Nisoo · 阿栖品牌与双许可拆分**：确立单一版本事实源 [`VERSION`](./VERSION)，拆分 Apache 2.0 代码许可（[`LICENSE`](./LICENSE)）与官方内容/商标独立许可（[`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md)、[`NOTICE`](./NOTICE)），统一暖灯小屋双圆窗 `oo` 标识。
- **四端形态闭环与安全加固**：确立本机桌面 / 云端桌面 / 移动安卓 / 自托管无头云端四类形态，落地 SQLite 升级前在线快照、Windows DPAPI 凭据加密、只读根文件系统容器与全局 CSRF/SSRF 安全基线。
