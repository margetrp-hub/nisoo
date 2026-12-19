# Nisoo Dev Bridge（多引擎显式调度 MCP 桥梁）

`erdai-dev-bridge`（兼容二进制名）是一个独立、零 CGO 的纯 Go Streamable HTTP MCP Server，运行在你本地开发机或受控沙箱机上。它让 **Nisoo · 阿栖** 作为你的随身总控桥梁，通过 MCP 显式点名调度本机安装的专业编码引擎（`agy` / `codex` / `claude` / `opencode` / `gemini`）干重活，而不污染伴侣内核。

## 核心原则

1. **绝不偷换引擎**：你在聊天里点名派给 `codex`，桥梁就只调 `codex`；如果本机未安装或未配置路径，直接返回 `runner_unavailable` 提示缺失情况，**绝不静默降级成其他引擎**。
2. **`git worktree` 沙箱隔离**：所有 `edit` 改动任务都会在独立 `git worktree`（分支 `erdai-bridge/<runner>-<job_id>`）里运行，多个引擎可以同时并行干活，互不脏写主分支。
3. **Plan-First 两段式审批**：`edit` 任务先做只读规划并回调通知 Nisoo；你在手机或桌面回一句确认，调用 `dev_task_approve` 才真正落盘修改。
4. **双层权限硬锁**：Nisoo 侧将该 MCP 服务器设为 `admin_private_only`，**仅主人私聊可见可调用**，群聊与普通成员 100% 不可见。

## 快速编译与自检

编译时请保留同级的 [`runner/`](../runner/) 目录。Bridge 与 Core 共用该 Go 模块，运行编译后的程序无需额外服务。原生助手的检测入口位于「设置 → 工具连接」。检测只进行版本检查和协议初始化，不会提交任务或改变 Bridge 原有的审批。

```powershell
cd bridge
$env:CGO_ENABLED="0"
go build -trimpath -ldflags="-s -w" -o ..\dist\erdai-dev-bridge.exe .
..\dist\erdai-dev-bridge.exe --doctor
```

## 启动示例

服务模式要求非空的 `BRIDGE_AUTH_TOKEN` 或配置文件 `token`。缺失时在监听前退出，离线 `--doctor` 仍可使用。匿名 `/healthz` 仅返回存活状态，获取仓库和执行器详情需要与 `/mcp` 相同的 Bearer 凭据。

### 1. 本机联调
```powershell
$env:BRIDGE_AUTH_TOKEN="your-long-secret-token"
$env:CODEX_BIN="C:\path\to\codex.cmd"
$env:AGY_BIN="C:\path\to\agy.exe"
.\dist\erdai-dev-bridge.exe `
  --listen 127.0.0.1:6390 `
  --repos "G:\wiki\lab\repos\nisoo" `
  --callback-url "http://127.0.0.1:6282/api/v1/companion/events/publish" `
  --callback-token "your-admin-token"
```

### 2. 云端 Nisoo 通过 Tailscale 遥控家中电脑
1. 家中开发机监听 Tailscale 网卡 IP（如 `100.x.y.z:6390`）；
2. 在服务端环境变量加入 `ERDAI_MCP_ALLOWED_HOSTS=100.x.y.z`（和 `ERDAI_DEV_BRIDGE_TOKEN`）；
3. 在 Nisoo 控制台 **「连接 → 工具与知识 → MCP」** 安装 Dev Bridge 预设，将端点改为 `http://100.x.y.z:6390/mcp` 即可。
