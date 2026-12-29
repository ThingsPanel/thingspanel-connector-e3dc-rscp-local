# P011 技术验收记录 / Acceptance

更新时间：2026-12-29（UTC）。范围：E3/DC S10 兼容单设备的免费基础计量监测（grid、pv、battery 三独立用途），仅使用物主明确授权的本地普通 USER 10 权限及固定只读请求，不含充电桩、任何设备写入或储能调度。第一方 Apache-2.0 及第三方原始许可见 [LICENSE_SCOPE.md](../LICENSE_SCOPE.md)、[NOTICE](../NOTICE)；当前普通用户 RSCP 范围/事实依据见 [owner-meter-release-review.md](owner-meter-release-review.md)。原厂资料和独立 MIT 协议参考不代表对所有型号、固件或硬件的原厂认证。

## 验收分层

| 层级 | 结论 | 实际范围 |
|---|---|---|
| 单元及本地合成线协议 | 通过 | 加密本地 TCP、分片响应、认证失败、CRC/类型/身份/SOC 范围、零值、SDK 回调及 MQTT；命令见 [test-results.txt](test-results.txt)。 |
| 原版 ThingsPanel 1.4.10 源码构建平台 | 通过 | Linux AMD64，专用隔离栈，实际租户安装/发现/绑定/当前与历史/在线离线/恢复/解绑及独立合成设备审计；见 52417986768。 |
| 双架构原始候选镜像 | 通过 | 原始 AMD64/ARM64 镜像的不可变 registry index/child/config、ELF、用户权限及许可证原件独立复验；见 52421101768。 |
| 双架构公开匿名下载及安装档案预检 | 通过 | 两架构原始指定镜像的匿名下载、全部层/diffID、字节、原版 metadata、classic/containerd 条目；见 52422134303。不是正式签名或默认目录发布。 |
| 原版 1.4.10 确切候选镜像平台 | 通过 | Linux AMD64，未经重建的候选镜像和真实平台 API；使用独立一次性实验签名目录及合成设备；见 52421872604。 |
| 正式签名默认目录安装 | 单独验收 | 本记录未证明；正式默认路径须独立验证。 |
| 物理设备及全固件范围 | 未测试 | 不承诺其他型号或设备固件。 |

所有平台试验使用唯一临时隔离 Linux Docker 栈、无真实厂家请求或设备凭据；官方 v1.4.10 installer tag/commit `a2c8b50b8caea78b704056494ee2a0445151c03b`（前端 v1.4.10，backend/encore/broker v1.4.9），原版 AMD64 Agent 二进制 SHA-256 `baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656` 来源正式 plugin-connectors-v1.0.2。实验签名密钥不用于生产，也不是正式目录安装凭证。

## 实际 CI 记录（不可变源/回执）

1. [52416152680 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52416152680) 原公开 source `a05555a08702f75c57126442d85b926b8a031ac3`，实际平台步骤通过但最终独立审计失败；故整体 FAIL。负例接入点未保存时，平台先按租户接入点检查而未将坏密码发至合成设备，不能证明加密线拒绝。原始 evidence SHA-256 `629b29203294fa890bf6bbf1d8eac3c756c14b890b2116cc88321937c7f98181`。修正仅测试：正常保存负例接入点、发现失败并最终删除，无业务镜像/协议改动。
2. [52417986768 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52417986768) SUCCESS，source `6bfd32a8966b802ea9077ce099a17da133769e39`；实际合并 `b21aec942fcf79e230434d751dc51767570a8187`，其树与验收分支相同（生产候选构建源）。Artifact `18101611724`，ZIP SHA-256 `0fa809e9825620e03c51f44620a145d2a490d29dbb91ae27eb2fe719d1f98e45`，acceptance `1e8a08a9d4fefda14ca502e3ba9587bfc682be46d2b29ff9560275a71f789cf1`。
3. [52420125792 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52420125792) 原始构建工作流 `3f3618affa70130f8ceabf6c85dba7887ca0221e`，生产构建源 `b21aec942fcf79e230434d751dc51767570a8187`。实际双架构构建及候选 push 步骤成功，但独立验证 FAIL：错误比较 Go 1.22.12 构建工具链原始 LICENSE 与另存新版参考 LICENSE。两者均已在原镜像保留。原失败日志 SHA-256 `b2923f10cb8de58875d12c800f60d07fa33cc84df0b3fd25792d26cc7f91f389`。未重新构建、未修改原镜像；单独更正只读验证（分别校验两个版本的原始 notice）。
4. [52421101768 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52421101768) SUCCESS，read-only verifier `f474e9e13698878f9b858f734c675f08e4773213`，两架构实际镜像/原件验证通过；无重新构建、push 或改 tag。Artifact `18102233820`，ZIP SHA-256 `e97c1cad378f76f505f32d84b5ba77c934fbd92974dc3a67090fd4c81d99ba75`，candidate-evidence `fff65413c6cf6da54315d26836dc394ebc6d18858dbcfbe2d6132f157b2fce19`。
5. [52422134303 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52422134303) SUCCESS，anonymous exporter `adf0471ef985ae678040eb365eed9b07cf04a495`，匿名下载真实 registry bytes（无 registry 登录凭据），按原版工具预检两架构档案，未签名或公开目录。Artifact `18103226871`，ZIP SHA-256 `2c601c575abf06ec631ad02bc6276142202105b5a38f2e0790e5afc303ba7af3`，archive preflight `d06e168f1e9265f1879bf56c01afde1dbc77ac0c896614bd9a357d2df5fab4eb`。
6. [52421872604 attempt 1](https://github.com/ThingsPanel/thingspanel-connector-e3dc-rscp-local/actions/runs/52421872604) SUCCESS，test-only harness `bfee41a00389d7827e45c05774057ce61668ca1b`，实际拉取并安装确切 AMD64 candidate；没有重建 connector 镜像。Artifact `18102563561`，ZIP SHA-256 `cc8be7f4e740ae20c624f4940410d8a3072c05f16ffb59156c5ec0cc7dc1deec`，acceptance `401b14fd32ae262e8b3f26e8885def4ff5ce4d94386238df050075c5e29cba11`。

## 确切原始镜像与归档

公开候选镜像 `ghcr.io/thingspanel/thingspanel-connector-e3dc-rscp-local@sha256:7221c0042f616b7de673dec44e3e0b44bfa521e033906bbf28017697b8243b9f`（非正式发布 tag）。

| 架构 | Child manifest SHA-256 | Config SHA-256 | /app SHA-256 |
|---|---|---|---|
| AMD64 | `f5978f2054acda927fcc1b5148b558e3fba1192599505b86fffb290b231d6846` | `25d965dd0da7f95fd562dd21a1fb84624847dc744ad0ec5cc49b6683184a2f2b` | `f907cb2e8e40d4fc10514597ba2f6eb282414909f1ce4e9636fd086d276a2295` |
| ARM64 | `8da3a13727795da0ae04e1da420788ed0712b79de6bc594430f548b385f909d5` | `f684914890ce8dad0fc3b58370d90b3e305f294b72b7f96fb358d0dabe64035e` | `d5b06c984125bfa253afcd7507a3569b4d3307d27615d07b2aab95c3ffbb79ac` |

- `e3dc-rscp-local-image-linux-amd64.tar`: SHA-256 `cd6bd425930a6bc04bd1d974a1e615f57ae1264be1e0e134d495927428520cac`，6,604,800 bytes。
- `e3dc-rscp-local-image-linux-arm64.tar`: SHA-256 `4fca3a89cabab30be1c83624b9a8d089c2a3d53dc39718a5d6bd346f444f056b`，6,860,800 bytes。
- 全部第一方 notice、12 个第三方归档文件和实际 Go 1.22.12 LICENSE/PATENTS 保留并逐字节验证；两个 ELF 架构、非 root UID:GID `65534:65534`、`/app` 及原始配置校验通过。

## 确切候选平台结果

- 实际 install API version `1.0.0` enabled，Agent activation ledger started=true/revoked=false；缺失或非法 CIDR（/0）不启用，正常 PUT 操作批准单独模拟设备 `/32` 后成功；运行容器不可写 rootfs、无额外 capabilities、非 root，绑定刷新 10s。
- 三用途独立发现、绑定、当前值、历史及在线，非 USER 权限、坏 CRC、错误 serial 均离线且已有当前/历史不变；恢复真零值正常。独立租户 vouchers；外租户读取拒绝。解绑后无后续模拟轮询。
- 独立加密模拟器审核真实收发固定请求序列，坏密码和高权限认证均在设备身份/计量读取前关闭，不出现额外/未授权请求。
- ARM64 镜像和归档原始字节验证通过，不宣称已在 ARM64 上做真实全平台/真机验收。本记录不声明正式默认签名发布或市场审批成功。
