# Nisoo-Models v1.0 — 自研陪伴模型套件（进阶可选）

> **普通用户零部署原则**：绝大多数用户不需要下载任何本地模型，请直接使用 [30 秒填 Key 即用指南](./QUICKSTART_API_KEY.md)（粘贴 1 个主流厂商 API Key 即可开聊，自带 20 位角色、免费语音与纯 Go 本地记忆）。  
> **Nisoo-Models v1.0** 是面向**完全离线隐私用户、自托管服务器与开源生态**的统一自研模型套件，内部保留各专职模型最高精度，**对外收敛为「1 个增强包 + 1 个离线对话模型（二选一）」**。

---

## 一、极简两件套（对外不再暴露零碎子模型）

| 套件 | 给用户的是什么 | 推荐硬件 | 解决什么问题 |
| :--- | :--- | :--- | :--- |
| **1. `Nisoo-Sense v1`（1 个整体增强包）** | 单一压缩包 `nisoo-sense-v1-pack.tar.gz`（798.9 MB）+ 单一纯 CPU 服务 / 单容器（`:8092`） | 普通 CPU 即可（`lite` ~294 MB / `full` ~838 MB） | 内部集成专属中文向量（OOD `100%`）、4 头意图情绪路由（`94.5% / 95.6%`）、上下文拟人防穿帮守卫（OOD `98.75%` / F1 `0.9892`）与高精度重排（OOD AUC `0.9869`）4 个专职专家，对外永远只配这 1 个服务 |
| **2. `Nisoo-Chat v1`（按硬件二选一，只需装 1 个）** | `nisoo-chat-4b-v1`（2.33 GB） **或** `nisoo-chat-14b-v1`（8.38 GB） | `4B` 适配 6 GB 显存 / 8 GB+ 笔记本；`14B` 适配 12 GB+ 显存 / 16 GB+ Mac | 完全离线隐私对话，0 私有角色锁定；`4B` 与 `14B` 均通过 **12/12** 零样本盲测（0 私有串角、0 AI 腔、12/12 精准 `[thought:...]` 心声开关） |

> 说明：即使只用云端大模型 API Key，也可以单独加挂这 1 个 `Nisoo-Sense` 增强包来降本增效；普通个人桌面用户则可以两个都不装（0 部署，直接填 Key 开聊）。

---

## 二、一键使用指南

### 1. 解包并启动单一 `Nisoo-Sense` 增强包（本机 CPU 或 Docker）

```bash
# 方式 A：本机一键校验并启动（单命令，支持 lite / full 内存档位）
python scripts/nisoo-models.py install-sense --archive ./nisoo-sense-v1-pack.tar.gz --dir ./models/weights
python scripts/nisoo-models.py serve-sense --models-dir ./models/weights --profile lite --port 8092

# 方式 B：Docker 单容器一键部署（替代原 embedding + patch-sidecar 双容器）
NISOO_SENSE_KEY="替换为随机高强度密钥" \
NISOO_SENSE_PROFILE=full \
docker compose -f models/nisoo-models-v1/compose.sense.yml up -d
```

在 Nisoo 服务端只需填 2 行（向下 100% 兼容旧版 `ERDAI_PATCH_SIDECAR_URL` / `ERDAI_LOCAL_SEMANTIC_KEY`）：

```env
NISOO_SENSE_URL=http://nisoo-sense:8092
NISOO_SENSE_KEY=与上面一致的密钥
```

### 2. 本机 Ollama 一键运行 1 个离线 `Nisoo-Chat`（4B / 14B 二选一）

```bash
# 6 GB 显存 / 轻薄本选 4B：
ollama create nisoo-chat-4b -f models/nisoo-models-v1/Modelfile.nisoo-chat-4b

# 12 GB+ 显存 / 16 GB+ Mac 选 14B：
ollama create nisoo-chat-14b -f models/nisoo-models-v1/Modelfile.nisoo-chat-14b
```

在 Nisoo 客户端进入 **「模型 → 自动调度 → 进阶可选：Nisoo-Models 本地自研模型套件」** 点 **「探测本机 Nisoo-Models」**，或在 **「填 Key 极速接入」** 中直接点 **「Nisoo 离线」** 即可 0 Key 开聊。

---

## 三、内部精度与许可清单

全部底座均采用 **Apache 2.0 / MIT** 开源许可并完成去私有角色脱敏，精确 SHA-256 与 OOD 盲测指标统一维护于 [`models/nisoo-models-v1/manifest.json`](../models/nisoo-models-v1/manifest.json) 与 Model Card [`models/nisoo-models-v1/README.md`](../models/nisoo-models-v1/README.md)。
