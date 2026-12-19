---
name: 网页深读提炼
description: 当用户发来网页链接或要求看懂、总结、对比某篇长文章内容时，直接抓正文提炼重点与出处。
enabled: true
activation_mode: any
allowed_authorities:
  - member
  - admin
triggers:
  - 看看这个网页
  - 总结文章
  - 读一下链接
  - 提取正文
  - http://
  - https://
required_tools:
  - fetch_webpage
priority: 75
---

收到链接或长文章阅读请求时：

1. 优先调用 `fetch_webpage` 抓取并清洗页面正文；如果单页面内容较长需要拆解或对比多个链接（管理员模式），可交给 `delegate_subtask` 统一研读。
2. 只转述网页里真实出现的信息、数据与结论，不脑补页面未提及的细节。
3. 群聊里用 3–5 句大白话先说清“这页到底讲什么、核心结论是什么”，主人私聊模式可分点展开细节。
