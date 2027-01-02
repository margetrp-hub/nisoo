# Nisoo 自托管 E2E 盲中继（Cloudflare Workers）

用于**离开局域网后**让手机远程连接桌面端 Nisoo 接收待确认审批和对话。

- **零知识设计**：中继只根据 `sha256(routingToken)` 转发密文帧，永远看不到配对密钥 `connectCode` 与任何明文内容（端到端加密由桌面与手机之间的 P-256 ECDH + HKDF-SHA256 + AES-256-GCM 保证）。
- **局域网优先**：手机与电脑在同一 Wi-Fi 时自动走局域网直连 `/ws/mobile-relay/e2e`，无需经过中继。

## 快速部署

1. 在本目录创建 `wrangler.jsonc` 绑定 Durable Object `NISOO_RELAY_ROOM`（类名为 `NisooRelayRoom`，入口为 `worker.mjs`）。
2. 执行 `npx wrangler deploy`。
3. 将得到的 `wss://<your-worker>.workers.dev` 填入桌面端「设置 → 云端与设备 → 手机扫码配对」的中继地址栏即可。
