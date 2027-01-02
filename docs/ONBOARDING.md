# 入住层（低摩擦入住 + 记忆导入 + 本地私密）

新用户不该先过槽位墙。入住只有三件事：给她一个脑子、把以前的记忆带过来、
建第一个房间。后端接口都在管理面（admin token），响应走 `{data: …}` 信封。

## 1. 给她一个脑子（三选一）

`GET /api/v1/onboarding/status`（敏感读，需 admin）返回真实状态，不编造：

```json
{"hasLocalBrain":false,"hasKey":false,"hasPartners":true,"partnerCount":1,
 "readyToChat":true,"readyForRoom":true,"herModelReady":false,
 "localSemantic":false,"memoryCount":0,"roomCount":0,"defaultLeadId":"persona",
 "steps":[{"id":"brain","title":"给她一个脑子","done":true,"hint":"…","modes":["local","key","partner"]},
          {"id":"memory","title":"把以前的记忆带过来","done":false,"hint":"…"},
          {"id":"room","title":"建第一个房间","done":false,"hint":"…"}]}
```

判定口径（查真实配置，不探活、不猜）：

- `hasLocalBrain`：有启用的 chat 模型端点指向本机/局域网地址（Ollama 等）且凭据就绪。
- `hasKey`：有启用的远程 chat 端点且凭据就绪，或已设置模型 Key 环境变量。
- `hasPartners`：伙伴注册表非空（见 `PARTNER-DISPATCH.md`）。
- `readyToChat`：三者任一（能跟她聊，或能直达伙伴）；`herModelReady` 单独表示她自己的模型通道。
- `readyForRoom`：有伙伴可进房间。房间默认她当主（见下），没模型也能规则分配/只讨论，不假装智能。
- `localSemantic`：本地语义引擎是否已配置（patch sidecar + 密钥，或本地 embedding 连接）；是否健康看 `GET /api/v1/system/local-engines` 的探活，status 不探活以保持快。

`POST /api/v1/onboarding/choose` 三选一，复用现有 quick-setup，不做槽位墙：

| mode | 请求 | 行为 |
|---|---|---|
| `local` | `{mode:"local", apiBase?, model?}` | 配 Ollama 兼容本地端点（默认 `http://127.0.0.1:11434/v1`、`qwen2.5:7b`）。`apiBase` 必须是本机/局域网地址，远程地址直接 400——本地模式不许悄悄变上传。本机还没装 Ollama/没拉模型时配置先落地，装好即通（响应 `note` 明说）。 |
| `key` | `{mode:"key", providerPreset?, apiKey, apiBase?, model?}` | 走 quick-setup 预设（gemini/deepseek/siliconflow/dashscope/moonshot/openai/openrouter/custom，默认 openai）。Key 只存本机凭据机制（managed-credentials 文件），响应只回 `credentialRef`，永不回显 Key。 |
| `partner` | `{mode:"partner", partnerId?}` | 复用伙伴注册表校验（只有一个伙伴时可省略 `partnerId`）；注册表为空或 id 不在表内 400。不新存任何凭据。 |

选择只持久化 `{mode, partnerId, chosenAt}`（`integration_settings.onboarding_choice`），
status 里以 `choice` 回显；Key 不进这张表。原有 `POST /api/v1/quick-setup` 与
`/api/v1/quick-setup/test` 不变，前端可继续直用。

房间默认主：建房间（`POST /api/v1/partners/chats {kind:"group"|"room", memberIds}`）
未带 `leadId` 时默认 `leadId:"persona"`（她/本地脑子当主，理解意图、拆分、调度副，
或只讨论）。显式带伙伴 id 则伙伴当主；事后 `POST …/lead {leadId:""}` 清主回到广播。
存量无主房间不受影响，仍是广播。

## 2. 一键导入记忆

`POST /api/v1/memory/import`（admin；伙伴凭证冒充 403）：

```json
{"format":"chatgpt|claude|gemini|text","content":"导出文件文本或粘贴文本","personaId":"可选，默认当前角色"}
```

响应：`{imported, skipped, memories:[{title,content,category}], greeting, method:"rules"|"model", format, source, personaId, parsedMessages, note}`。
`greeting` 是她第一句话，会引用一条导入的记忆（「记得你说过…」）。

解析（只取用户自己的发言，助手回复永不作为用户事实导入）：

- **ChatGPT**：`conversations.json` 真解析——数组/单对象/`{conversations:[…]}`，
  读 `mapping` 节点的 `message.author.role=="user"` 与 `content.parts`，按 `create_time` 排序。
- **Claude**：导出真解析——`chat_messages` 里 `sender=="human"` 的 `text`（或 content 文本块）。
- **Gemini**：导出形状不统一，**容错解析**——Takeout MyActivity 的 `title:"Prompted …"`、
  对话 JSON 的 `messages/turns/contents [{role:"user",parts:[{text}]}]` 等常见形状递归识别；
  响应 `note` 明说容错、可能漏抽，抽不到时改用 `text` 粘贴。
- **text**：粘贴文本整段作为用户自述。

提炼与落库：

- 规则提炼抽用户自述偏好/事实句（含 我是/我叫/我住在/我喜欢/我不喜欢/记住/我的…是
  及英文等价句式），问题句、任务请求、超长句不抽；类目落既有
  `nickname|preference|routine|milestone|recent`，写入 `relationship_memories`，
  title/content 带来源标注「导入自 ChatGPT/Claude/Gemini/粘贴文本」。
- 去重：与她已有记忆（忽略来源后缀）及本次导入内重复的都跳过并计入 `skipped`；
  凭据形态句子（`scanPartnerBrief` 命中）跳过、永不落库。单次上限 100 条、请求体上限 16MB。
- **不外发**：解析与规则提炼全在本机进程内。模型提炼只在模型通道指向
  **回环地址**（真本地脑子）时才用，且提炼 prompt 先过 `scanPartnerBrief`，
  命中凭据就退回规则；远程模型通道永不参与导入。响应 `method` 如实标注
  `rules` 或 `model`。

## 3. 本地私密 + 账单透明

`GET /api/v1/privacy/status`（敏感读，需 admin）：
`{localFolders:[{path,purpose,upload:"never"}], rules:[人话规则], memoryLocal:true, memoryCount}`。
路径是真实路径：数据目录、本地数据库文件（关系记忆/房间会话/成长账本都在里面）、
伙伴房间工作区目录（`<dataDir>/partner-rooms/`）、本机凭据文件。

账本 `GET /api/v1/partners/ledger` 每行补：

- `usage`：`{promptTokens, completionTokens, totalTokens, byPartner:[{partnerId,model,…}]}`，
  从 `result_summary` 解析。派单、直达、群聊广播、房间任务 run、伙伴主计划/验收、
  她自己的模型意见/规划——所有调用路径回报的 usage 都落账（伙伴未回报则 `usage:null`）。
- `costEstimate` / `costCurrency` / `costNote`：只有本地 `model_endpoints` 有该模型
  唯一真实价格行时才按 tokens 估算；没有价格表、价格歧义、usage 为 0/缺失时
  `costEstimate:null` 并在 `costNote` 明说「未知，不编造」。响应另带 `totals`
  （总 tokens、已计价行数、已计价小计）。

## 短板（明说）

- Gemini 导入是容错解析，不是官方形状保证；特殊导出可能漏抽（有 `note` 标注，`text` 粘贴兜底）。
- 规则提炼只认自述句式，隐含偏好（从行为推断）不抽——宁可漏，不编造。
- 导入请求体上限 16MB、单次落库上限 100 条；超大导出需拆分/多次导入（去重保证不重复）。
- `local` 模式只配端点，不负责安装 Ollama/拉模型；status 的 `hasLocalBrain` 是
  「已配置」不是「探活健康」。
- 费用估算依赖本地价格表与伙伴回报的 usage；网页通道 usage 常为 0/估算，
  这类行费用显示未知，真实账单以伙伴/供应商为准。
