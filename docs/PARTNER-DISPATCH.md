# 伙伴派单（NISOO × bot2api 合流）

她是唯一入口：用户只跟陪伴角色说话派活，伙伴 Bot 在后台干活，结果由她汇总，
用户批准/打回后才记账落地。伙伴不绕过人设与记忆——派单简报由她组装，
伙伴只拿到这一单的任务与背景。

## 伙伴是什么

一个伙伴 = 一个 bot2api 兼容端点实例（baseUrl + model）。
bot2api 的 `model` 只选平台（如 `muse-spark`），账号在池内轮换，
无法用 model 指定某个具体 Muse；所以两个 Muse = 两个端点实例，
各自注册、各自鉴权，不把任何人的账号塞进别人的池子。

注册表（环境变量，二选一）：

- `NISOO_PARTNERS_JSON`：内联 JSON 数组
- `NISOO_PARTNERS_FILE`：JSON 文件路径
- 或单端点快捷方式：`NISOO_BOT2API_BASE_URL` + `NISOO_BOT2API_MODEL` + `NISOO_BOT2API_API_KEY`

```json
[
  {"id":"muse-a","name":"Muse A","baseUrl":"http://127.0.0.1:9101","model":"muse-spark",
   "apiKeyEnv":"NISOO_PARTNER_MUSE_A_KEY","capabilities":["code","test"]},
  {"id":"muse-b","name":"Muse B","baseUrl":"http://127.0.0.1:9102","model":"muse-spark",
   "capabilities":["research","review"]}
]
```

API Key 只从 `apiKeyEnv` 指名的环境变量读取，调用时带
`Authorization: Bearer …`（bot2api 同时接受 `x-api-key`），不落库、不回显、不打日志。

## 接口

| 接口 | 说明 |
|---|---|
| `GET /api/v1/partners` | 发现：逐个探活 `GET {baseUrl}/v1/models`，报告可用性与在途数 |
| `POST /api/v1/partners/dispatch` | 派一单：`{goal, context?, partnerId?, capability?, personaId?, stream?, mode?, idempotencyKey?}` |
| `POST /api/v1/partners/dispatch/batch` | 并行派多单：`{tasks:[…]}`，并发执行不串行排队 |
| `POST /api/v1/partners/decide` | 决策门：`{delegationId, decision: approve\|reject, note?, resultHash?}` |
| `GET /api/v1/partners/ledger` | 台账：谁干的、状态、耗时、用量（`usage`）、费用估算（`costEstimate`，无真实价格表为 null 不编造）、每次尝试（含改派）；另带 `totals` |
| `POST /api/v1/memory/import` | 一键导入记忆（见 `ONBOARDING.md`） |
| `GET /api/v1/onboarding/status` / `POST /api/v1/onboarding/choose` | 入住状态与三选一（本地/Key/伙伴，见 `ONBOARDING.md`） |
| `GET /api/v1/privacy/status` | 本地私密状态：真实数据路径 + 人话规则 |
| `GET /api/v1/partners/chats` | 会话/房间列表（见下「直达与房间」） |
| `POST /api/v1/partners/chats` | 建直达/房间：`{kind: direct\|group\|room, partnerId?, memberIds?, title?, personaId?, leadId?}` |
| `GET /api/v1/partners/chats/{id}` | 会话详情 + 全部消息 |
| `POST /api/v1/partners/chats/{id}/messages` | 发消息：`{content, personaId?}`，返回本轮新增全部消息 |
| `GET /api/v1/partners/chats/{id}/workspace` | 房间工作区文件列表 |
| `GET /api/v1/partners/chats/{id}/workspace/file?name=` | 读工作区单个文本文件 |
| `GET/POST /api/v1/partners/chats/{id}/tasks` | 任务看板列表 / 建卡 `{title, assigneeId?, detail?}` |
| `PATCH\|POST /api/v1/partners/chats/{id}/tasks/{taskId}` | 手动流转 `{status?, assigneeId?, title?, detail?}` |
| `POST /api/v1/partners/chats/{id}/tasks/{taskId}/run` | 触发负责人干活，汇报进房间流 |
| `POST /api/v1/partners/chats/{id}/lead` | 设/换/清主：`{leadId}`（成员 id、`persona` 或空字符串） |

选伙伴规则（可解释，响应里带 `selectionWhy`）：
手动指定优先；否则能力匹配优先，其次在途最少，最后注册顺序。
首选失败自动改派下一位，每次尝试都记台账。
流式走 bot2api 的 SSE（`stream:true`），nisoo 聚合后回完整结果与 chunk 数。
用量：bot2api 返回 `usage` 则记账；网页通道默认 usage 为估算/0 时如实记录，不编造额度。

台账复用 `swarm_delegations` 表：状态映射
`awaiting_decision → waiting_human`、`approved → completed`、`rejected → cancelled`
（该表有 CHECK 约束），耗时/用量/尝试明细以 JSON 存 `result_summary`。

## 直达与房间（群聊 + 单个直达 + 主）

派单之外，用户还有两种直接用 Bot 的方式。会话与消息持久化在本地 SQLite
（`partner_chat_sessions` / `partner_chat_messages`），刷新/重启都在。
所有响应走管理面统一的 `{data: …}` 信封。

chat 对象：`{id, kind, title, partnerId?, memberIds, leadId?, room?, createdAt, updatedAt, lastMessage?}`
（`lastMessage` 是最新消息首行截断字符串）。
message 对象：`{id, sessionId, role: user|partner|persona|system, authorId, authorName, content, createdAt}`。

### 单个直达（direct）

`POST chats {kind:"direct", partnerId}`：一个伙伴一个长期会话，重复建返回
已有会话（带历史消息），上下文连续。发消息时把多轮历史**原样**直调该伙伴，
没有派单简报包装、没有中间编排层，就是一对一。伙伴联系不上时落一条
`system` 消息说明，不裸露原始报错（错误细节只进服务端日志且不回显 URL）。

### 房间（group / room）

群聊升级为 room/空间形式：一个房间专做一个项目。建房
`{kind:"group"|"room", memberIds:[1-8 个注册表伙伴], title?, personaId?, leadId?}`；
两种 kind 等价，响应 `kind` 回 `"group"`（兼容），`room:{workspacePath}` 字段
标识房间。房间有：

- **工作区**：数据目录下 `partner-rooms/<id>/`，建房时创建，含 `README.md`
  与 `CONTEXT.md`；任务产物写 `task-<id>.md`。`GET …/workspace` 只列该目录
  普通文件 `{files:[{name,size,updatedAt}]}`；`GET …/workspace/file?name=`
  只读单个文本文件（限扩展名、限 256KB、防路径穿越与符号链接）。
- **任务看板**：`partner_room_tasks(id, room_id, title, assignee_id, status, detail, …)`，
  status 为 `todo|doing|done|blocked`。建卡默认 todo；`PATCH` 手动流转；
  `POST …/tasks/{taskId}/run` 触发负责人干活：`doing` → 带房间上下文 +
  工作区文件清单调伙伴 → 产物写工作区 → `done` 并往房间流发
  `【任务汇报】<任务名>` 消息（role partner，含全文）；失败 `blocked` +
  system 汇报。响应 `{chat, task, messages:[汇报]}`。
- **@ 单触发**：消息里 `@伙伴名` 或 `@partnerId`（可多个）只触发被点名者，
  绕过主；`@她`/`@persona` 不触发伙伴，她自己回一条。无 @ 且无主时保持
  原广播：并行调全体成员（带群聊 transcript，注明谁在群里），各存一条
  带名字回复，失败成员存 system 消息。建房未带 `leadId` 时默认她当主
  （`leadId:"persona"`，本地脑子）；清主（`leadId:""`）才回到广播，
  存量无主房间仍是广播。
- **她在场意见**：每轮群聊/房间（主调度轮含）最后她发一条 persona 意见。
  有可用模型通道（复用 companion 的 reasoning/chat 路由）则走模型读回复给
  看法；否则诚实模板汇总，标注「本地汇总，未接模型」，只引用各成员首行、
  提示字面一致/不一致，不编造。

### 主（lead）

房间可设主：`leadId` = 成员伙伴 id 或 `"persona"`（她），建房可带，
`POST …/lead {leadId}` 换主/清主（空字符串清除，回到广播），不丢上下文/
看板/工作区；校验主必须是成员或 persona。用户房间消息**默认给主**：

- **主是伙伴**：先调主理解意图，主按约定 JSON 回复三选一——
  `{"action":"answer"|"discuss","reply":…}` 自己答/只讨论（不调度，副不触发）；
  `{"action":"delegate","note":…,"plan":[{"title","assigneeId","detail"?}]}` 拆分。
  nisoo 解析计划 → 拆分计划进房间流（谁领哪件）→ 建看板卡（assignee=副，
  不能派给主自己）→ 并行 run 各副 → 副汇报进流 → 主验收汇总消息进流
  （再调主看副结果；调不通则模板汇总并标注「主未验收」）→ 她意见。
  解析失败诚实降级：主原话进流 + 她模板说明未拆分，不建卡、不编造计划。
- **主是她**：有模型通道走模型规划（同一 JSON 协议）；无模型不假装智能
  拆分——用户消息里有明确条目（分号/换行/编号，≥2 条）时按规则轮流分配
  给成员并标注「本地规则分配，未接模型」；否则只讨论不调度并说明原因，
  提示按条列出或 @ 伙伴或换伙伴当主。
- `@副` 绕过主直达；`@主`（或无 @）由主处理；同时 @ 主和副则按显式点名
  只触发被点名者。

### 自动沉淀（本地成长）

每轮直达/群聊/房间（含主调度、手动 run）完成后**自动**沉淀，用户不确认，
同轮只写一次：

- 成长账本：`swarm_delegations` 一条，`state=completed`，`goal`=用户消息
  截断，`result_summary` JSON 含 `kind/sessionId/conclusion（结论首行）/summary`
  及 `source:"partner_chat"`；本轮各调用（伙伴回复、任务 run、主计划/验收、
  她自己的模型意见/规划）回报的 token usage 一并落账
  （`usage:{promptTokens,completionTokens,totalTokens,byPartner:[…]}`），
  台账接口据此显示用量与费用估算（无真实价格表时费用为 null，不编造）。
- 关系记忆：`relationship_memories` 一条，`persona_id`=personaId 或默认
  `erdai`，`category=partner_chat`，title/content 含会话与结论，重要度低（2）。

边界：这是自动捕获/沉淀，**提炼、去重合并、衰减清理尚未做**（后续）；
当前靠低重要度 + 既有显著性衰减控制噪音，记忆治理（本地、可导出、可清除）
沿用既有记忆面。

### 安全（不放松）

- 新 GET 路径（chats 列表/详情/workspace/tasks）全部加入敏感读清单，
  需 admin token；POST/PATCH 本就需 admin。
- 伙伴凭证（注册表任一伙伴 Key）冒充用户建会话/发消息/建卡/run/换主一律
  403（同 decide 的第二道线）。
- 出站前 `scanPartnerBrief` 扫描用户消息 + 将外发的全部上下文（历史、
  transcript、任务简报、主计划细节），命中 fail-closed 400 只报类型，
  且不落库、不外发。注意：历史里若混入凭据形态文本，后续轮次会持续被拦，
  直到它滑出上下文窗口（最近 40 条）。
- baseUrl/重定向沿用 partnerRequest 硬化通道；失败汇报不回显原始报错与 URL。

## 调度规则（以 2026-12-28 五条线并行为例）

五条线（bot2api 测试、助手联调、smartx、3D 房间、NISOO）挤在一台机器一个入口，
是本功能要消灭的瓶颈。拆单原则：

1. **一单一个可判定目标**，带背景与验收口径，不把整条线打包成一单。
2. **按能力分**：代码/测试类给擅长执行的伙伴，调研/复核类给擅长审查的伙伴；
   执行者与复核者不是同一位（reviewer ≠ worker）。
3. **并行不抢**：无依赖的单子 batch 并发派给不同伙伴；同一伙伴在途多时，
   新单优先落到在途少的伙伴，而不是排队等。
4. **冲突裁决**：两单改同一批文件时后单等待或改派；结果冲突时由她汇总差异，
   交决策门由用户裁，不让伙伴互相覆盖。
5. **失败改派**：伙伴报错/超时自动改派下一位并记账；两次打回后停下来问用户，
   不无限重试烧额度。
6. **额度纪律**：优先花快到期的订阅额度；昂贵长任务留给对口伙伴；
   失败不静默切到付费 API（那是付两次钱）。

## 硬化（2026-12-28 真实伙伴审查后补齐）

审查指出三处硬伤，本节是落地状态；未落地的明确标「后续」。

### 1. 接口鉴权与职责分离

- 伙伴接口全部走管理面鉴权：`GET partners/ledger/chats…` 已加入敏感读清单，
  写接口（dispatch/batch/decide/chats 发消息/看板/换主）本来就要求 admin token；
  无鉴权一律 401。
- 伙伴凭证（注册表里任一伙伴的 API Key 以 Bearer/x-api-key 呈现）调用
  decide 直接 403——伙伴永远不能批准自己的活；冒充用户发消息/建卡/run 同样 403。
- 批准绑定 `delegationId + resultHash`：派单响应与台账都带结果的
  SHA-256 `resultHash`，decide 带上时校验，不匹配 409
  （`result_hash_mismatch`）；前端应回传派单时看到的 hash。
- 决策只能成功一次：条件 UPDATE 保证重复批准、批准后打回、并发批准
  只有一个成功，其余 409（`already_decided`）；不存在的 id 404。

### 2. 副作用隔离

- 默认 `mode:"propose"`：伙伴只产出结果文本/提案，nisoo 不因伙伴输出
  自动执行任何写操作；批准只是记账，落地动作由用户/后续流程决定。
  简报里也明示伙伴不要声称已执行写操作。
- `mode:"write"` 表示伙伴可能产生副作用：这类单**超时不自动改派**
  （超时≠未执行），进 `unknown` 状态（台账 `unknown_after_crash`）
  待人工核查；只读/提案单失败仍自动改派。
- `idempotencyKey` 防重复派单：同 key 重复/并发调用返回原单结果，
  不重复花额度（进程内去重；跨重启的持久幂等是后续项）。
- 后续（接口已预留 mode）：隔离 worktree/沙箱执行、文件租约锁、
  批准后按 diff hash 落地——涉及执行层改造，不在本批。

### 3. 上下文外发与身份

- 简报出站前扫描凭据形态（私钥、Bearer、api_key/password/cookie 赋值、
  sk-/m2a_/ghp_/AKIA/AIza/xox/JWT 等），命中 fail-closed 拒绝派单，
  只报类型不回显值。扫描是形态匹配，不是完备 DLP；字段级数据分级与
  外发清单确认是后续项。
- `baseUrl` 策略：公网只允许 HTTPS；明文 HTTP 仅限 loopback、私网、
  tailnet（100.64.0.0/10 与 *.ts.net）；URL 内嵌凭据拒绝。注册表加载时
  即校验，违规伙伴整体拒绝加载。
- 出站请求禁止跨主机重定向（Authorization 不跟随）、禁止 https→http
  降级、最多 5 跳。
- 伙伴输出按不可信数据处理：她汇总只引用结果首行、不新增动作，
  决策数据含 `resultHash` 供核对原文。
- 探活身份限制：`GET /v1/models` 只能证明端点活着且有该模型，
  不能证明池内是哪个账号、是否被替换；bot2api 无身份指纹接口，
  按账号钉选/指纹校验需 bot2api 侧新增能力（后续）。

## 真接两个 Muse 还差什么

- **用户自己的 Muse**：在其 bot2api 实例里用本人付费账号登录后，
  把该实例的 baseUrl + 模型注册为一个伙伴，Key 放环境变量即可。
  nisoo 不接触账号 cookie，只调 OpenAI 兼容接口。
- **同事的 Muse**：只能走同事本人同意的正规通道——同事在自己机器上
  运行自己的 bot2api 实例（或 Muse Network 连接/配对），
  由同事本人决定是否把端点与 Key 提供给 nisoo 注册为伙伴，
  并可随时撤销。禁止把同事账号导入用户自己的 bot2api 账号池。
- bot2api 侧若想在一个实例内区分多个 Muse 账号，需要新增
  「按账号钉选」的请求参数（当前 chat 只按平台轮换选号）；
  在那之前，多 Muse = 多端点实例。
