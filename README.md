# Nisoo · 阿栖（Nisoo）

<p align="center">
  <strong>简体中文</strong> · <a href="./README.en.md">English</a> · <a href="./SYSTEM_GUIDE.md">系统架构说明</a> · <a href="./CHANGELOG.md">更新日志</a> · <a href="./docs/WORKSHOP.md">角色工坊规范</a>
</p>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/code-Apache--2.0-22c55e" alt="Code License: Apache-2.0" /></a>
  <a href="./CONTENT_LICENSE.md"><img src="https://img.shields.io/badge/official%20content-CC%20BY--NC--SA%204.0-f59e0b" alt="Official Content License" /></a>
  <a href="./CURRENT_RELEASE.md"><img src="https://img.shields.io/badge/release-v1.4.0-0ea5e9" alt="Release v1.4.0" /></a>
  <img src="https://img.shields.io/badge/Go-Pure%20Go%20%C2%B7%200%20CGO-00add8" alt="Pure Go 0 CGO" />
  <img src="https://img.shields.io/badge/SQLite-WAL%20%C2%B7%20Schema%20v89-336791" alt="SQLite WAL Schema v89" />
  <img src="https://img.shields.io/badge/Clients-Windows%20%7C%20macOS%20%7C%20Android%20%7C%20Docker-f97316" alt="Cross-Platform Clients" />
</p>

**Nisoo** 是一款 **开源、本地优先（Local-First）的个人 AI 工作区与多角色陪伴平台**。

在同一个窗口里，你可以直接选择 **Codex、DSH、Antigravity、WorkBuddy、Claude Code、Gemini CLI** 或任意自定义 ACP 1 / MCP 原生助手协作办事，也可以让有记忆、有外观、有声音的自定义角色住进你的桌面、3D 家园、手机与社群频道（QQ / Discord / 飞书 / Telegram）。核心与资料全部留在你掌控的 SQLite WAL 数据库中，**换助手无需重配项目，角色完全可选**。

> **双许可边界清晰**：全部软件源码遵循 **Apache 2.0**（[`LICENSE`](./LICENSE)），可自由自托管、二次开发并搭配你自己的原创角色商用；官方品牌标识（`Nisoo` / `Nisoo · 阿栖` / 暖灯小屋双圆窗 `oo`）与官方角色群像的美术/3D/设定内容遵循独立内容许可（[`CONTENT_LICENSE.md`](./CONTENT_LICENSE.md)）。

---

## 实机界面预览（v1.4.0）

<p align="center">
  <img src="./docs/screenshots/nisoo-companion-chat.png" alt="Nisoo 主工作台与原生助手协作" width="100%" />
</p>
<p align="center"><sub>主工作台（三主导航：对话 / 事务 / 资料）：直接切换默认伴侣或 Codex / DSH / ACP 原生助手，流式进度与双轨结构化审批/Diff/命令回执分离渲染</sub></p>

<table>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-first-launch.png" alt="首次启动模式选择" />
      <br />
      <sub><b>首次启动向导</b><br />本机运行 / 连接云端核心 / 导入备份三选一，无密钥也能体验</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-materials-hub.png" alt="资料中心与项目 MCP 授权" />
      <br />
      <sub><b>资料中心与项目共享（F13）</b><br />规则、流程、知识与成果按项目授权给外部助手，撤权即时生效</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-homestead-3d.png" alt="3D 家园与工坊" />
      <br />
      <sub><b>3D 家园与创意工坊</b><br />暖木书房 & 明亮现代公寓双房型、14 件家具自由摆放与角色入住</sub>
    </td>
    <td width="50%" align="center">
      <img src="./docs/screenshots/nisoo-console-overview.png" alt="Nisoo 控制台" />
      <br />
      <sub><b>Nisoo 控制台（5 组 10 页 · 简单/专业双层）</b><br />模型路由、渠道机器人、保险柜、安全边界与 <code>Ctrl+K</code> 全局直达</sub>
    </td>
  </tr>
</table>

---

## 核心特性

- **一个对话框驱动多款原生助手（F14 / ACP 1 / MCP）**：支持 `Codex`、`DSH`、`Antigravity (agy acp)`、`WorkBuddy (buddy --acp)`、`Claude (--acp)`、`Gemini (--experimental-acp)` 与自定义声明式 ACP 1 stdio 适配器；SSE 实时流式输出 + 对话内交互式权限审批 + 双轨结构化回执（审批卡 / Diff 卡 / 脱敏命令回执），角色口吻永不篡改原始证据。
- **跨会话共享个人工作区（F13）**：通过标准 Streamable HTTP `/mcp` 与内置项目上下文注入，按项目精细控制客户端只读、候选写入或即时撤权；单条记忆可溯源、可编辑、撤回立墓碑防复活。
- **Agent Swarm 按需协作（F12）**：自动规划器支持单执行体塌缩（无收益不拆队）、有界并行（≤ 2）、任务与工作区共享预算预留、撤权后保留已完成成果并生成带 `【缺项标记】` 的局部草稿、单提交租约（`200`/`409`）与循环转交阻断。
- **全员自定义角色、声音与 3D 家园**：`阿栖 (aqi)` 及全部角色均走统一的 `Nisoo Pack v1` 角色包体系（兼容 SillyTavern CCv3 JSON，零密钥导出 + 原子导入/回滚）；支持免 Key **Microsoft Edge Neural** + Fish Audio S3-Pro + Gemini TTS + Grok/OpenAI 语音矩阵；内置暖木书房与明亮现代公寓 2 套 3D PBR 房型与 14 件可摆放家具。
- **四端统一、单一真相源**：纯 Go（`0 CGO`）单体核心 + 一套 React 19 UI 同时驱动 **Windows 桌面端（Wails v2 + 双形态桌宠 + `Alt+Space` 快聊 + Safe Mode 紧急恢复）**、**macOS `Nisoo.app`**、**Android Capacitor APK（Release 禁止明文与混合内容）** 与 **Docker 24h 云端核心**。
- **7 类原生社群分身与随身网关**：内置 QQ 官方 / Webhook / OneBot v11 / Discord / 飞书长连接 / Telegram 长轮询 / WebChat 连接器，并开放受保护的 OpenAI 兼容 `/v1/chat/completions` 接口。

---

## 快速开始

### 方式一：Windows 桌面端（推荐个人使用）

从 [Releases](../../releases) 下载 `Nisoo-1.4.0-win-x64.msi` 安装，或直接运行单文件便携版 `nisoo-desktop.exe`。
- 首次启动自动引导选择 **本机模式**（数据保存在 `%LOCALAPPDATA%\Nisoo`，并自动兼容已有 `%LOCALAPPDATA%\ErDai`）或 **云端模式**（连接你的 24h 服务器，令牌经 Windows DPAPI 系统加密）。
- 快捷键：`Alt + Space` 随时呼出快聊窗，`Alt + Shift + S` 截屏直问；按住 `Shift` 启动可进入 **Safe Mode 安全恢复页** 导出备份。

从源码构建：

```powershell
npm --prefix go/webui ci
# 构建单文件桌面端（内嵌纯 Go 运行时）
powershell -ExecutionPolicy Bypass -File scripts/build-desktop.ps1
# 构建正式版 Windows MSI 安装包（需安装 WiX CLI）
powershell -ExecutionPolicy Bypass -File scripts/build-desktop.ps1 -Installer
# 仅连接云端的纯云端轻壳版
powershell -ExecutionPolicy Bypass -File scripts/build-desktop.ps1 -CloudOnly
```

### 方式二：Docker 24 小时云端核心 / 自托管

```bash
cp runtime.lite.env.example runtime.lite.env
# 可在 runtime.lite.env 填写 1 个模型 Key，或留空启动后在向导填写
docker compose -f compose.lite.yml up -d
# 24h 云端分身编排（供桌面端 + Android 端共用唯一真相源）：
# docker compose -f compose.companion.yml up -d
```

启动后访问 `http://127.0.0.1:6282/chat`（管理员初始化密钥位于 `data/lite-secrets.env`）。生产只读容器加固编排见 [`compose.production.yml`](./compose.production.yml) 与原子回滚脚本 [`scripts/deploy-release.sh`](./scripts/deploy-release.sh)。

### 方式三：纯 Go 单二进制编译

```bash
cd go/webui && npm ci && npm run build
cd .. && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o nisoo-agent .
./nisoo-agent --lite --data-dir ./data
```

### 方式四：Android 客户端（Capacitor）

详见 [`mobile/README.md`](./mobile/README.md)。与桌面端共享同一份 `go/webui/dist` 构建产物，Release 包经 [`mobile/verify-release.py`](./mobile/verify-release.py) 强制校验禁用明文 HTTP 与混合内容。

---

## 仓库结构

```text
nisoo/
├── go/                      # 纯 Go (0 CGO) 核心运行时、SQLite WAL (Schema v89) 与 API 网关
│   ├── internal/            # sqliteutil / desktop / voice / textguard / workbench 领域子包
│   └── webui/               # React 19 + TypeScript + Vite 8 共享 UI（桌面/安卓/自托管共用）
├── runner/                  # 共用原生进程发现、Codex / DSH / ACP 1 stdio 执行与流式权限桥接
├── desktop/                 # Wails v2 原生桌面壳（系统托盘、双形态桌宠、DPAPI 凭据、Safe Mode）
├── mobile/                  # Android Capacitor 原生外壳与 Release 安全校验脚本
├── bridge/                  # 可选远端受控执行端（目录白名单、Git Worktree 隔离、强制鉴权）
├── media-check/             # 可选断网边车：视频抽帧质检与 QQ 24kHz .silk 语音转码
├── patch-sidecar/           # 可选边车：轻量 ONNX 意图路由与拟人质检（强制密钥鉴权）
├── art/homestead/           # 3D 家园 Blender 脚本（暖木书房 & 明亮现代公寓）与缩略图渲染
├── scripts/                 # 桌面/MSI/发布/回滚/Pro-Sync/Playwright E2E/公开仓导出脚本
└── docs/                    # 命名规范（NAMING.md）、角色工坊规范（WORKSHOP.md）与实机截图
```

---

## 安全与参与贡献

- **安全边界**：密钥永不入 SQLite 或导出包；默认拒绝越权与 SSRF；Core 为全局唯一审批裁决源。漏洞披露请阅读 [`SECURITY.md`](./SECURITY.md)。
- **贡献代码**：本地环境、纯 Go 约束与 CSS 棘轮门禁见 [`CONTRIBUTING.md`](./CONTRIBUTING.md)。
- **Clean-room 设计致谢**（仅参考理念与契约，无源码复制）：`pi-rp` (MIT)、`talk` (MIT)、`Luker` (AGPL-3.0)、`Liyuan` (PolyForm Noncommercial)、`DeterminFlow` (AGPL-3.0)。
