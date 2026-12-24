# 域名规则订阅

在 "DNS" 的 "域名规则" 中打开 "订阅". 想先试用去广告, 可以开启一份预置订阅, 等页面显示有效规则数后点击 "查询规则", 输入域名查看命中的规则和来源. 如果某个网站受到影响, 可在 "自定义" 中为相应域名添加一条 "域名放行" 规则.

订阅按 DNS 查询中的域名匹配. 设备使用路由器管理的 DNS 时, 直连和代理设备共享规则. 使用应用自带加密 DNS 的查询仍由应用处理. 当广告与正文使用相同域名时, 拦截该域名也会影响正文.

## 选择订阅

预置订阅默认关闭, 开启后首次下载. 点击预置订阅的标题可在新标签页打开对应的 GitHub 项目. 每台路由器单独选择启用状态, 顺序, 请求出口和更新周期. 预置地址和规则格式随程序版本维护.

| 预置订阅 | 用途 | 使用的规则文件 |
| --- | --- | --- |
| [anti-AD](https://github.com/privacy-protection-tools/anti-AD) | 中文网站广告和隐私跟踪 | [纯域名](https://anti-ad.net/domains.txt) |
| [AdRules](https://github.com/Cats-Team/AdRules) | 国内广告和跟踪器 | [AdGuard DNS](https://adrules.top/dns.txt) |
| [HaGeZi Light](https://github.com/hagezi/dns-blocklists) | 轻量广告和跟踪器过滤 | [AdGuard DNS](https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/light.txt) |
| [AdGuard DNS Filter](https://github.com/AdguardTeam/AdGuardSDNSFilter) | 综合广告和隐私保护 | [AdGuard DNS](https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt) |
| [AdBlock DNS Lite](https://github.com/217heidai/adblockfilters) | 侧重国内域名的精简名单 | [AdGuard DNS](https://cdn.jsdelivr.net/gh/217heidai/adblockfilters@dist/adblockdnslite.txt) |
| [oisd Small](https://github.com/sjhgvr/oisd) | 网页和移动应用广告过滤 | [AdGuard DNS](https://small.oisd.nl/) |
| [HaGeZi Pro](https://github.com/hagezi/dns-blocklists) | 加强广告和跟踪器过滤 | [AdGuard DNS](https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/pro.txt) |

升级时保留已有预置订阅的顺序和设置, 新增项排在末尾. 建议先选一份符合使用习惯的列表, 再根据实际漏拦情况补充规则. HaGeZi Light 和 Pro 可按需要二选一. 已启用订阅的有效条数合计上限为 80 万条.

点击 "自定义订阅" 旁的 "添加订阅", 填写名称和公网 HTTP 或 HTTPS 文件直链, 选择规则格式和处理方式. 建议使用 HTTPS. 链接最长 4096 字节, 使用无用户名和密码的地址. 每台路由器最多添加 32 个自定义订阅.

- **域名拦截**. 命中时返回域名不存在 (NXDOMAIN). Hosts 和 dnsmasq 文件中的 IP 仅用于识别规则, AdGuard DNS 的放行例外仍然有效.
- **域名放行**. 将列表中的域名当作例外, 沿用设备的正常解析路径.
- **IP 映射**. 使用 Hosts 或 dnsmasq 中的指定地址, 格式也可选 "自动识别". 订阅提供者可以改变域名的解析结果, 请确认来源可信.

例如, 要添加 [StevenBlack](https://github.com/StevenBlack/hosts), 可复制 [Hosts 文件地址](https://cdn.jsdelivr.net/gh/StevenBlack/hosts@master/hosts), 选择 "Hosts" 和 "域名拦截".

## 规则格式

"自动识别" 逐行判断以下文本格式. 输入域名时使用完整名称, 国际化域名请使用 Punycode. 域名会统一转为小写并去除末尾的点.

| 格式 | 示例 | 匹配范围 |
| --- | --- | --- |
| 纯域名列表 | `ads.example.com` | 仅该名称 |
| Hosts | `0.0.0.0 ads.example.com`, `:: ads.example.com` | 每个名称精确匹配, 同行可列多个名称 |
| AdGuard DNS | `\|\|example.com^` | 该域名及其子域名 |
| AdGuard DNS | `@@\|\|pay.example.com^` | 放行该域名及其子域名 |
| dnsmasq | `address=/example.com/`, `address=/example.com/#`, `local=/example.com/`, `server=/example.com/` | 该域名及其子域名 |
| dnsmasq | `address=/*.example.com/192.0.2.5` | 仅子域名, 选择 IP 映射时返回指定地址 |

卡皮巴拉解析 [AdGuard DNS 的基础域名语法](https://adguard-dns.io/kb/general/dns-filtering-syntax/) 和 [dnsmasq 的本地域名语法](https://thekelleys.org.uk/dnsmasq/docs/dnsmasq-man.html). 正则, URL 路径, 页面元素, 带修饰符的规则和其它服务配置会跳过. 页面显示有效规则数和跳过的行数. 空行, 注释和 Adblock 文件头省略计数.

同一列表中的同名同范围规则会合并. IP 映射可以为同一域名分别指定 IPv4 和 IPv6. 同一地址族出现多个不同地址时, 页面会报告冲突.

## 匹配顺序

1. 先查手动添加的自定义规则, 更具体的域名优先.
2. 再查自定义订阅, 最后查预置订阅. 每组从上到下使用首个命中的已启用订阅. 同一份订阅内先匹配放行例外, 同类规则优先采用更具体的域名.
3. 例如第一份订阅拦截 `example.com` 及其子域名, 第二份放行 `img.example.com`, 则该图片域名也会被拦截. 可以将放行订阅移到同组第一位, 或直接添加精确放行的自定义规则.

拖动订阅左侧的手柄调整组内顺序, 松手后自动保存并使用本机缓存重新匹配. 也可以点击手柄选择 "上移" 或 "下移", 或聚焦手柄后使用上下方向键. 通过 "查询规则" 核对命中结果. 系统本地域名和分域转发继续由 dnsmasq 处理.

## 下载和更新

在订阅的编辑窗口选择 "请求出口" 和 "更新周期". 默认直连, 每 24 小时更新. 也可每 1 小时, 每 12 小时更新或选择手动更新. OpenWrt 的 cron 每小时检查一次到期的订阅. 点击单个订阅的更新按钮或 "更新全部" 可立即更新已启用的订阅.

选择[代理订阅或分组](proxy.md)前, 先启用 Mihomo 并配置可用出口. 手动和自动更新共用同一出口, HTTP 和 HTTPS 都通过本机认证入口转发. 代理停用, 分组变空或节点不可用时, 可恢复代理或更换出口后重试. 删除正在使用的出口前, 请先修改对应订阅的请求出口.

单次下载超时 90 秒, 最多跟随 3 次重定向, 解压后最多 16 MiB, 每行小于 64 KiB. 已启用订阅合计最多 80 万条, 按每个订阅内去重后的条数相加. 建议根据路由器内存和存储容量选择规则库.

- 同一来源更新失败时保留上一次有效规则, 页面显示失败原因.
- 修改订阅地址, 规则格式或处理方式后按新来源处理. 旧缓存失效, 已启用的订阅会重新下载.
- 停用后移除该订阅的生效规则. 再次启用时会重新检查更新.

## WebDAV 同步

在 "同步与备份" 中为 "DNS 自定义订阅" 配置 [WebDAV 同步](webdav.md), 共享自定义订阅的顺序, 名称, 地址, 格式, 处理方式, 启用状态和更新周期. "自定义订阅" 下可以立即同步, 点击 "更多配置" 可直达该任务. **订阅地址中的访问令牌也会共享.** 请将目录的读写权限授予可信设备和用户.

预置订阅, 请求出口, 下载内容和更新记录由本机管理. 新同步到的订阅默认直连, 已存在的订阅保留本机出口. 各路由器按配置分别获取规则, 生效的版本可能因下载时间而不同.

## 容量参考

下表为开发机上按单份规则库分别运行的测量结果 (macOS arm64, Go 1.27.5). "加载后堆内存" 是加载匹配器并回收临时对象后的 Go 堆占用. "峰值 RSS" 是同一测试进程依次下载或生成名单, 解析, 写缓存和加载匹配器时的常驻内存峰值. OpenWrt 上的实际占用还取决于并行服务和更新时保留的旧版本.

| 测试数据 | 有效条数 | 缓存 | 加载后堆内存 | 峰值 RSS |
| --- | ---: | ---: | ---: | ---: |
| anti-AD | 112,191 | 3.7 MiB | 7.1 MiB | 48.1 MiB |
| AdRules | 230,012 | 8.1 MiB | 16.1 MiB | 88.7 MiB |
| HaGeZi Light | 103,208 | 3.6 MiB | 6.2 MiB | 45.4 MiB |
| AdGuard DNS Filter | 208,060 | 7.4 MiB | 12.0 MiB | 76.8 MiB |
| AdBlock DNS Lite | 6,244 | 0.2 MiB | 0.9 MiB | 17.4 MiB |
| oisd Small | 69,593 | 2.4 MiB | 5.4 MiB | 39.4 MiB |
| HaGeZi Pro | 239,598 | 8.3 MiB | 18.6 MiB | 92.1 MiB |
| 模拟名单, 每行一个精确域名 | 800,000 | 24.4 MiB | 39.2 MiB | 212.3 MiB |

在开发机分别运行以下测试可复测单个预置源或指定条数的模拟名单. 在线列表的内容和体积会随上游更新.

```sh
CAPYBARA_TEST_DNS_FEEDS=1 go test ./internal/dnsrules -run '^TestPresetDownloads$/^anti-ad$' -count=1 -v
CAPYBARA_TEST_DNS_RECORDS=800000 go test ./internal/dnsrules -run '^TestFeedScale$' -count=1 -v
```
