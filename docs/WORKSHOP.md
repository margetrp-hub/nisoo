# 创意工坊与内测角色包

伴侣侧的「创意工坊」包含角色、装扮、家居、导入和六维库。家居选中物品后回到当前角色的 3D 房间摆放。装扮按 ID 合并社区和预设皮肤，访问社区失败时仍可选择本地预设。角色扩展由当前连接的内核提供。各实例独立保存安装记录，切换到另一实例不会复制内容或聊天记录。

## 制作内测目录

在源码仓库外准备私有目录。使用 Python 3.10 或更高版本，在仓库根目录运行以下命令。

```powershell
python scripts/build-character-library.py --packs $packs --avatars $avatars --drive $csv --output $out
```

- `$packs` 每个文件命名为 `<personaId>.json`。脚本按固定 ID 和名字核对模型天团内测目录（`kmei`、`cmei`、`gmei`、`dafeiyu`、`hajimi`、`doubao`、`glm`、`qwen`、`grok`），保留来源摘要；并自动将非 Edge Neural 格式声线（如旧包中误填的 `una`/`eve`/`ara`）规范映射为标准 Edge Neural 声线 ID。新增角色要同步核对脚本的 `PREVIEW` 和内核的 `studioNames`。
- `$avatars` 同时支持两类形象包：7 槽位动态视频包 `<personaId>/states/<slot>.mp4`（`idle`、`talking`、`listening`、`thinking`、`working`、`happy`、`startup`），以及单张静态立绘包 `<personaId>/states/idle.{webp,png,jpg}`。每个文件最大 64 MiB。
- `$csv` 使用 UTF-8 的 Drive 清单，列名包括 `类别`、`路径角色线索（未认定）`、`本机匹配（训练库与旧头像）`、`MD5`。7 槽位动态视频包按角色、动作文件路径及摘要核验；静态立绘包核验图像魔数头与 SHA256 完整性。来源匹配不能证明使用授权。
- `$out` 存放私有 `inventory.json`、`catalog.json` 和以 `release.json` 的 SHA256 命名的不可变目录。每个目录包含一份 `schema=1` 的清单和对应媒体文件（`.mp4` 或 `idle.{webp,png,jpg}`）。清单内的 `pack` 沿用 Nisoo Pack v1，`states` 记录各媒体文件 SHA256。旧目录内容不一致时停止构建。全部角色通过后才替换目录索引。

## 分发与回退

1. 审核角色身份、内容授权及文本字段，尤其是提示词和对白。构建脚本选取人设、对白、特质、口吻和可选 Edge 声线，排除模型连接配置、技能和会话存档。内部内容独立保管，不随安装程序发布。
2. 将新版本目录完整复制到目标实例的 `<data-dir>/workshop/`，核对摘要，再在同一文件系统原子替换 `catalog.json`。`inventory.json` 可仅留在制作端。保留使用中的版本和可回退的上一版。摘要用于校验一致性，目录应从可信渠道预置。
3. 在工坊刷新角色列表，预览并安装。内核沿用管理鉴权，通过 `GET /api/v1/companion/persona-archetypes` 合并列表，`POST /api/v1/companion/workshop/character` 执行 `install`、`rollback`、`detach`。请求携带 `id`、`active`、`revision` 和 `action`，未安装时 `active` 为空，移除时 `revision` 为空。
4. 首次添加可以创建基础角色。已有兼容角色保留个人设置。更新和回退作用于工坊的对白、特质与动作层。用户上传的形象优先。移除扩展会保留基础角色和存档。回退依赖上一版目录，撤下目录前先处理仍在使用它的实例。

在 `go/` 运行 `go test -run TestStudioCharacterLifecycle .` 检查鉴权、版本冲突、损坏文件、回退和移除。桌面验收使用独立资料目录，确认重新启动后角色和动作可用，再模拟社区离线检查本地装扮。
