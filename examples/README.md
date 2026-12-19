# Nisoo 配置分层快速入门

Nisoo 的配置不是一张“大提示词”。运行时按四层合并，越靠前的层级优先级越高：

完整契约可由 Core 读取：`GET /api/v1/config/layers`。它返回每层的责任、存储位置、实际消费点和覆盖关系，适合 WebUI、部署脚本或第三方开源面板直接使用；不要根据页面名称猜测字段归属。

| 层级 | 负责什么 | 后台/API 入口 | 能不能被角色覆盖 |
| --- | --- | --- | --- |
| 公共配置 | 安全边界、能力开关、知识注入、全局回复上限 | `系统 → 运行配置` / `/api/v1/runtime/config` | 不能放宽 |
| 公共策略 | 默认模型路由、工具目录、媒体与群聊策略 | `模型 → 自动调度` / `渠道 → 群聊策略` / `/api/v1/agent-policy-templates` | 实例只能收紧 |
| 角色配置 | 名称、外观、性格、世界观、世界书、样本 | `角色 → 角色卡` / `/api/v1/personas` | 不改变 Core 安全 |
| 角色策略 | 主动参与、联网触发、搜索表达、角色模型覆盖 | `角色 → 角色卡（进阶区：运行档案）` / `/api/v1/personas/runtime-profiles` | 只能在公共上限内生效 |

实例层在 `渠道 → 机器人` 单独配置：实例配置负责账号、连接器（支持 `discord`、`feishu`、`telegram`、`aiocqhttp`、`qq_official`、`qq_official_webhook`、`webchat`）、路由和记忆命名空间；实例策略负责模板与当前实例 overrides。它们不会修改角色卡，也不会污染另一实例的记忆。

### 合并规则

公共层先提供默认值，角色层再覆盖同名且已填写的字段，实例层最后覆盖。空字段继续继承，不会因为表单未填写而清空上层值。安全边界、管理员权限和媒体硬上限不能由角色或普通实例放宽。

开源接入方只需要实现三件事：读取 `/api/v1/config/layers` 展示分层；按 `precedence` 合并可覆盖字段；把密钥留在服务端环境变量中，仅提交 `credentialRef`。

推荐的第一次配置顺序：

1. 先在 `系统 → 凭据` 与 `安全 → 内容边界` 确认凭据与公共安全边界。
2. 在 `模型 → 供应商` 配置供应商连接（支持原生 `google_gemini` 或 OpenAI 兼容中转站）和自动调度策略。
3. 在 `角色 → 角色卡` 创建、导入（支持 `Nisoo Pack v1` 与 CCv3）并完善角色卡、外观与声音。
4. 在 `渠道 → 机器人` 创建实例，绑定角色、策略模板和渠道连接。

## 搜索策略示例

`searchMode=explicit_only` 不是关闭搜索。它表示只有“帮我查、搜索、网上看看、给出处”等明确意图才搜索，避免陪伴型角色把每句闲聊都变成百科问答。

`searchReplyStyle=natural` 表示搜索结果只作为角色的内部参考，最终仍由当前角色用自己的口吻归纳；不会直接把标题、来源列表和 URL 丢进群里。

示例文件：

- `roles/doubao.runtime.json`：豆包低频自然接话示例，初次参与基准 18%、回复后基准 36%；仍允许明确搜索和 OPS 查询。
- `roles/xiaoman.runtime.json`：陪伴型角色，默认不主动搜索，被明确要求时才查，并用真人口吻归纳。

这些文件只包含可公开的配置，不包含账号、密码、API Key 或环境变量值。

示例不会在升级时自动覆盖已有配置。已有实例应在 `渠道 → 机器人` 的实例覆盖中明确选择 `participationMode=social` 并填写两项概率；旧的 `addressed_only` 会在抽样前拒绝主动参与。保留全局冷却、忙碌屏蔽、回复密度和模型判断，基准概率不等于实际回复率；主动接话由新群消息触发，不是无人发言时定时发消息。

## 从源码启动

1. 复制 `runtime.env.example` 为服务器上的 `runtime.env`，只在服务器填写令牌和 `credentialRef` 对应的环境变量。
2. 启动 Core 后打开 Nisoo 控制台（`/control`，收敛后的 5 组 10 页导航，支持简单层 6 页 ↔ 专业层 10 页切换），先配置模型供应商，再按需创建策略模板与机器人实例。
3. 用 `GET /api/v1/config/layers` 检查自定义前端或客户端是否跟随当前分层契约。

不要把 `runtime.env`、SQLite 数据库、媒体目录或真实账号会话提交到公开仓库。

## 示例 `SKILL.md` 能力与说话风格包

将 `examples/skills/` 下任意子目录复制到运行目录 `data/skills/` 即可免重启热加载：

- 实用任务技能：
  - [`skills/daily-briefing/SKILL.md`](./skills/daily-briefing/SKILL.md)：每日早报/巡检简报 + 定时任务联动（仅管理员）
  - [`skills/webpage-digest/SKILL.md`](./skills/webpage-digest/SKILL.md)：网页链接深读与正文去噪提炼
  - [`skills/rss-radar/SKILL.md`](./skills/rss-radar/SKILL.md)：RSS/Atom/GitHub Releases 订阅动态抓取
  - [`skills/mcp-finder/SKILL.md`](./skills/mcp-finder/SKILL.md)：开源 MCP 自动发现、安全审查与白名单最小权限同步（`sync_tools`）
- 拟人说话风格包（也可直接在 Nisoo 控制台「角色 → 角色卡（进阶区：性格与样本）」或私聊调用 `manage_reply_style` 一键常驻切换）：
  - [`skills/style-lively-natural/SKILL.md`](./skills/style-lively-natural/SKILL.md)：灵动活人感 · 会接话的小聪明（先给真实情绪反应、短句有呼吸感、去客服汇报味）
  - [`skills/style-gentle-healing/SKILL.md`](./skills/style-gentle-healing/SKILL.md)：温柔治愈 · 细腻陪伴感（情绪比道理先到场、去爹味说教）
  - [`skills/style-playful-tsundere/SKILL.md`](./skills/style-playful-tsundere/SKILL.md)：嘴硬心软 · 傲娇小辣椒（轻嫌弃快帮忙、护短有分寸）
  - [`skills/style-witty-bestie/SKILL.md`](./skills/style-witty-bestie/SKILL.md)：毒舌损友 · 接梗搭子（反应快、精准吐槽不真伤人）
  - [`skills/style-cool-senpai/SKILL.md`](./skills/style-cool-senpai/SKILL.md)：清冷酷飒 · 高情商学姐（省字直给、淡定靠谱托底）
  - [`skills/style-sweet-energetic/SKILL.md`](./skills/style-sweet-energetic/SKILL.md)：元气直球 · 小太阳甜妹（鲜活明快、真心夸人不油腻）
