# 加密 DNS (DoH)

在 "DNS" 页确认服务商和故障回退选项, 点击 "安装并启用". 已安装组件时打开 "启用 DoH" 开关并确认. 路由器先检测加密上游, 再应用配置并检查实际解析结果. 在同一页停用后, 路由器恢复启用前的默认上游设置, 保留服务商列表和偏好.

这项设置控制路由器到默认上游的查询, 适用于使用路由器 DNS 的直连设备和智能分流中的直连域名. dnsmasq 继续处理本地缓存, 设备名, 自定义 host 和已有分域转发. [需要代理的域名](proxy.md#设备-dns)通过所选代理出口独立进行加密解析, 系统 DoH 开关只影响系统解析路径. 终端自带的加密 DNS 和单独指定的分域解析仍按各自设置执行.

## 选择服务商

首次配置默认选中下表全部 7 家服务商. 可以移除任意服务商, 也可以通过 "添加服务商" 恢复预设或填写自定义 HTTPS 地址. 已保存的列表按原样保留. 支持同时配置 1-8 家服务商. 每家可设置 1-4 个公网引导 DNS 地址, 仅用于解析服务商自身的域名. 引导查询通过普通 DNS 发送. 服务商可以看到向它提交的查询.

| 预设 | HTTPS 地址 | 引导 DNS |
| --- | --- | --- |
| [阿里 DNS](https://alidns.com/) | `https://dns.alidns.com/dns-query` | 223.5.5.5, 223.6.6.6 |
| [腾讯 DNSPod](https://cloud.tencent.com/document/product/302/110786) | `https://doh.pub/dns-query` | 119.29.29.29 |
| [360 安全 DNS](https://sdns.360.net/dnsPublic.html) | `https://doh.360.cn/dns-query` | 101.226.4.6, 218.30.118.6 |
| [Cloudflare](https://developers.cloudflare.com/1.1.1.1/infrastructure/network-operators/) | `https://cloudflare-dns.com/dns-query` | 1.1.1.1, 1.0.0.1 |
| [Google](https://developers.google.com/speed/public-dns/docs/doh) | `https://dns.google/dns-query` | 8.8.8.8, 8.8.4.4 |
| [Quad9](https://docs.quad9.net/services/) | `https://dns.quad9.net/dns-query` | 9.9.9.9, 149.112.112.112 |
| [AdGuard DNS](https://adguard-dns.io/en/public-dns.html) | `https://dns.adguard-dns.com/dns-query` | 94.140.14.14, 94.140.15.15 |

例如 Quad9 会拦截部分恶意域名, AdGuard DNS 会过滤广告和跟踪器. 混用过滤规则不同的服务商时, 同一域名可能得到不同结果. 点击 "测试延迟" 测试候选服务商, 或填写域名查询 IPv4 结果. 测试包括引导解析和建立 HTTPS 连接的耗时. 运行时的延迟来自路由器对本机代理的定期 DNS 查询, 可复用已有连接. 支持上游统计的 dnsmasq 还会显示查询量、失败次数和占比.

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

- `/opt/capybara-doh/config.json` 保存服务商、策略和启用前的上游. `/etc/config/dhcp` 只调整目标实例的默认上游和选择策略. 原有分域规则随当前配置保留.
- `/etc/init.d/capybara-doh` 在 dnsmasq 前准备上游文件, 为每家服务商分配一个从 `127.0.0.1:19553` 开始的回环端口. `/opt/capybara-doh/monitor.uc` 独立维护 `/var/run/capybara-doh/servers` 和 `health.json`. 上游变更时发送 SIGHUP, dnsmasq 重新读取上游并清空缓存.
- `/lib/upgrade/keep.d/capybara-doh` 登记配置、开机链接和脚本. 自定义地址可能包含个人标识, 请妥善保管备份.
- 配置变更前写入 `/opt/capybara-doh/transaction.json`. 程序启动时核对现场, 未完成的切换回滚到原配置, 已确认的切换继续清理. 遇到外部修改时保留现场, 可在 "设置" 的 "系统恢复" 中查看并重试. 另见 [HTTP 接口](api.md#加密-dns).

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
