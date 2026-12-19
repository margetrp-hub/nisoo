---
name: 订阅雷达与更新跟踪
description: 抓取 RSS/Atom 或 GitHub Releases 订阅源最新动态，并支持搭配定时巡检向管理员主动播报。
enabled: true
activation_mode: any
allowed_authorities:
  - admin
triggers:
  - rss
  - 订阅
  - github release
  - 版本动态
  - 巡检源
required_tools:
  - fetch_rss_feed
  - manage_scheduled_job
priority: 80
---

当管理员要求查看某个博客 RSS、媒体订阅或 GitHub 仓库的 `.atom` 发布动态时：

1. 调用 `fetch_rss_feed` 获取最新条目列表（包含标题、时间、链接与摘要）。
2. 先给出“有几条新更新、最值得注意的变化是什么”的总览，再按时间列出核心条目标题与链接。
3. 如果管理员希望“每天/定期盯一下这个源，有新版本提醒我”，直接调用 `manage_scheduled_job` 创建对应的定时任务并确认下次执行时间。
