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
| `GET /api/v1/partners/ledger` | 台账：谁干的、状态、耗时、用量、每次尝试（含改派） |

选伙伴规则（可解释，响应里带 `selectionWhy`）：
手动指定优先；否则能力匹配优先，其次在途最少，最后注册顺序。
首选失败自动改派下一位，每次尝试都记台账。
流式走 bot2api 的 SSE（`stream:true`），nisoo 聚合后回完整结果与 chunk 数。
用量：bot2api 返回 `usage` 则记账；网页通道默认 usage 为估算/0 时如实记录，不编造额度。

台账复用 `swarm_delegations` 表：状态映射
`awaiting_decision → waiting_human`、`approved → completed`、`rejected → cancelled`
（该表有 CHECK 约束），耗时/用量/尝试明细以 JSON 存 `result_summary`。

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

- 五个伙伴接口全部走管理面鉴权：`GET partners/ledger` 已加入敏感读清单，
  写接口（dispatch/batch/decide）本来就要求 admin token；无鉴权一律 401。
- 伙伴凭证（注册表里任一伙伴的 API Key 以 Bearer/x-api-key 呈现）调用
  decide 直接 403——伙伴永远不能批准自己的活。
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
