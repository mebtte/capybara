# Capybara 开发指南

Go 将 React, TypeScript 和 HeroUI 前端嵌入 Linux ARM64 可执行文件. 前端源码在 [web/src](../web/src), 本地 SVG 插图在 [web/public](../web/public).

联调时可查阅 [HTTP 接口与会话](api.md), [OpenWrt 服务与中断恢复](openwrt.md)和[网络配置与流量统计](network.md).

## 开发环境

工具链为 Go 1.25+, Node.js 24 (nvm), npm, Make 和 Python 3. 在项目根目录执行以下命令.

```sh
nvm use
make dev
```

Vite 会在终端显示开发地址, 默认是 [127.0.0.1:5173](http://127.0.0.1:5173/). 页面支持热更新, `/api` 转发到虚拟机内运行的 Go 服务.

| 命令 | 用途 |
| --- | --- |
| `make dev-wifi` | 启动独立的本地 WiFi 模拟页 |
| `make test` | 构建前端, 运行前端测试, Go 竞态测试, go vet 和部署脚本测试 |
| `make build` | 生成 `build/linux-arm64/capybara` 和对应的[压缩包](#发布版本) |
| `make deploy-dev` | 构建并更新 UTM 中的程序和 procd 脚本, 启用自启并检查运行状态 |
| `make logs` | 查看虚拟机中 Capybara 的实时日志 |
| `utmctl status Capybara` | 查看虚拟机状态 |
| `utmctl start Capybara` | 启动已关机的虚拟机 |

## 本机调试

在 UTM 中启动 `Capybara`. 虚拟机使用 [OpenWrt 25.12.6 ARM64 通用镜像](https://downloads.openwrt.org/releases/25.12.6/targets/armsr/armv8/), 分配 2 个 CPU 核心, 1 GiB 内存和 1 GiB 磁盘. 两块 VirtIO 网卡分别连接虚拟 LAN 与 NAT 出口. 以下端口只绑定到 Mac 的 `127.0.0.1`.

| 用途 | Mac 入口 | 虚拟机端口 |
| --- | --- | --- |
| Capybara | [打开管理界面](http://127.0.0.1:8080/) | 8080 |
| LuCI | [打开 OpenWrt](http://127.0.0.1:8081/) | 80 |
| SSH | `make ssh` | 22, 由本机 2222 转发 |

在项目根目录执行 `make copy-password` 将虚拟机的初始 root 密码复制到剪贴板. Capybara 和 LuCI 共用该系统账户. 在 OpenWrt 修改密码后, 请使用新密码登录.

虚拟机的初始密码以明文保存在 `~/Library/Application Support/Capybara/OpenWrt/root-password.txt`, 权限为 `0600`. 同一目录保存这台虚拟机的 SSH 密钥和已核对的 `known_hosts`. SSH 采用密钥认证. 初始密码文件用于首次登录, 后续可按需移入密码管理器.

[开发部署脚本](../deploy/install.sh)通过本机 2222 端口连接 UTM. 修改 Go 代码后, 执行 `make deploy-dev` 更新虚拟机中的服务. 修改监听端口时, 同步调整 UTM 的转发目标. [Vite](../web/vite.config.ts) 默认将 API 请求转发到 `http://127.0.0.1:8080`.

## 验证定时任务

在项目根目录用 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o build/openwrt-tasks.test ./internal/openwrt` 编译集成测试. 将测试程序放到调试虚拟机的私有临时目录后执行以下命令.

```sh
CAPYBARA_TEST_CROND=1 ./openwrt-tasks.test -test.run '^TestTaskNativeCrond$' -test.timeout=160s -test.v
```

测试使用独立的挂载和 PID 命名空间, 在临时根目录启动 BusyBox crond. 两轮调度各等待一次分钟切换, 中间重启测试用 crond 并确认手动运行回执. 脚本和重启预设各配置两条重合计划, 每轮核对每个任务仅执行一次. 临时根目录中的 `/bin/ubus` 替身将重启请求写入临时文件, 逐轮核对命令参数和两类任务的运行记录. 使用 `go test -race ./internal/tasks ./internal/openwrt ./internal/server ./internal/firmware` 验证任务编辑, 运行锁, 中断恢复和升级备份. 前端构建后可在 `web` 目录运行 `node --test tests/browser/tasks.test.ts tests/browser/reboot.test.ts tests/browser/mobile.test.ts` 检查脚本, 预设和开关机记录弹窗的桌面端和移动端交互.

## 本地调试 WiFi

在项目根目录执行 `nvm use` 和 `make dev-wifi`, 打开 [本机 WiFi 模拟页](http://127.0.0.1:5174/). 开发服务器只监听回环地址. 模拟页与正式页面使用同一套表单和校验, 模拟 MT6000 的 2.4 GHz 和 5 GHz 无线设备, 初始提供双频和单频独立 WiFi, 以及共享 LAN 的 "书房" 热点. 页面顶部可单独切换 5 GHz 的运行状态, 对照查看 2.4 GHz 和 5 GHz 的显示. 可模拟网卡参数修改, 检查受影响的热点和保存后的运行值. 数据只在当前标签页的内存中, 使用测试密码即可. 刷新页面或点击 "重置" 还原示例, "模拟无无线设备" 用于查看空状态.

[UTM 上的 WiFi 页](http://127.0.0.1:8080/#wifi) 读取虚拟机内的真实 UCI 配置. 网络重载, 无线广播和客户端访问公网的实际效果需要在有无线硬件的 OpenWrt 设备验证.

当前 HTTP 入口用于本机虚拟网络调试. 向真实局域网开放管理服务前, 应启用 HTTPS 并限制管理网段. WiFi, 物理网口和硬件加速需要在 MT6000 上验证.

## 本地配置

在项目根目录执行 `make ssh` 登录调试虚拟机, 然后运行以下命令.

```sh
# 查看当前设置
capybara config

# 修改运行端口, 在服务下次启动时生效
capybara config -port 8080

# 设置新登录的会话闲置超时
capybara config -session-ttl 72h
```

显式指定 `-listen` 时以启动参数为准. 可用全局参数 `-db` 指定其他数据库文件. 请使用当前用户专有的目录, 例如 `capybara -db /etc/capybara/capybara.db config`.

## 调试日志

在项目根目录执行 `make logs` 持续查看 UTM 中的服务日志, 或在虚拟机中执行 `logread -e capybara`. Go 服务使用 `log/slog` 按字段白名单输出单行 JSON, 通过 procd 接入 OpenWrt 的 logd. 默认日志保存在内存中, 排查重启问题时可提前导出或配置远程日志.

按请求编号关联同一次操作的执行步骤与回滚结果. 后台安装 nlbwmon 时沿用启动任务的请求编号. 常规模式记录配置变更, 登录, 异常, 恢复和慢请求, 每分钟汇总连续相同的轮询错误. 调试模式额外记录系统调用和读取耗时, 30 分钟后或服务重启时自动关闭.

## 测试与构建

构建时会自动安装锁文件中的前端依赖. 单独执行 `go test ./...` 前先运行 `make web dnsrelay`, 生成 Go 嵌入的 `web/dist` 目录和 Linux ARM64 代理 DNS 转发程序. `make test` 和 `make build` 自动完成这两步.

运行 `npm --prefix web run test:mobile` 构建并检查手机横竖屏布局, 图标与文字对齐, 菜单导航和表单操作. 首次使用时先在 `web` 目录执行 `npm ci` 和 `npx playwright install chromium`. 测试通过 Playwright 提供本地模拟数据.

### WebDAV 同步测试

在项目根目录执行 `go test -race ./internal/webdav ./internal/rulesync ./internal/server ./internal/openwrt ./internal/proxy ./internal/firmware`. 用例通过本机临时 HTTP 服务模拟两台路由器共用一个目录, 覆盖条件写入, 离线删除, 逐条冲突确认, DNS 重载中断, 计划恢复和备份. 前端构建后在 `web` 目录执行 `node --test tests/browser/webdav.test.ts tests/browser/outletSync.test.ts tests/browser/taskBackup.test.ts tests/browser/syncPlan.test.ts` 检查手机和桌面交互.

在 OpenWrt ARM64 调试机验证独立命令时, 先在开发机编译 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -ldflags="-s -w" -o build/webdav-openwrt.test .`. 将测试程序放到调试虚拟机的私有临时目录, 执行以下命令.

```sh
CAPYBARA_TEST_WEBDAV=1 ./webdav-openwrt.test -test.run '^TestWebDAVStandaloneOpenWrt$' -test.timeout=60s -test.v
```

[集成测试](../sync_webdav_linux_test.go)为每次调用创建独立进程, 在临时根目录迁移已有的 WebDAV 凭据, 代理目录和 DNS 目录, 将旧版每小时计划迁移到每日计划, 再设置每小时备份, 重复启动后核对周期和 cron 重载次数. 通过回环 WebDAV 服务和真实 UCI 验证下载, 重复执行, 保留管理员记录及上传本机修改. 测试用 cron 和 dnsmasq 脚本记录重载次数. 代理同步用例验证独立进程应用订阅和分组, 保护本机 DoH 引用, 并在更换出口后重试删除. 任务备份用例验证独立进程间的上传, 删除回执, 停用后保留副本, 逐条恢复和手动备份. 恢复重启预设后检查原 ID, 关闭的计划, root 任务表和 ubus 调用记录.

### 代理集成测试

从 [Mihomo v1.19.35 官方发布页](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35)选择与开发机系统和架构匹配的压缩包, 核对摘要后解压到 `build/mihomo`. 在项目根目录执行以下命令.

```sh
chmod u+x build/mihomo
make dnsrelay
CAPYBARA_TEST_MIHOMO="$PWD/build/mihomo" go test -race ./internal/proxy/... -count=1 -v
```

以下测试使用临时目录和回环端口, 设置环境变量后应均标记为 `PASS`.

- [`TestCoreMihomo`](../internal/proxy/core_integration_test.go) 验证首次启动, 热重载, 智能分流, 全局代理, 故障转移和分组变空后的直连.
- [`TestCoreMihomoSubscriptionAuth`](../internal/proxy/core_auth_test.go) 验证 HTTP Basic Auth 订阅的首次下载, 定时更新, 手动刷新和认证失败后保留节点.
- [`TestCoreMihomoSubscriptionHours`](../internal/proxy/core_subscription_update_test.go) 用不同缓存时间验证内核启动时按各订阅的更新周期刷新, 并检查手动更新.
- [`TestCoreMihomoRuleUpdate`](../internal/proxy/core_rule_update_test.go) 模拟规则源直连失败, 验证订阅出口手动更新, 分组出口定时更新和分组变空后保留本地规则.
- [`TestCoreMihomoNodeDNS`](../internal/proxy/core_node_dns_test.go) 用独立解析器核对订阅首次下载、自动更新、手动更新、节点连接及普通直连域名的解析路径.
- [`TestCoreMihomoDNSTunnels`](../internal/proxy/core_dns_test.go) 核对两个回环隧道的出口, 以及空分组和未知来源的拒绝行为.

执行 `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go test -c -o build/dns-proxy.test ./internal/proxy`, 将测试程序放到 OpenWrt 调试机的私有临时目录. 在该目录运行 `CAPYBARA_TEST_MIHOMO=/opt/capybara/proxy/mihomo ./dns-proxy.test -test.run '^TestPlatform(NodeDNS|NodeDNSWAN|SystemDoH|DNSRelay|Lifecycle|Netfilter|Traffic)$' -test.v`. [节点与订阅 DNS 测试](../internal/proxy/node_dns_linux_test.go) 使用本地 TLS 证书和独立 WAN DNS 验证顺序切换、全部故障时按需回退及恢复. [DNS 转发集成测试](../internal/proxy/relay_linux_test.go)使用独立网络命名空间, 真实 Mihomo 和模拟 HTTPS 上游, 验证切换系统 DNS, 多出口隔离, 本地解析和空分组直连. [系统 DoH 集成测试](../internal/proxy/doh_linux_test.go) 验证无代理时的失败、按服务商选择出口、dnsmasq 转发、TCP 与 UDP 查询、切换分组和空分组拒绝.

[代理流量集成测试](../internal/proxy/traffic_linux_test.go)使用两个模拟设备和两个含同名节点的订阅, 核对上下行计数, 订阅切换和卡皮巴拉自身的四类用量. 单独编译 `./internal/proxy/meter` 的测试程序后, 设置 `CAPYBARA_TEST_PROXY_METER=1` 并运行 `-test.run '^TestProxyMeterOpenWrt$' -test.v` 可验证已知长度的 UDP 包, 路由掩码冲突和计数表恢复. 这两项测试均在独立网络命名空间内运行.

在隔离的 OpenWrt 测试机上, 按[环境要求](proxy.md#openwrt-环境与排查)安装并启用服务. 用两台 LAN 客户端分别选择全局代理和直连, 对同一公网 HTTP 目标建立新连接, 核对上游代理收到的请求. 停止卡皮巴拉主服务, 重载 fw4, 让设备重新获取地址, 再重启路由器, 每步复查出口和策略路由. 停用代理后确认两台设备均直连.

### Mihomo 内核更新测试

以下命令分别查询官方稳定版, 以及用本地安装包和模拟旧版在临时目录验证更新和回退. 在 Linux ARM64 上运行时还会执行新内核的 `-v` 核对版本和平台.

```sh
CAPYBARA_TEST_MIHOMO_LATEST=1 go test ./internal/proxy -run '^TestLatestKernelOfficial$' -count=1 -v
CAPYBARA_TEST_ARM64_MIHOMO_GZ="$PWD/build/mihomo-linux-arm64-v1.19.35.gz" go test ./internal/proxy -run '^Test(ProxyRelease|Kernel.*)$' -count=1 -v
```

## 发布版本

在 `mebtte/capybara` 仓库为包含源码和[发布工作流](../.github/workflows/release.yml)的提交新建 `x.y.z` 格式的标签, 例如 `1.2.3`. 三段均为十进制数字. GitHub Actions 先审计前端锁文件中的生产和开发依赖. 出现 `critical` 级别的告警或审计失败时, 发布流程会停止. 审计通过后执行 `make test build`, 成功后创建同名 GitHub Release, 自动生成发布说明并上传带版本号的压缩包.

标签 `1.2.3` 对应 `build/capybara-1.2.3-linux-arm64.tar.gz`. 在线更新器按发布标签匹配包名. 压缩包根目录只包含 `capybara`, 属主和组为 `root:root` (UID 和 GID 均为 0), 权限为 `0755`. 构建时会核对这些属性和解包后的程序内容.

[发布脚本](../deploy/release.py)在构建前分页读取 GitHub Releases, 筛选低于目标版本的正式版, 按三段数字降序去重, 取前 30 个作为直接升级的来源. 草稿和预发布跳过. 名单中仍有 0.0.1 至 0.0.6 时, 同时上传内容相同的旧名附件 `capybara-linux-arm64.tar.gz`, 供这些版本的更新器使用.

工作流通过 `CAPYBARA_UPGRADE_FROM` 将同一份名单编入程序并写入发布说明首行, 例如 `<!-- capybara-upgrade-from:1.0.2,1.0.1 -->`. 编辑发布说明时保留这一行. 检查更新时从这行读取名单, 试运行时用程序内置的名单复核. 发布前核对即将移出名单的版本, 移除仅用于这些旧版本的兼容代码和测试. 仍可由受支持版本保留下来的旧数据格式和配置继续按实际内容迁移.

本地执行 `make build` 时默认使用当前提交上最高的 `x.y.z` 标签, 缺少匹配标签时显示 "开发版", 生成 `build/capybara-linux-arm64.tar.gz`. 执行 `make deploy-dev` 时始终构建并部署开发版, 包括当前提交带有发布标签的情况.
