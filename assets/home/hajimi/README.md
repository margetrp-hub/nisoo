# 哈吉米家园手办模型

nisoo 家园（home）里哈吉米的 3D 手办形象资产。

## 文件

- `hajimi-figure.glb` — 处理版模型（663KB，Draco 压缩），家园运行时用这个。
- `hajimi-ref.jpg` — 生成用的 Q 版参考图（紫蓝渐变发、猫耳、星星发夹、异色瞳右紫左琥珀、雀斑、虎牙）。

## 来源

2026-12-28 用 Meshy 免费图生 3D（image-to-3d）由参考图生成，免费积分生成，未付费。
原始模型 25.5MB / 590,408 面，未进仓库（体积过大）；处理版由原始版经 glTF-Transform
weld + simplify（约 4.3 万面）+ 贴图 2048→1024 JPEG + metallic 置 0（避免手机上变黑）
+ Draco 压缩得到。原始版如需重处理，重新在 Meshy 工作区下载或用参考图再生成。

## 限制（重要）

- **无骨骼**：单体静态网格，没有 rig，手臂是模型自带姿势，不能单独动。
- 家园九状态（工作/思考/聊天/通话/休息/庆祝/睡觉/发呆/离线）靠整体姿态变换 +
  顶点着色器柔性弯曲近似（坐下腿弯、思考歪头、睡觉躺床、庆祝蹦跳），不是骨骼动画。
- 模型没有小腿、单眼 wink，站立时微微漂浮是预期效果。
- 后续若要真骨骼动画，需走自动绑骨（如 SkinTokens / Mixamo 类管线）或美术手工绑骨，
  再替换本文件并改家园状态驱动方式。

## 存储形式说明

本分支经 GitHub 连接器推送，连接器只接受 UTF-8 文本，推不了二进制，
所以模型和参考图以 base64 文本存放（`*.b64`）。还原：

```sh
cd assets/home/hajimi
base64 -d hajimi-figure.glb.b64 > hajimi-figure.glb
base64 -d hajimi-ref.jpg.b64 > hajimi-ref.jpg
sha256sum hajimi-figure.glb
# 应为 1c5111a6337b029cd9ff1c143d5b097546f47e1882d6c4cb879740f542ee40e1
```

合并前建议在本地把还原出的真 GLB/JPG 直接提交、删掉 .b64，
与仓库里已有 `go/webui/public/models/homestead/*.glb` 的存法一致。
