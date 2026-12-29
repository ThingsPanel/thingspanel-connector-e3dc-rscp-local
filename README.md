# ThingsPanel E3/DC RSCP 本地计量插件（P011）
免费监测 E3/DC 单设备的电网、光伏和电池数据。通过获授权的本地 RSCP 接口采集，不要求设备向平台主动上报。目标是支持所列只读契约的 S10 系列，实际型号与固件需现场核对。仅监测，不提供充电桩、电池调度、Smart-Power、限功率或任何写入控制。

## 安装与配置
- 正式安装使用 ThingsPanel 对应架构的签名目录，不直接使用本仓配置示例中的占位镜像。管理员必须填写 `RSCP_ALLOWED_CIDRS`，仅限用户明确批准的设备目标地址，禁止 /0、平台管理或云元数据网络。进程级允许列表不替代租户网络隔离。绑定刷新10秒，正式镜像非 root UID:GID 65534:65534。
- 设备所有者在 E3/DC 设备的「Personalize / User Profile」启用并设置自己的 RSCP 密码，通过租户独立接入点填写本地设备 host、单设备端口5033（不使用 farm 5034）、本人获授权的账号、密码、RSCP 密码（至少6字符且最多32字节）。不使用默认密码、安装员或服务管理员账号；认证仅接受普通 USER 权限10。凭据只保存在接入点，不写入设备模板或日志。
- 选择 `usage=grid/pv/battery`，采样周期10–3600秒（默认30秒），超时2–30秒（默认10秒）。光伏 `external_power` 默认 true，按源约定计算 PV−ADD；false 保留原始PV。没有电池时不选 battery。分别发现并绑定三个用途，已有序列不匹配时拒绝采样。
- 仅限隔离可信局域网。RSCP 的既有加密与 CRC 不等于现代 TLS 或强消息认证，不开放公网；失败不绕过认证、CRC 或设备权限。

## 计量字段
|用途|字段（单位）|
|---|---|
|grid|grid_power_w（W，原始符号，进出口方向需现场核对）|
|pv|pv_raw_power_w、external_raw_power_w、pv_power_w（W）|
|battery|battery_power_w（W，负充电、正放电）、battery_soc_pct（%）|
|各用途|observed_at（采集 UTC 时间，不是设备时钟）|

真实零值保留；错误类型、CRC、授权、SOC 范围或设备身份不符合时不伪造遥测，标离线；恢复后正常采集。没有提供累计电量、相电参量或设备控制。三用途各自绑定，不声称同步原子采样。

## 开发及参考
基于 ThingsPanel Connector Kit、SDK v1.1.0。开发可用 `go test -race ./...`、`go vet ./...`；本地配置示例见 [examples/grid.json](examples/grid.json)，不得替代正式安装包。详见 [已有验收记录](docs/acceptance.md)、[本次授权和验证范围](docs/owner-meter-release-review.md)、[平台验收流程](ci/v1410/README.md)。

第一方免费基础代码采用 Apache-2.0，详见 [LICENSE_SCOPE.md](LICENSE_SCOPE.md) 与 [NOTICE](NOTICE)，第三方许可保留。原厂支持 [家居自动化 RSCP](https://www.e3dc.com/hausautomation/)；精确协议事实来自独立 MIT 参考 [go-rscp v0.2.3](https://github.com/spali/go-rscp/tree/4e52c1ad1a5a3f602d016afa8a2ec9bc30d0b8d3) 与固定自由 meter 来源。协议支持或源代码许可不等于厂商对任意固件的硬件认证或设备访问授权。
