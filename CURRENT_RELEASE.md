# CURRENT_RELEASE - public release manifest

```yaml
current_release: nisoo:v1.4.0
runtime_version: 1.4.0
min_client_version: 1.2.0
api_compat_version: 2
author: ohlao
schema_version: 89
code_license: Apache-2.0 (LICENSE)
content_license: CC BY-NC-SA 4.0 + Trademark Reservation (CONTENT_LICENSE.md)
source_repository: margetrp-hub/nisoo
source_tag: v1.4.0
deployment: docker-compose / Wails v2 Desktop (Windows MSI, macOS .app, Linux) / Android Capacitor APK
default_stack: erdai-agent
optional_sidecars: erdai-embedding, erdai-media-check, erdai-patch-sidecar (--profile sidecars)
acceptance_level: Go vet/test/-race, 10k-row FTS5 latency gate, version/license/brand/console-IA guards, WebUI build & 23 contract tests, CSS ratchet (delta <= 0), Playwright real-browser E2E, Windows MSI & Desktop Safe Mode, verified signed Android Release APK, gitleaks clean, live cloud verification
stable_updates: NISOO_UPDATE_REPOSITORY / ERDAI_UPDATE_REPOSITORY (default margetrp-hub/nisoo)
```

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
