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
| `POST /api/v1/partners/dispatch` | 派一单：`{goal, context?, partnerId?, capability?, personaId?, stream?}` |
| `POST /api/v1/partners/dispatch/batch` | 并行派多单：`{tasks:[…]}`，并发执行不串行排队 |
| `POST /api/v1/partners/decide` | 决策门：`{delegationId, decision: approve\|reject, note?}` |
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
