# HTTP 接口与会话

## 登录与会话

[服务端路由](../internal/server/server.go)以 `/api/session` 为入口. POST 登录, GET 查询状态, DELETE 登出. 写请求需要 `X-Capybara-Request: 1`. Cookie 使用 HttpOnly 和 SameSite=Strict, 有效期与 SQLite 中的会话一致.

状态中的 `system.wan.rate` 返回实时速率 (字节/秒), `system.wan.traffic` 返回当前 WAN 网络设备累计的 `download` 和 `upload` (字节). 接口断开或计数读取失败时省略对应字段. 计数归零时返回 0.

`internal/openwrt` 先确认本机 root 已设置密码, 再由 `http://127.0.0.1:80/ubus` 上的 rpcd 校验. 登录时仅借助 rpcd 校验密码. 后续请求通过卡皮巴拉的持久会话校验后, 用本机 ucode 和 ubus 查询设备状态.

SQLite 文件通过 `/etc/capybara/capybara.db` 访问, 安装后实际位于 `/opt/capybara/data/capybara.db`. 数据目录 (0700) 和数据库 (0600) 由 root 持有.

- 设备名, 时区, DNS 映射和当前运行状态以 OpenWrt 为准. `settings` 表保存卡皮巴拉自身的配置. `sessions` 表保存随机 Cookie 的摘要, 绑定当前 root 凭据的校验值, 最近访问和到期时间. root 密码由 OpenWrt 管理.
- 首次启动时会在一个事务中创建当前数据库结构 (版本 11). 已有的版本 10 数据库可直接使用, 保留原版本号和历史数据以便回滚. 遇到其他开发版本的数据库时, 服务会保留原文件并停止启动. 在调试环境中, 可先停止服务并另存数据库和同名伴随文件, 再启动服务创建空库. 新库需要重新登录.

### 会话续期与清理

- 每个会话从最后一次通过身份验证的请求开始计时, 默认连续闲置 3 天 (72 小时) 后过期. 状态页自动刷新等后台请求也会续期.
- 闲置超时支持 1 分钟至 72 小时的整秒值. 修改设置后, 新登录使用新值, 已登录的浏览器沿用原时长. 退出登录时删除当前会话. 修改 root 密码或锁定账号后, 原会话在下次访问时失效.
- 服务启动时, 登录时和服务运行期间每 15 分钟清理过期会话. 每次请求都会独立校验到期时间. 高频访问的时间戳合并写入 SQLite, 正常停服和升级前会保存最新记录. 突然断电时以最后一次写入为准, 可能提前最多 5 分钟过期.
- SQLite 可以读取但续期写入失败时, 已验证的会话仍可在原有效期内查询状态和日志等信息. 浏览器保留原 Cookie, 配置修改暂时返回 503. 所有浏览器共用重试间隔, 从 5 秒开始逐次翻倍, 最长 60 秒. 间隔结束后由下一次有效访问重试. 可在日志中查看会话续期告警和恢复记录.

## 多端同时编辑

提交时带上打开编辑器时读取的原值或版本. 服务端先处理待恢复的变更, 再在写锁或事务中核对当前配置. 客户端遇到版本冲突时重新读取配置, 等待用户确认后再提交.

- 设备别名, 主机名, 固定 IP, 拉黑状态, 限速和流量重置按 MAC 地址分别核对. 日常流量增长或其他设备的配置变动后, 当前编辑仍然有效.
- 双频 WiFi 的两个频段共用一个热点版本, 包括密码和访问权限. 连接设备数量变化时版本保持有效. 服务重启后需重新获取热点版本.
- 安装, 启动或修复流量统计服务前会再次核对服务状态. 需要的操作发生变化时, 客户端重新获取状态并等待确认.

## 系统配置与重启

- `GET /api/session/hostname` 返回运行名称 `hostname` 和已保存名称 `configured`. PUT 提交新名称 `hostname`, 并将读取的原值分别填入 `expectedHostname` 和 `expectedConfigured`. 409 表示结果待确认, 412 表示设备名已变化, 423 表示 OpenWrt 有待应用的系统配置.
- `GET /api/session/timezone` 返回时区名称和规则对应的 `revision`. PUT 提交 `zone` 和原 `revision`. HTTP 412 表示时区配置已变化.
- `GET /api/session/hosts` 返回自定义 DNS 记录和版本. PUT 提交 `hosts` 数组和原 `revision`. 每条记录包含 `name` 和 `ip`. HTTP 409 表示同名冲突, 412 表示列表已变化, 423 表示有待应用的 DHCP 修改.
- `GET /api/session/power-history` 查询开关机记录, `POST /api/session/reboot` 请求立即重启.

## 域名规则

[规则和订阅](network.md#设备管理与-dns)使用登录后的同源接口, POST 携带 `X-Capybara-Request: 1` 和 JSON. 旧的 `/api/session/hosts` 接口继续读写已启用的精确 IP 映射.

- `GET /api/session/dns-rules` 返回 `rules`, `revision`, `subscriptions`, `subscriptionsRevision`, `customRevision`, `presetRevision`, `running` 和可选的 `error`. 订阅按自定义在前, 预置在后的优先级排列. 订阅配置还可带 `count`, `ignored`, `updatedAt` (Unix 秒), `error`, `pending` 和 `updating`.
- 同路径 POST 的 `action` 为 `rules` 时提交自定义规则的 `revision` 和完整 `rules` 数组. 每条包含 `name`, `match` (exact, suffix, subdomains), `action` (map, block, allow), `ipv4`, `ipv6`, `remark`, `enabled`. 空地址和备注使用空字符串.
- `action` 为 `reorder` 时提交布尔值 `preset`, 该组完整有序的 `ids` 和 `revision`. 自定义订阅使用 `customRevision`, 预置订阅使用 `presetRevision`. 两组分别按 ID 序列校验版本, 组内靠前的来源优先匹配.
- 订阅保存, 删除和更新的 `revision` 填写原 `subscriptionsRevision`. `action` 为 `save` 时提交 `subscription` 对象, 包含 `id` (新增时空字符串), `name`, `url`, `format` (auto, domains, hosts, adguard, dnsmasq), `action`, `preset`, `target` (直连为空字符串), `enabled`, `updateHours` (0 手动, 1, 12 或 24). 预置项可修改最后三个字段.
- `action` 为 `delete` 或 `update` 时提交 `id`, 更新时空字符串表示全部已启用的订阅. 更新任务在后台执行, 通过 GET 查询进度和各来源的结果. 版本变化返回 412, 任务占用返回 423. 系统恢复任务 ID 为 `dns-rules`.
- `GET /api/session/dns-rules/lookup?name=ads.example.org` 返回 `action`, `source`, `name`, `ipv4`, `ipv6`. `default` 表示沿用默认解析路径.

## 加密 DNS

[DoH 接口](../internal/server/doh.go)要求同源请求和已登录的会话. POST 携带 `X-Capybara-Request: 1`, 提交最多 32 KiB 的 JSON 对象.

| 方法与路径 | 参数和返回值 |
| --- | --- |
| `GET /api/session/doh` | 返回 `revision`, `state`, `config` 和可选的 `health`. 首次配置默认选中全部 7 家[预设服务商](doh.md#选择服务商), DoH 处于停用状态, 故障回退默认开启. |
| `POST /api/session/doh/test` | 提交 `providers` 和可选的 `domain` (默认 `example.com`), 通过各自的请求出口测试候选服务商. 按提交顺序返回 `results`. 同时只能运行一组测试, 重复请求返回 HTTP 429. |
| `POST /api/session/doh/setup` | 提交 `action`, 打开编辑器时的 `revision` 和完整的 `config`. HTTP 202 表示后台任务已受理, 重复提交相同请求共享进度. |
| `GET /api/session/doh/setup` | 返回任务状态 `state` 和失败原因 `reason`. 状态为 `idle`, `running`, `success`, `failed` 或 `changed`. 收到 `changed` 后重新读取并确认. |

`action` 可选安装并启用 `install`, 保存或启用 `apply`, 修复并启用 `repair`, 停用并恢复原上游 `disable`. `config` 必填开关 `enabled`, 故障回退开关 `fallback`, 策略 `strategy` (自动选择 `auto`, 故障转移 `ordered`, 并发查询 `parallel`) 和有序的 `providers` 数组. 服务商限 1-8 个, 每项包含 `name`, HTTPS 地址 `url`, 引导 DNS 数组 `bootstrap` 和可选的 `target`.

`target` 缺省或为空字符串时直连, `bootstrap` 要求 1-4 个公网 DNS 地址. 选择代理时, `target` 提交已有订阅或分组的 ID, `bootstrap` 可传 `[]` 或保留直连地址. 服务端在代理锁内核对出口, 为各出口生成本机凭据. 代理服务不可用时返回 `proxy` 原因, 启用时发现出口已移除则返回 `changed`.

服务运行时 `state` 为 `running` (加密解析), `fallback` (使用系统 DNS, 查询可能以明文传输) 或 `failed` (加密上游不可用). `health` 提供最近检查时间 `checkedAt` 和状态切换时间 `changedAt` (Unix 秒), `results` 按服务商顺序返回延迟 `latencyMs` 和故障原因 `reason`. 配置操作中断后可在[系统恢复](#服务设置与恢复)中查看 `doh` 任务.

运行中的上游按计数可用性返回累计的 `queries` 和 `errors`. 优先使用 dnsmasq 的 `servers.bind`, 代理计数缺失时从本机代理 DNS 转发器读取. 旧监测脚本需要更新才能区分代理健康检查时, 顶层返回 `statsUpdate: true`. 用户确认后以当前 `revision` 和已保存的 `config` 提交 `repair`, 更新脚本并验证服务.

日志接口返回 `dns` 模块的故障, 回退和恢复事件. `dns.fallback` 表示切换至系统 DNS, `dns.upstream` 的 `failed` 和 `recovered` 分别表示加密解析失败和恢复.

## DNS 统计

`GET /api/session/dns-stats?range=7d` 返回域名规则与 DoH 共用的统计. 支持 `1d` (当天), `3d`, `7d` (默认), `30d` 和 `90d`, 均包含当天. 原来请求 `1h` 或 `24h` 的客户端可改用 `1d` 查看当天累计.

- `start` 为路由器当天零点的 RFC 3339 时间, 含时区偏移. `points` 按日期升序排列, 每天一个点. `step` 为 86400, `at` 为各天起点的 Unix 秒数, 夏令时切换时相邻起点的实际间隔随之变化.
- `rules`, `doh`, `upstream` 分别标记当天规则计数, 健康检查和上游计数是否有采样.
- `queries`, `blocked`, `mapped`, `allowed` 为设备查询, 本地拦截, 映射和显式放行量. `requests`, `failures` 为 DoH 上游查询和失败量. `checks`, `healthy`, `latencyMs`, `latencyCount` 为检查轮数, 成功轮数, 成功探测总毫秒数和次数. `fallbacks`, `fallbackSeconds` 为进入回退的次数和持续秒数.
- `sources` 按订阅 ID 或 `manual` 汇总拦截量. `hits` 按 `匹配方式:规则名` 汇总自定义规则命中, `subscriptionHits` 按订阅 ID 汇总全部命中. `live` 表示规则服务可用, `sampledAt` 为最近一次定时采样, `warning` 为可选的采样提示.
- `domains` 和 `devices` 分别返回所选范围内拦截量前 20 个域名及来源设备, 每项有 `name` 和估算的 `count`. `devices` 的 `name` 为来源 IP, 匹配到当前设备时可附带 `deviceName`, 优先使用别名, 其次使用主机名. 详见[统计口径](dns-runtime.md#dns-统计).
- 为旧客户端保留 `enhanced`, `revision` 和 `since`. `enhanced` 固定为 `true`, `revision` 为固定值, `since` 为所选范围第一天的零点.

此接口仅接受 GET, 需要登录会话和同源校验.

## 定时任务

[任务接口](../internal/server/tasks.go)统一使用 `/api/session/tasks` 前缀, 校验同源和当前登录会话. POST 提交 JSON 并携带 `X-Capybara-Request: 1`. 任务 ID 为 32 位小写十六进制字符串, 版本为 64 位小写十六进制字符串. 时间使用 Unix 秒.

| 方法与路径 | 参数和返回值 |
| --- | --- |
| `GET /api/session/tasks` | 返回 `time`, `timezone`, `interpreters` 和任务摘要数组 `tasks`. 已启用计划的 cron 异常时附带 `cronIssue` (`missing` 或 `stopped`). |
| `POST /detail` | 提交 `id`, 获取任务摘要和时区 `timezone`. 自定义任务附带完整脚本 `code`, 重启预设附带 `action: "reboot"`. |
| `POST /preview` | 提交 `plans`, 返回 `time`, `timezone` 和去重的接下来 3 次运行时间 `next`. |
| `POST /save` | 提交 `id`, `revision`, `timezone`, `name` 和 `plans`. 自定义脚本另传 `code`, `interpreter`, `timeout` (分钟), 重启预设另传 `action: "reboot"`. 新建时 ID 和版本均传空串, 编辑时保留任务类型. 返回保存的 `id`. |
| `POST /run` | 提交自定义脚本的 `id` 和 `revision`, 独立执行器登记后返回运行记录. 断线时先查历史再决定是否重新运行. |
| `POST /reboot` | 提交重启预设的 `id` 和 `revision`. 受理返回 202, 系统忙返回 423, 重复请求返回 429. 断线后通过会话状态核对重启结果. |
| `POST /delete` | 提交 `id`, 任务 `revision` 和打开删除确认框时的 `backupRevision`. 自动备份开启时取 `GET /backup` 的 `deleteRevision`, 同时登记对应远程删除. 关闭时传空串. 成功返回 204. |
| `POST /repair` | 提交 `id` 和 `revision`, 恢复已启用计划的 cron 服务, 成功返回 204. |
| `GET /backup` | 返回 [WebDAV 任务状态](#webdav-同步), 自动备份开启时另带 `deleteRevision`, 用于核对删除目标. |
| `POST /backup` | 提交 `action` (`enable`, `disable`, `sync`, `schedule`, `repair`) 和 `GET /backup` 的 `revision`. 仅 `schedule` 附带 `plan`. 返回当前状态, 后台上传期间轮询 GET. |
| `POST /remote` | 提交 `{}`, 返回 `tasks` 数组. 每项为[备份内容](webdav.md#定时任务备份)及 `local` (本机已有该 ID) 和单条远程 `revision`. |
| `POST /restore` | 提交 `id`, 已核对的远程 `revision` 和本机 `timezone`. 在本机按原 ID 新建任务, 全部计划关闭. 返回 `id`. |
| `POST /history` | 提交任务 `id` 获取最近 90 天的运行记录, 按运行编号 `id` 降序返回. 可选 `limit` 为 1 到 100, 默认 100. 翻页时传入上页末条记录的编号 `before`, 返回编号更小的记录. 提交 `{"id":""}` 汇总所有任务最近 30 条记录. |
| `POST /output` | 提交任务 `id` 和运行记录 `runId`, 返回合并输出 `output`. |

任务列表和详情通过 `action` 区分预设. 缺少 `/bin/ubus` 时重启预设带有 `missingAction: true`. 自定义脚本的 `interpreter` 可选 `sh`, `bash` 或 `python3`. 每条计划包含 `kind` (`step`, `hour`, `daily`, `week`, `month` 或 `cron`), 布尔值 `enabled` 和[五字段表达式](openwrt.md#任务和运行计划) `cron`. 仅手动运行可提交空数组.

备份设置版本, 删除目标版本和单条远程版本均为 32 位小写十六进制字符串. 远程列表与恢复均可在自动备份关闭时使用. 远程版本按当前目录和单条内容核对, 同一 ID 已存在时保留本机任务并返回 412. 任务备份重试与 WebDAV 同步共用 `rules-sync` 恢复入口.

HTTP 409 表示受管配置冲突, 412 表示任务, 备份目标或时区已变更, 423 表示任务正在运行或正在处理备份, 424 表示缺少所需的命令或服务. 发生冲突时重新读取最新配置, 核对后重新确认. 对应的系统恢复任务 ID 为 `tasks`.

## 设备管理

- `GET /api/session/devices` 返回 `devices` 数组. 每台设备提供 `mac`, `online`, `blocked`, `hostname`, `connection`, `interface`, `ssid` 和当前地址 `addresses`. 已设置别名时另带 `alias`, 有固定 IPv4 时另带 `fixedIp`. 在线设备排在前面, 离线设备按 `lastSeen` (最后确认在线的 Unix 秒数) 从近到远排列.
- 可选的顶层字段 `traffic7d` 按小写 MAC 返回近 7 个统计日的上传和下载合计字节数. 零值表示已确认无流量, 缺项表示该设备的统计暂不可用.
- `PUT /api/session/device-alias` 提交 `mac`, 新别名 `alias` 和列表原值 `expectedAlias` (未设置时传空字符串). 别名支持单行文本, 去除首尾空格后最多 64 个 Unicode 码点, 空字符串表示清除. HTTP 200 和 412 均返回 `mac` 与当前 `alias`, 412 需核对后重新确认. 404 表示首次设置时设备已移除, 424 表示该设备有待恢复的清理任务.
- 离线时 `addresses` 为空数组, `signal` 和 `connectedSeconds` 为 null. 最近的连接方式, 接口, WiFi 和频段沿用原字段, 上次地址通过 `lastAddresses` 提供. 只有配置的设备可省略 `lastSeen`. 有离线历史时, 顶层 `routerTime` 提供路由器当前时间和偏移, `timeZone` 提供已配置的时区名称. 优先按时区名称换算历史时间, 其次使用当前偏移或浏览器时间.
- 配置了[设备代理](#设备代理)时带有 `proxyConfigured: true`. 支持忘记的离线设备提供 `forgetRevision`, 覆盖该 MAC 的最后在线时间, 别名, 已设置的主机名, 固定 IP, 双向限速和代理. `POST /api/session/device-forget` 提交 `mac` 和 `revision` (原 `forgetRevision`). HTTP 204 表示清理完成, 412 表示设备已重连, 拉黑或配置有变, 422 表示需核对 OpenWrt 配置, 424 表示已记录待恢复的清理任务. 系统恢复页的任务 ID 为 `device-cleanup`.
- `/api/session/device-blocks` 的 GET 读取 WiFi 黑名单和备注, PUT 提交 `mac`, `expectedBlocked` 和 `blocked`. 拉黑时可附加 `note`, 解除时携带原备注 `expectedNote`. HTTP 412 返回最新名单供核对.
- `GET /api/session/device-hostname?mac=...` 读取设备的 `mac`, 已配置的 `hostname` 和 `revision`. 自动识别时 `hostname` 为空字符串. `PUT /api/session/device-hostname` 提交同一 MAC, 新主机名和原版本. HTTP 409 表示名称占用, 412 返回最新配置供重新确认, 422 表示需核对租约, 423 表示 DHCP 有暂存修改, 424 表示上次变更待恢复.
- `GET /api/session/device-ip?mac=...` 读取设备的 `mac`, 固定 IPv4 `ip`, `revision` 和可用网段 `subnets` (含 `cidr` 和 `gateway`). `PUT /api/session/device-ip` 提交 `mac`, `ip` 和原 `revision`. 空地址表示取消固定. HTTP 409 表示地址占用, 412 返回最新状态供核对, 416 表示当前网段无法使用该地址, 422 表示租约需在 LuCI 中核对, 423 表示有暂存修改, 424 表示上次变更待恢复.
- `/api/session/device-limits` 通过 GET 查询限速列表及生效状态. PUT 提交 `mac`, `upload`, `download` 和 `expected` 对象. `expected` 包含读取时该设备的 `upload` 和 `download`, 原来无限速时两项均填 0. 速率使用整数 Kbps. HTTP 412 表示原值已变化, 请重新读取并确认. HTTP 409 表示限速生效状态待确认, 由系统自动重试.

## 设备代理

[代理接口](../internal/server/proxy.go)要求同源请求和已登录的会话 Cookie. POST 另需 `X-Capybara-Request: 1`, 非浏览器客户端应携带与管理页面协议和主机一致的 `Origin`.

- `GET /api/session/proxy` 返回 `service`, `task`, `subscriptions`, `subscriptionOrderRevision`, `groups`, `groupOrderRevision`, `devices`, `rules`, `nodeDNS`, `programUpdateTarget` 和 `programUpdateRevision`. 订阅和分组分别按标签顺序返回, 各自的排序版本仅由对应的 ID 列表及顺序决定. 可选的 `rules.remarks` 以 `rules.direct` 或 `rules.proxy` 中的规范地址为键, 仅包含有备注的规则. 订阅地址与控制器口令仅保存在路由器. 时间使用 Unix 秒, 节点延迟使用毫秒, 流量和速率分别使用字节和字节每秒.
- `POST /api/session/proxy` 提交最多 256 KiB 的 JSON 对象, 包含 `action`, 对应资源的原 `revision` 和下表所列字段. 新建订阅或分组时省略 `id` 并传空字符串版本, 首次设置某个 MAC 也传空字符串版本.
- `POST /api/session/proxy/upload?revision=...` 携带 `service.packageRevision`, 以 `application/octet-stream` 原样提交 `service.downloadUrl` 对应的压缩包, `Content-Length` 为 `service.size`. 首次安装或同版本重装后启用, 升级时保留原启停状态.

| action | 版本来源 | 其他字段 |
| --- | --- | --- |
| `subscription` | 订阅 | `name`, `url`, 可选 `id` 和 `updateHours` (1, 12, 24 小时或 0 表示手动更新). 新建默认 24, 编辑时省略周期沿用原设置. 旧客户端可用 `autoUpdate` 代替 `updateHours`. `url` 支持[带 HTTP Basic Auth 的链接](proxy.md#使用-http-basic-auth-订阅). 编辑时留空或省略 `url` 沿用原地址及凭据. |
| `group` | 分组 | `name`, `strategy` (`url-test` 或 `fallback`), 有序 `members` 数组, 可选 `id`. 同一来源可提交一个整订阅 `{"subscription":"订阅 ID","all":true}` 或多个不同的单节点 `{"subscription":"订阅 ID","node":"节点名"}`. 每个整订阅计为一个成员, 按来源顺序动态展开. |
| `subscription-order` | `subscriptionOrderRevision` | `ids` 按新顺序列出全部订阅 ID, 每个 ID 出现一次. |
| `group-order` | `groupOrderRevision` | `ids` 按新顺序列出全部分组 ID, 每个 ID 出现一次. |
| `device` | 同一 MAC 的设备 | `mac`, `mode` 和 `target`. `smart` 或 `global` 的目标为订阅或分组 ID, `direct` 的目标为空字符串. |
| `rule` | `rules.revision` | 单条保存. `mode` 为 `direct` 或 `proxy`, `value` 为域名, IP 或 CIDR. 可选 `remark` 为最多 128 个字符的单行备注, 省略时沿用, 空字符串清除. 编辑时另传打开弹窗时的 `original: {mode, value, remark?}`, 有原备注时一并传入. 新增时省略 `original`. |
| `delete-rule` | `rules.revision` | 传入 `original: {mode, value, remark?}` 删除规则及其备注. 单条操作在写锁内核对原值, 原备注和目标地址, 其它条目可独立修改. |
| `rules` | `rules.revision` | 兼容整表提交, `direct` 和 `proxy` 为两个完整的字符串数组, 按规范地址保留现有备注. |
| `rule-update-target` | `rules.updateRevision` | `target` 为已有的订阅或分组 ID, 空字符串表示直连. 手动和每日更新共用此出口, GET 在 `rules.updateTarget` 返回选中的 ID, 直连时省略. |
| `node-dns` | `nodeDNS.revision` | `enabled`, `fallback` (允许回退到 WAN DNS), `strategy` (`ordered`, `auto`, `parallel`), `providers` (1-8 个直连 DoH 服务商, 每项包含 `name`, `url`, `bootstrap`). GET 的可选 `nodeDNS.lastResult` 为 `doh`, `wan` 或 `failed`, 表示最近一次查询结果. |
| `program-update-target` | `programUpdateRevision` | `target` 为已有的订阅或分组 ID, 空字符串表示直连. GET 在 `programUpdateTarget` 返回当前值. 卡皮巴拉与规则库分别保存更新出口. |
| `delete` | 订阅或分组 | 对应的 `id`. |
| `refresh`, `test` | 订阅 | 订阅 `id`, 分别执行更新和延迟检测. |
| `refresh-rules` | `rules.updateRevision` | 按已保存的出口更新域名和 IP 规则库. |
| `install`, `start`, `repair`, `stop`, `rollback`, `uninstall` | `service` | 仅需动作和版本. |
| `check-update` | `service.revision` | 主动查询 Mihomo 官方稳定版, 成功后在 `service.latest` 返回检查到的版本号. |
| `update` | `service.packageRevision` | 下载并切换至确认时的 `service.recommended`, 保留启停状态. |

首次安装使用内置版本. 安装后, `service.recommended` 取内置版本, 当前版本和最近检查到的稳定版中的最高版本. `service.downloadUrl` 和 `service.size` 对应该版本的 Linux ARM64 压缩包. 更新和上传用的 `packageRevision` 同时核对服务状态, 目标版本, 文件大小和摘要. 检查结果保存在当前进程中, 已安装版本和上一版的校验信息随配置保存.

保存和删除成功返回 HTTP 200 及最新状态. 其余操作含上传返回 202 表示受理, 再用 GET 查看 `task.state` 从 `running` 变为 `success` 或 `failed`, 进度和失败原因见 `progress` 和 `reason`. 在线下载 Mihomo 时, `task.downloaded` 表示已收压缩包字节数 (从 0 开始), 总量为 `service.size`. 进入下一阶段后省略 `task.downloaded`. HTTP 409 表示资源冲突, 出口仍被引用或服务未运行, 412 时重新读取并确认, 423 时等待当前操作完成. 使用方式见[按设备设置代理](proxy.md).

## 流量统计

- 登录和 `GET /api/session` 在顶层 `wanTraffic` 返回路由器 WAN 日统计, 采用与设备相同的日期, 窗口和字节数格式. `system.wan.traffic` 单独表示当前接口的累计计数.
- 自然日以路由器时区 00:00 为界. `start` 是当天零点, `resetAt` 是窗口内的首次采样或最近重置时间. `legacyUntil` 及以前的设备记录按原生周期逐日展示, 汇总和 `traffic7d` 从自然日统计起点开始累加.
- `GET /api/session/device-traffic?mac=...` 返回 `totals` 和对应的 `states`, 依次为当天, 近 3 天, 近 7 天, 近 30 天和近 90 天, 均含当前统计日. `daily` 按路由器日期倒序返回最多 90 条 `{date, state, upload, download}`. 汇总和每日数据均在 `ready` 时提供有效字节数, `loading` 表示读取中, `incomplete` 表示数据不完整. 每日状态 `unavailable` 表示旧版归档缺少日统计.
- `GET /api/session/traffic-reset?mac=...` 读取重置基准的 `revision`. POST 提交 `mac` 和 `revision`, 需要确认头 `X-Capybara-Confirm: reset-device-traffic`. 204 表示完成, 202 表示等待有效采样, 412 带 `X-Capybara-Reset-Changed: 1` 表示重置基准已变化.
- `POST /api/session/traffic-setup` 提交操作前看到的状态 `expected`, 取值为 `missing`, `stopped`, `monthly` 或 `mismatch`. GET 查询进度, 收到 `changed` 后刷新服务状态并等待用户重新确认.

### 代理流量

[`GET /api/session/proxy-traffic`](../internal/server/proxy_traffic.go) 使用登录会话与同源校验. 例如 `?days=7&source=capybara` 查询卡皮巴拉近 7 天的代理用量. 各参数均可省略, 每个参数最多出现一次, 格式错误返回 HTTP 400.

| 参数 | 取值 |
| --- | --- |
| `days` | 1, 3, 7 (默认), 30 或 90, 包含路由器本地当天. |
| `source` | 设备的小写 MAC 或 `capybara`. 省略时汇总全部来源. |
| `subscription` | 实际使用的订阅 ID, 如 `s1234567890abcdef`. 分组按选中节点所属的订阅分别累计. |
| `date` | 路由器本地日期 `YYYY-MM-DD`. 指定后各列表只汇总这一天, 图表保留完整历史. |

响应包含 `history`, `devices`, `subscriptions`, `features` 和可选的 `reason`.

- `history` 同时应用来源和订阅筛选, 提供与设备流量一致的 `start`, `resetAt`, `daily`, `totals` 和 `states`. `ready` 表示完整字节数, `incomplete` 表示当前已确认的部分用量. 暂停、计数异常或日期超出范围时, `reason` 提供说明.
- 三个列表都返回 `{id, name, upload, download}` 数组, 单位为字节. `devices` 应用订阅筛选, `subscriptions` 应用来源筛选. 已移除的订阅标注 `deleted: true`, 历史按原 ID 保留 90 天. 已选项在零流量时仍可取得名称.
- `source=capybara` 时, `features` 按订阅筛选后列出 `dns` (代理 DNS), `test` (节点测速及未归属流量), `rules` (分流规则库更新) 和 `update` (卡皮巴拉更新). 其他来源返回空数组.
- 多个页面在同一秒共用代理计数读数. 查询在内存中续算, 整点采样和启停时在 SQLite 事务内保存增量与计数基准.
- 设备流量重置和忘记设备后, 代理历史继续按原 MAC 保留. 已忘记的设备标注 `deleted: true`, 最后一次别名或设备名随对应的 90 天历史到期. 同一 MAC 重连后恢复显示当前名称.
- 持续启用期间计数器重建或错过零点结算时, 受影响的日期标为 `incomplete`. 该时段的列表保留已确认用量, `reason` 提示记录不完整.

## WiFi

- `/api/session/wifi` 通过 GET 读取, POST 新增, PATCH 编辑, PUT 更新访问权限, DELETE 删除.
  - 热点和网卡配置响应按当前热点 `id` 返回[每日流量](network.md#wifi-流量). 可选字段 `traffic`, `trafficInternet` 和 `trafficLAN` 分别为总流量, 公网和局域网. 每类按首次采样时间单独起算, 缺少分类历史时可读取总量. `start`, `resetAt`, `daily`, `totals` 和 `states` 沿用设备的日期和五档范围. `upload` 和 `download` 按终端视角以字节计量. 双频热点合并计算. `ready` 表示完整, `loading` 表示等待首次采样, `incomplete` 保留已确认的部分用量. 统计更新时热点版本保持有效.
  - 新增开放热点时指定 `"encryption":"none"`, `password` 可省略或传空字符串. WPA2, WPA2+3 和 WPA3 都需要密码.
  - POST 的 `limit` 和 PATCH 的 `update.access.limit` 使用相同格式, 例如 `{"upload":2000,"download":10000}`. 两个方向都要填写整数 Kbps. 编辑时省略 `limit` 沿用原值, 两项均为 0 取消限速. 热点的 `revision` 包含限速配置.
  - PATCH, PUT 和 DELETE 均需在顶层提交原始 `id`, `radio`, `ssid`, `revision` 和 `expectedRadios`. 数组 `expectedRadios` 包含打开弹窗时的全部网卡 ID, 可以按任意顺序提供. 缺失或格式无效时返回 400, 与当前分组或热点版本冲突时返回 409.
  - 综合编辑用 `update` 携带变更字段, 其中 `access` 包含原权限快照. 例如从单频扩为双频时, `expectedRadios` 为 `["radio0"]`, `update.radios` 为 `["radio0","radio1"]`. 无线密码通过标准输入传给配置脚本.
- `PUT /api/session/wifi-radio` 修改共享无线网卡. 热点和网卡写入返回 HTTP 424 时, 服务将自动重试待恢复的编辑. HTTP 409 带有 `X-Capybara-WiFi-Recovered: 1` 表示上次编辑已恢复, 本次操作需重新读取配置并确认后提交.

## WebDAV 同步

[使用与文件格式](webdav.md). 各接口均需登录和同源校验. 写操作均使用 POST 和 JSON, 带 `X-Capybara-Request: 1`.

- `GET /api/session/webdav` 返回 `revision`, `address`, `username` 和 `hasPassword`. POST 提交 `action` (`test`, `save`, `clear`), 当前 `revision`, `address`, `username`, `password`. 测试使用本次草稿并返回已保存设置, 清除时三个文本字段传空字符串.
- `GET /api/session/proxy/rules-sync`, `GET /api/session/proxy/outlets-sync`, `GET /api/session/hosts/sync`, `GET /api/session/dns-subscriptions/sync` 和 `GET /api/session/tasks/backup` 分别返回任务版本 `revision`, 连接版本 `connectionRevision`, `configured`, `enabled`, `running`, 周期 `plan`, 上次成功时间 `lastAt` 和下次定时执行时间 `nextAt` (Unix 秒, 0 表示暂无). 可选字段有路由器时区 `timezone`, `error` 和 cron 服务状态 `cron`. 双向同步另有可选的 `missing` 和 `conflicts`. 每个冲突包含 `id` 以及上次同步, 本地, 远端三份记录 `base`, `local`, `remote`. 缺少的记录表示该端没有此项.
- 所有同步和备份任务均支持 `schedule` 修改周期并保留自动开关. 仅此操作提交 `plan`, 例如 `{"kind":"week","time":"08:30","day":1}`. `kind` 可选 `hour`, `daily`, `week`. `time` 使用 24 小时制 `HH:MM`, 每小时的小时位填 `00`. 每周的 `day` 为 0 到 6 (周日到周六), 其余周期填 0. `enabled` 关闭时仍可用 `sync` 执行一次, 双向同步支持继续处理冲突和恢复丢失的文件.
- 自定义订阅排序冲突的每份记录包含 `order` 数组, 按对应顺序列出双方共有订阅的 `id` 和 `name`. 此项冲突可与订阅内容冲突分别选择.
- 代理订阅与分组共用 `/api/session/proxy/outlets-sync`. 订阅冲突的 `proxySubscription` 包含 `id`, `name`, `autoUpdate`, `updateHours` 和脱敏地址版本 `addressRevision`. 分组冲突的 `proxyGroup` 包含 `id`, `name`, `strategy` 和有序的 `members`, 每个成员附带来源名称 `subscriptionName`. 两种标签的排序冲突分别用 `order` 表示, 可根据 ID 前缀 `s` 或 `g` 区分.
- 各双向同步的同路径 POST 提交 `action` (`enable`, `disable`, `schedule`, `sync`, `resolve`, `restore`, `repair`), 原 `revision` 和 `choices`. 处理冲突时用 `choices` 将每个冲突 ID 映射到 `local` 或 `remote`, 其余操作传 `{}`. 请求返回当前状态, 后台同步期间轮询 GET. 状态过期返回 412, 正在处理时返回 423. 系统恢复任务 ID 为 `rules-sync`.

## 服务设置与恢复

- `/api/session/settings` 使用 GET 查询实际端口和启动参数覆盖状态, PUT 提交 `port` 和原端口 `expectedPort`. `/api/session/logs` 使用 PUT 提交 `debug` 和 `expectedDebugUntil`, 后者取自 GET 返回的 `debugUntil` (关闭时为 `null`). 两个接口均用 HTTP 412 提示配置已变化.
- `GET /api/session/recovery` 返回当前恢复任务与版本号. 安装目录迁移暂停时, `installation` 任务可包含原因代码 `reason` 和需核对的固定路径 `path`. 两者参与版本校验, 重查开始后清空.
- `POST /api/session/recovery` 携带任务 ID 和原版本号, 仅提前处理已存在的恢复任务.

## 程序与固件更新

- `/api/session/update` 使用 GET 读取本机更新状态. 开发版返回空的 `current` 和 `supported: false`, 三种更新操作均返回 HTTP 422. 正式版通过 POST 按顺序执行 `check`, `download` 和 `restart`. 下载和重启需携带已检查的 `version`, 仅接受高于当前版本的正式版.
- 目标版本支持从此前最近 30 个正式版升级. 当前版本超出范围时, 检查结果为 `state: "failed"`, `reason: "incompatible"`, `current` 和 `latest` 分别给出本机和目标版本. 缺少有效兼容名单时返回 `reason: "release"`. 下载和重启时重新核对已检查的名单, 过期或不兼容的请求返回 HTTP 409.
- `check` 和 `download` 的 `target` 取自 `GET /api/session/proxy` 返回的 `programUpdateTarget`, 省略或传空字符串表示直连. HTTP 409 时重新核对版本和出口, 424 时检查 Mihomo 服务和出口, 503 时等待当前任务完成. 代理连接失败时任务返回 `reason: "proxy"`. `restart` 使用已校验的本地程序, 只需提交 `action` 和 `version`.
- `/api/session/firmware` 使用 GET 读取本机 OpenWrt 版本和任务进度. POST 提交 `action` 和 `expected`, 分别为 `check`, `setup`, `download`, `install` 中的一项及上次读取的 `revision`. HTTP 202 表示已受理, 412 时重新读取并确认, 423 时等待冲突的任务完成.
- 在支持[保留 ext4 容量](openwrt.md#保留-ext4-根文件系统容量)的设备上, 固件状态的 `rootBytes` 表示当前根文件系统的总字节数, 包括文件系统开销. 分区信息与目标容量由服务端读取并绑定到 `revision`. 下载进度中的 `size` 表示已下载的镜像字节数.
