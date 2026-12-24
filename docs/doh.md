# 加密 DNS (DoH)

在 "DNS" 菜单中选择 "加密 DNS", 确认服务商和故障回退选项, 点击 "安装并启用". 已安装组件时点击 "启用 DoH" 开关, 在弹窗中点击 "确认启用". 路由器先检测加密上游, 再应用配置并检查实际解析结果.

要恢复原来的系统 DNS, 再次点击 "启用 DoH" 开关, 在弹窗中点击 "确认停用". 开关显示路由器实际保存的状态. 停用后保留服务商列表和偏好, 页面上尚未保存的 DoH 设置也会一起保存.

这项设置控制路由器到默认上游的查询, 适用于使用路由器 DNS 的直连设备和智能分流中的直连域名. dnsmasq 继续处理本地缓存, 设备名, 自定义 host 和已有分域转发. [需要代理的域名](proxy.md#设备-dns)通过所选代理出口独立进行加密解析, 系统 DoH 开关只影响系统解析路径. 终端自带的加密 DNS 和单独指定的分域解析仍按各自设置执行.

## 选择服务商

首次配置默认选中下表全部 7 家服务商. 可以移除任意服务商, 也可以通过 "添加服务商" 恢复预设或填写自定义 HTTPS 地址. 已保存的列表按原样保留. 支持同时配置 1-8 家服务商. 每家可单独选择请求出口. 服务商可以看到向它提交的查询.

| 预设 | HTTPS 地址 | 引导 DNS |
| --- | --- | --- |
| [阿里 DNS](https://alidns.com/) | `https://dns.alidns.com/dns-query` | 223.5.5.5, 223.6.6.6 |
| [腾讯 DNSPod](https://cloud.tencent.com/document/product/302/110786) | `https://doh.pub/dns-query` | 119.29.29.29 |
| [360 安全 DNS](https://sdns.360.net/dnsPublic.html) | `https://doh.360.cn/dns-query` | 101.226.4.6, 218.30.118.6 |
| [Cloudflare](https://developers.cloudflare.com/1.1.1.1/infrastructure/network-operators/) | `https://cloudflare-dns.com/dns-query` | 1.1.1.1, 1.0.0.1 |
| [Google](https://developers.google.com/speed/public-dns/docs/doh) | `https://dns.google/dns-query` | 8.8.8.8, 8.8.4.4 |
| [Quad9](https://docs.quad9.net/services/) | `https://dns.quad9.net/dns-query` | 9.9.9.9, 149.112.112.112 |
| [AdGuard DNS](https://adguard-dns.io/en/public-dns.html) | `https://dns.adguard-dns.com/dns-query` | 94.140.14.14, 94.140.15.15 |

### 请求出口

点击已有服务商的编辑按钮, 或点击 "添加服务商" 选择预设或自定义地址. 在 "请求出口" 选择直连、代理订阅或分组, 点击 "测试连接", 确认后在 "加密 DNS" 页保存. 列表显示每家服务商的当前出口. 旧配置和新增服务商默认直连.

- **直连**. 路由器直接建立 HTTPS 连接. 填写 1-4 个公网引导 DNS 地址, 通过普通 DNS 解析服务商自身的域名.
- **订阅或分组**. 先在 [代理概览](proxy.md#首次配置) 启动 Mihomo 并添加订阅. 路由器将服务商域名交给选定的出口解析, 按原主机名校验 HTTPS 证书. 原有引导地址保留供切回直连时使用. 代理服务停止、节点不可用或分组变空时, 该服务商的查询失败. 删除使用中的出口前, 先更换 DoH 出口或停用 DoH.

**隐私与可用性**. 选代理只改变这家服务商的请求路径. 混合直连和代理时, 直连服务商也可能收到查询并看到路由器的公网 IP. 希望全部默认上游查询都经过代理时, 为每家服务商选择代理, 并关闭 "故障回退". 如果节点或订阅使用域名, 请先在代理概览启用[节点与订阅 DNS](proxy.md#节点与订阅-dns), 让代理在开机时通过独立的直连 DoH 解析这些域名. 代理停用期间, 可通过路由器管理 IP 更改配置.

### 选择策略

例如 Quad9 会拦截部分恶意域名, AdGuard DNS 会过滤广告和跟踪器. 混用过滤规则不同的服务商时, 同一域名可能得到不同结果. 点击 "测试延迟" 测试候选服务商, 或填写域名查询 IPv4 结果. 测试按所选出口连接, 包含解析服务商地址和建立 HTTPS 连接的耗时. 运行时的延迟来自路由器对本机代理的定期 DNS 查询, 可复用已有连接.

"DNS 概览" 中的 "DoH 统计" 优先读取 dnsmasq 的 `servers.bind`. 在 `no-ID` 等缺少代理上游计数的环境中, 代理 DNS 转发器按服务商统计实际转发的查询和失败次数. 正常应答和域名不存在 (`NXDOMAIN`) 均计为成功. 健康检查使用独立的回环源地址 `127.0.3.1`, 单独统计可用率和延迟. 缓存命中, 本地拦截和并发上游等因素都会使上游查询量与[域名规则的查询量](dns-runtime.md#dns-统计)有差异.

从旧版升级后, 若 "加密 DNS" 页提示 "更新统计组件", 点击后会按已保存的设置更新监测脚本, 重启 DoH 并验证解析. 服务商列表显示各自的累计值. 所有上游连续两次采样完整后, 图表显示这段时间的增量, 通常需要 1-2 分钟. 直连上游仍依赖 dnsmasq 计数. 部分计数缺失时, 页面保留可用的单项数据, 总计显示为 "—". 转发器重启或切换统计来源后重新建立计数基线.

可用率为至少一个上游成功的健康检查轮次占比, 平均探测延迟按成功探测次数加权. 回退次数按进入系统 DNS 的状态切换计数, 回退时长按实际覆盖的时间段分摊. 旧版监测脚本每次采样只提供最近一轮结果, 下次保存 DoH 配置后可读取最近 16 轮记录.

| 策略 | [dnsmasq 行为](https://thekelleys.org.uk/dnsmasq/docs/dnsmasq-man.html) |
| --- | --- |
| 自动选择 | 默认策略, 优先使用已知可用的上游. |
| 故障转移 | 按列表顺序尝试, 可拖拽或使用箭头调整优先级. |
| 并发查询 | 将查询发送给全部上游, 使用先返回的结果. 每家都可能收到查询内容. |

## 故障回退

**故障回退默认开启. 回退期间的默认上游查询可能以明文传输.** 正常时每 30 秒检查一次, 出现全体失败后按 10 秒间隔复查. 连续 3 轮全部失败后, 监控服务切换到原来配置的上游, 并按原设置读取 WAN 当前提供的 DNS. 关闭回退时采用严格加密, 故障期间暂停默认上游解析. 域名不存在的有效 DNS 响应也说明上游可达.

故障期间每 30 秒复查. 同一家服务商连续 2 轮成功后自动恢复加密解析. 在故障确认期间, 部分公网查询可能超时. 通过 "DNS" 查看状态和最近检查时间, 在 "日志" 中选择 "加密 DNS" 查看故障和恢复记录. 全部上游不可用时, 还可以通过路由器的管理 IP 进入页面.

切换 WAN 时, procd 根据默认出口的设备、地址和网关变化重建 DoH 代理连接. 回退期间还会重新读取系统 DNS. 监控进程保留已有的探测计数, 继续按原计划判断恢复.

## OpenWrt 部署与恢复

支持单个在 53 端口提供服务的 dnsmasq 实例. 首次安装按需从 OpenWrt 软件源安装 `https-dns-proxy`, `ucode-mod-socket` 和 `ca-bundle`. 遇到第三方 DNS 接管、已有上游文件、多实例或未应用的 DHCP 修改时, 请先核对现有配置. 使用 procd 独立运行 `capybara-doh`, 卡皮巴拉停运后照常检查与切换.

- `/opt/capybara/doh/config.json` 保存服务商、策略和启用前的上游. `/etc/config/dhcp` 只调整目标实例的默认上游和选择策略. 原有分域规则随当前配置保留.
- `/etc/init.d/capybara-doh` 在 dnsmasq 前准备上游文件, 直连服务商按列表序号使用从 `127.0.0.1:19553` 开始的回环端口. 代理服务商按序号使用 `127.0.1.1:19053` 到 `127.0.1.8:19053`, 由独立的代理 DNS 转发器经 Mihomo 认证入口 `127.0.0.1:19057` 发起 HTTPS 请求. `/opt/capybara/doh/monitor.uc` 独立维护 `/var/run/capybara-doh/servers` 和 `health.json`. 上游变更时发送 SIGHUP, dnsmasq 重新读取上游并清空缓存.
- `/lib/upgrade/keep.d/capybara-doh` 登记配置、开机链接和脚本. 自定义地址可能包含个人标识, 请妥善保管备份.
- 配置变更前写入 `/opt/capybara/doh/transaction.json`. 程序启动时核对现场, 未完成的切换回滚到原配置, 已确认的切换继续清理. 遇到外部修改时保留现场, 可在 "设置" 的 "系统恢复" 中查看并重试. 另见 [HTTP 接口](api.md#加密-dns).

## 隔离测试

交叉编译 OpenWrt 测试程序.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o build/doh-uci.test ./internal/openwrt
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o build/doh-runtime.test ./internal/doh/runtime
```

在带有 ucode 和 socket 模块的隔离测试机上运行. `TestDoHUCI` 通过临时 UCI 目录测试三种策略、并发修改和还原, `TestNativeMonitor` 模拟全体故障、间歇恢复、WAN DNS 更新和重载中断, `TestNativeHTTPSProxy` 使用回环端口和临时 HTTPS 证书.

```sh
./doh-uci.test -test.run '^TestDoH' -test.v
CAPYBARA_DOH_PROXY=/usr/sbin/https-dns-proxy ./doh-runtime.test -test.v
```

可通过 `CAPYBARA_UCODE_LIB` 和 `CAPYBARA_DOH_LIB` 指定临时解包的模块和库目录. 在原始 OpenWrt 调试镜像上额外设置 `CAPYBARA_TEST_DOH_READ=1` 可只读检查安装前状态.

在独立实验网络验证完整生命周期时, 从 LAN 查询本地域名和公网域名, 依次停止卡皮巴拉、重载 dnsmasq、重连 WAN 和重启路由器. 每步核对原有映射和默认上游. 模拟全部加密上游离线, 分别检查允许回退与严格模式的路由, 再恢复其中一家, 核对两次成功后的回切与日志. 最后停用 DoH, 比对原始上游和开机状态.
