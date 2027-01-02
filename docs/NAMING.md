# Nisoo Naming & Terminology Baseline (`docs/NAMING.md`)

> 生效基线：`2026-12-31` · 版本真源：[`VERSION`](../VERSION) · 架构边界真源：[`docs/BOUNDARIES.md`](BOUNDARIES.md)

## 1. 品牌与客户端命名

| 概念 | 标准写法 | 约束与退役旧称 |
| :--- | :--- | :--- |
| 产品 / 平台名 | **Nisoo** | 面向用户的界面文案统一写 `Nisoo`（代码标识符除外）；禁止写成 `NISOO`、`Nisoo · 阿栖` 或 `ErDai` |
| 默认初始伙伴 | **无硬编码内置默认伙伴** | 不再把 `阿栖`（`aqi`）作为平台默认角色或品牌后缀；由用户导入或自建首位伙伴（如本地测试用「哈吉米」） |
| 品牌标识 | **Warm-Window House (`oo`)** | 暖纸中性炭黑风格，由单一 SVG 源生成 Web、桌面 `.ico`/托盘与 Android 图标 |
| 桌面客户端 | **Nisoo 桌面端** (`nisoo-desktop.exe`) | 唯一壳为 `desktop-tauri/`（Rust + Tauri 2）；旧 Wails 壳与 `ErDai Desktop` 已永久退役 |
| 移动客户端 | **Nisoo 安卓端** (`com.nisoo.companion`) | Capacitor + 内嵌纯 Go ARM64 内核，复用同一份 `go/webui/dist` |
| 核心引擎 | **nisoo-core** (`nisoo-runtime`) | Go 模块 `module nisoo-core`；版本变量 `nisooRuntimeVersion`；桌面就绪标记 `NISOO_DESKTOP_READY:` |
| 主界面 | **Nisoo 工作台** | 单界面工作台 + 4 组单名词整页设置；旧 `/control` 多壳后台与 `consoleNav.ts` 已永久退役 |
| 数据形态 | **本机 / 云端 / 三端共享大脑** | 大脑层跨端同步，执行层节点私有，不再展示 `PRO` / `LITE` 徽章 |

## 2. 用户面三大标准名词

详见 [docs/BOUNDARIES.md](BOUNDARIES.md) §2：

1. **伙伴**：谁在帮你（本地角色、借来的 Harness、外部 Bot 经 `bot2api`）。
2. **干活 / 闲聊**：伙伴当前的运行模式（干活处理真实任务与派活；闲聊承接女团、家园、2.5D、群聊机器人）。
3. **工作**：派给 Harness 或 Bot 的并行线程，带工作卡、回执与审批。

基础设施沿用单名词：`项目`、`记忆`、`看板`、`设置`；页面标题禁止使用“X 与 Y”复合结构。

## 3. 机器标识符兼容边界（过渡期）

以下历史机器标识符仅作为向后兼容读取层保留，新代码和脚本一律使用 `NISOO_*` / `nisoo-*` 主命名，清理进度跟踪见 [docs/TECH-DEBT.md](TECH-DEBT.md)（`M10`、`D10`、`W8`、`S8`）：

- 环境变量：`ERDAI_*` 经 `go/env_aliases.go` 兼容回退，主前缀为 `NISOO_*`。
- HTTP 鉴权头与 Cookie：主用 `X-Nisoo-Admin-Token` 与 `nisoo_admin_session`，服务端兼容读取 `X-Erdai-Admin-Token`。
- 数据文件：标准文件名 `nisoo.sqlite3` 与 `nisoo.lock`（兼容旧库自动迁移）。
- 外部品牌保留：**Meta Muse**（`muse-spark` / `bot2api` 平台）属于第三方产品原名，按原名保留，不与内部退役代号混淆。

## 4. 仓库与文档真源

| 范围 | 唯一真源 |
| :--- | :--- |
| 系统边界契约（名词 / 双模式 / 三层数据 / 执行） | [`docs/BOUNDARIES.md`](BOUNDARIES.md) |
| 全量技术债清单与偿还顺序 | [`docs/TECH-DEBT.md`](TECH-DEBT.md) |
| 仓库架构上下文入口 | [`CONTEXT.md`](../CONTEXT.md) |
| 自动化架构与边界守卫 | [`go/boundary_guard_test.go`](../go/boundary_guard_test.go)、[`go/version_and_license_guard_test.go`](../go/version_and_license_guard_test.go) |
| 外部平台 `bot2api` 接入说明 | [`docs/PARTNER-DISPATCH.md`](PARTNER-DISPATCH.md) |
