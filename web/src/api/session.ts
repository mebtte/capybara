import type { DnsCommand } from "./dnsRules";
import type { EnhancedCommand } from "./dnsStats";
import type { HostList } from "./hosts";
import type { DohCommand, DohTest } from "./doh";
import type { HostnameUpdate } from "./hostname";
import type { DeviceAliasUpdate } from "./deviceAlias";
import type { DeviceBlockUpdate } from "./deviceBlocks";
import type { DeviceHostname } from "./deviceHostname";
import type { DeviceIPUpdate } from "./deviceIP";
import type { DeviceLimitUpdate } from "./limits";
import type { FirmwareCommand } from "./firmware";
import type { RecoveryCommand } from "./recovery";
import type { ProxyCommand } from "./proxy";
import type { TaskCommand, TaskEndpoint } from "./tasks";
import type { TrafficHistory } from "./traffic";
import type { UpdateCommand } from "./update";
import type { SyncCommand, WebDAVCommand } from "./webdav";
import type { WiFiAccess, WiFiInput, WiFiRadioInput, WiFiRef, WiFiUpdate } from "./wifi";

export interface NetworkInterface {
  up: boolean;
  address: string;
  protocol: string;
  device: string;
  uptime: number;
  // WAN 接口两次采样之间的平均字节数/秒.
  rate?: { download: number; upload: number };
  // WAN 网络设备的原生累计字节计数, 接口重建后可能归零.
  traffic?: { download: number; upload: number };
}

export interface Session {
  user: "root";
  // WAN 日统计随状态一起刷新, 接口累计计数单独保存在 system.wan.traffic.
  wanTraffic?: TrafficHistory;
  // 卡皮巴拉服务进程的有效 UID 和对应的系统用户名.
  runtimeUser?: { uid: number; name?: string };
  system: {
    hostname: string;
    model: string;
    version: string;
    kernel: string;
    target: string;
    uptime: number;
    // 路由器当前在线的逻辑核心数和整体使用率 (0 到 100).
    cpuCores?: number;
    cpuUsage?: number;
    memoryTotal: number;
    memoryFree: number;
    memoryAvailable: number;
    // 根文件系统容量, 和内存一样以字节为单位.
    disk?: { used: number; total: number };
    wifiCount?: number;
    deviceCount?: number;
    lan: NetworkInterface;
    wan: NetworkInterface;
  };
}

type Action = "session" | "proxy" | "webdav" | "tasks" | "hostname" | "saveHostname" | "rebootNow" | "power" | "timezone" | "saveTimezone"
  | "dnsRules" | "dnsStats" | "hosts" | "saveHosts" | "doh" | "devices" | "deviceAlias" | "deviceBlocks" | "deviceHostname" | "deviceIP" | "deviceForget"
  | "traffic" | "proxyTraffic" | "trafficSetup" | "trafficArchive" | "trafficReset" | "resetChanged"
  | "wifi" | "wifiEdit" | "wifiDelete" | "wifiRadio" | "wifiRecovered" | "wifiHealth"
  | "limits" | "logs" | "settings" | "update" | "firmware" | "firmwareRecovery" | "firmwareUpdate" | "recovery";
type SystemSettings = {
  "/api/session/hostname": HostnameUpdate;
  "/api/session/hosts": HostList;
  "/api/session/device-hostname": DeviceHostname;
  "/api/session/device-ip": DeviceIPUpdate;
  "/api/session/device-blocks": DeviceBlockUpdate;
  "/api/session/timezone": { zone: string; revision: string };
};
type Endpoint = "/api/session" | "/api/session/proxy" | TaskEndpoint | keyof SystemSettings
  | `/api/session/proxy-traffic?${string}`
  | "/api/session/webdav" | "/api/session/proxy/rules-sync" | "/api/session/proxy/outlets-sync" | "/api/session/hosts/sync"
  | "/api/session/dns-rules" | `/api/session/dns-rules/lookup?name=${string}` | "/api/session/dns-subscriptions/sync"
  | `/api/session/dns-stats?range=${string}`
  | "/api/session/doh" | "/api/session/doh/setup" | "/api/session/doh/test"
  | "/api/session/reboot" | "/api/session/tasks/reboot" | "/api/session/power-history"
  | "/api/session/tasks/backup" | "/api/session/tasks/remote" | "/api/session/tasks/restore"
  | `/api/session/device-hostname?mac=${string}` | `/api/session/device-ip?mac=${string}`
  | "/api/session/devices" | "/api/session/device-rates" | "/api/session/device-alias" | "/api/session/device-forget"
  | `/api/session/device-rates?scope=${"trafficInternet" | "trafficLAN"}`
  | `/api/session/device-traffic?mac=${string}` | "/api/session/traffic-setup" | "/api/session/traffic-archive"
  | "/api/session/traffic-reset" | `/api/session/traffic-reset?mac=${string}`
  | "/api/session/recovery" | "/api/session/wifi" | "/api/session/wifi-health" | "/api/session/device-limits"
  | "/api/session/logs" | "/api/session/wifi-radio" | "/api/session/settings" | "/api/session/update" | "/api/session/firmware";
type WiFiUpdateBody = Omit<WiFiUpdate, "access"> & {
  access?: WiFiUpdate["access"] & { expectedAccess: WiFiAccess & { gateway: string } };
};
type WiFiTarget = Omit<WiFiRef, "secondary"> & { expectedRadios: string[] };
type WiFiBody = (Omit<WiFiInput, "radio" | "secondary"> & WiFiAccess & { radio: string | string[] })
  | Pick<WiFiRef, "id" | "revision">
  | WiFiTarget | (WiFiTarget & WiFiAccess) | (WiFiTarget & { radios: string[] }) | (WiFiTarget & { enabled: boolean })
  | (WiFiTarget & { newSSID: string; password?: string })
  | (WiFiTarget & { update: WiFiUpdateBody })
  | (WiFiRadioInput & { id: string; revision: string });

// 操作相关提示优先于通用提示, 所有错误均使用本地文案.
const hostErrors = { 400: "主机记录无效, 请检查域名和 IP 地址", 409: "域名与已有 DNS 记录冲突" };
const trafficMismatch = "nlbwmon 实际使用的统计周期或存储目录与已保存的配置不一致. 修复时将保存当前统计并重启 nlbwmon";
const errors: Record<Action, Partial<Record<number, string>>> = {
  tasks: {
    0: "定时任务响应异常, 请重新加载",
    400: "任务参数无效, 请核对任务内容和运行计划",
    404: "任务或运行记录已删除",
    409: "任务配置有冲突, 请核对任务文件和 cron 中的卡皮巴拉任务",
    412: "任务或系统时区已变化, 请核对后重新确认",
    413: "脚本或运行计划过大",
    423: "任务或系统正在忙, 请稍后重试",
    424: "缺少运行组件, 请检查 cron 服务和任务所需的 ubus 或脚本解释器",
    500: "配置恢复失败, 请到设置页核对系统恢复进度",
    503: "定时任务暂时不可用, 请稍后重试",
  },
  webdav: {
    0: "WebDAV 响应异常, 请重新加载",
    400: "WebDAV 请求无效, 请检查后重试",
    412: "WebDAV 设置或同步内容已变化, 请核对最新状态后重新确认",
    423: "系统正在处理其他任务, 请稍后重试",
    424: "缺少任务所需的解释器或 ubus, 请检查路由器上的运行组件",
    503: "WebDAV 同步暂时不可用, 请稍后重试",
  },
  proxyTraffic: {
    0: "代理流量响应异常, 请重新加载",
    400: "请核对统计范围和筛选条件",
    503: "代理流量暂时无法读取, 请稍后重试",
  },
  proxy: {
    0: "代理服务响应异常, 请重新加载",
    400: "代理配置无效, 请检查后重试",
    409: "代理配置冲突, 请核对后重试",
    412: "代理配置已变化, 请核对最新状态后重新确认",
    413: "安装包或配置过大",
    423: "系统正在处理其他任务, 请稍后重试",
    503: "代理服务暂时不可用, 请稍后重试",
  },
  recovery: {
    0: "恢复状态响应异常, 请重新加载",
    400: "恢复请求无效, 请重新加载",
    412: "恢复状态已变化, 请核对后重新确认",
    503: "系统繁忙, 请稍后重试",
  },
  settings: {
    0: "运行端口响应异常, 请重新加载",
    400: "请选择 1 到 65535 之间且浏览器允许访问的端口",
    409: "端口已被占用, 请选择其他端口",
    412: "运行端口已变化, 请重新加载后再次确认",
    422: "启动参数已指定运行端口, 请检查 -listen 设置",
    503: "运行端口暂时无法读取或更改, 请检查防火墙和系统日志后重试",
  },
  update: {
    0: "更新状态响应异常, 请重新加载",
    400: "更新请求无效, 请重新检查版本",
    409: "更新状态已变更, 请核对最新版本和出口后重试",
    422: "在线更新需要安装在 /usr/bin/capybara 的 Linux ARM64 正式版",
    424: "更新出口不可用, 请检查 Mihomo 服务与节点或更换出口后重试",
    503: "服务繁忙, 请稍后重试",
  },
  firmware: {
    0: "固件更新状态响应异常, 请重新加载",
    400: "固件更新请求无效, 请重新加载",
    412: "固件更新状态已变化, 请核对后重新确认",
    422: "当前系统暂时无法在线更新固件, 请重新加载查看原因",
    423: "系统繁忙, 请稍后重试",
    503: "固件更新暂时不可用, 请稍后重试",
  },
  firmwareRecovery: { 423: "请先在设置页完成系统恢复, 再确认安装固件" },
  firmwareUpdate: { 423: "请先在设置页完成卡皮巴拉更新, 再确认安装固件" },
  logs: {
    0: "日志数据格式异常, 请稍后重试",
    400: "日志设置无效, 请检查后重试",
    412: "调试日志状态已变化, 请核对最新状态后再次确认",
    429: "日志读取过于频繁, 请稍后重试",
    503: "日志服务暂时不可用, 请稍后重试",
  },
  session: {
    401: "密码错误, 请重新输入",
    429: "登录尝试过于频繁, 请稍后再试",
    503: "暂时无法连接 OpenWrt, 请稍后重试",
  },
  hostname: { 0: "设备名响应异常, 请重新加载", 503: "设备名加载失败, 请稍后重试" },
  saveHostname: {
    400: "名称格式无效",
    409: "设备名保存结果待确认, 请重试",
    412: "设备名已发生变化, 请重新加载后核对",
    423: "OpenWrt 有待应用的系统配置, 请处理后重试",
    503: "设备名保存失败, 请稍后重试",
  },
  rebootNow: {
    409: "重启任务配置有冲突, 请核对任务和 cron 配置",
    412: "重启任务已变更, 请核对最新任务后重新确认",
    424: "缺少 ubus, 请核对 OpenWrt 系统组件",
    423: "系统忙, 请稍后重试.",
    429: "已收到重启请求, 请稍后查看路由器状态",
    503: "重启请求失败, 请稍后重试",
  },
  power: { 503: "开关机记录加载失败, 请稍后重试" },
  timezone: { 400: "时区无效", 503: "时区加载失败, 请稍后重试" },
  saveTimezone: {
    400: "时区无效",
    409: "时区或 cron 服务的恢复结果待确认, 系统将自动重试. 可查看系统日志",
    412: "系统时区已变化, 请核对最新时区后再次确认",
    502: "cron 服务重启失败, 已恢复原时区和 cron 服务状态. 请稍后重试",
    503: "时区保存失败, 请稍后重试",
  },
  hosts: { ...hostErrors, 503: "主机记录加载失败, 请稍后重试" },
  dnsStats: {
    0: "DNS 统计响应异常, 请重新加载",
    400: "请核对 DNS 统计范围和设置",
    404: "请更新卡皮巴拉以查看 DNS 统计",
    412: "增强统计已在另一端更改, 请核对最新状态后重新确认",
    423: "DNS 统计正在更新, 请稍后重试",
    503: "DNS 统计暂时不可用, 请稍后重试",
  },
  dnsRules: {
    0: "域名规则响应异常, 请重新加载",
    400: "请核对域名规则或订阅配置",
    409: "域名规则与已有配置冲突, 请核对后重试",
    412: "域名规则或订阅已变化, 请重新加载后核对",
    423: "域名规则正在更新, 请稍后重试",
    503: "域名规则暂时不可用, 请稍后重试",
  },
  doh: {
    0: "加密 DNS 响应异常, 请重新加载",
    400: "请核对服务商地址, 引导 DNS 和测试域名",
    409: "DNS 配置存在冲突, 请核对 OpenWrt 设置",
    412: "加密 DNS 配置已变化, 请核对最新配置后重新确认",
    423: "DNS 配置正在变更, 请稍后重试",
    429: "正在测试 DNS, 请稍后重试",
    503: "加密 DNS 服务繁忙, 请稍后重试",
    504: "DNS 测试超时, 请稍后重试",
  },
  saveHosts: {
    ...hostErrors,
    412: "域名映射已发生变化, 请重新加载后再确认",
    423: "OpenWrt 有待应用的 DHCP 配置, 请先处理这些更改后重试",
    503: "主机记录保存失败, 请稍后重试",
  },
  devices: { 502: "设备列表响应异常, 请重新加载", 503: "设备列表加载失败, 请稍后重试" },
  deviceAlias: {
    0: "设备别名响应异常, 请刷新设备列表",
    400: "MAC 地址或设备别名无效",
    404: "设备已移除, 请刷新设备列表",
    412: "设备别名已变化, 请核对后再次确认",
    424: "设备清理待恢复, 请到设置页查看进度",
    503: "设备别名保存失败, 请稍后重试",
  },
  deviceForget: {
    0: "清除结果待确认, 请刷新设备列表",
    400: "设备信息无效, 请刷新设备列表",
    412: "设备状态或配置已变化, 请核对最新状态后重新确认",
    422: "设备配置存在冲突, 请核对 OpenWrt 中的 DHCP 和限速配置",
    424: "设备清理待恢复, 请到设置页查看进度",
    503: "暂时无法清理设备, 请稍后重试",
  },
  deviceBlocks: {
    0: "黑名单响应异常, 请重新加载",
    400: "MAC 地址, 拉黑状态或备注无效",
    409: "WiFi 配置已变化或有待应用的更改, 请重新加载后核对",
    412: "该设备的拉黑状态或备注已变化, 请核对后再操作",
    422: "WiFi 的 MAC 过滤配置存在冲突, 请在 LuCI 中核对后重试",
    424: "WiFi 配置等待恢复, 可在设置页查看进度",
    500: "WiFi 配置回滚失败, 请通过有线 LAN 在 LuCI 中核对无线设置",
    503: "黑名单暂时无法读取或更改, 请稍后重试",
  },
  deviceIP: {
    0: "固定 IP 响应异常, 请重新加载",
    400: "MAC 地址或 IPv4 地址无效",
    409: "此 IP 地址已被占用, 请换一个地址",
    412: "该设备的固定 IP 已变化, 请核对后再次确认",
    416: "请重新加载可用网段, 选择设备地址时避开网关, 网络地址和广播地址",
    422: "请在 LuCI 中核对此设备的静态租约, 确保一个 MAC 地址对应一个 IPv4 地址",
    423: "OpenWrt 有待应用的 DHCP 配置, 请先处理这些更改后重试",
    424: "固定 IP 配置等待恢复, 可在设置页查看进度",
    503: "固定 IP 暂时无法读取或更改, 请稍后重试",
  },
  deviceHostname: {
    0: "设备名响应异常, 请重新加载",
    400: "MAC 地址或设备名无效",
    409: "该设备名已被占用, 请使用其他名称",
    412: "设备名已变化, 请核对后再次确认",
    422: "请先在 LuCI 中检查该设备的 DHCP 静态租约, 确保它单独对应一个 MAC 地址",
    423: "OpenWrt 有待应用的 DHCP 配置, 请先处理这些更改后重试",
    424: "设备名配置等待恢复, 可在设置页查看进度",
    503: "设备名暂时无法读取或更改, 请稍后重试",
  },
  limits: {
    0: "设备限速数据格式异常, 请稍后重试",
    400: "MAC 地址或限速值无效",
    409: "限速保存结果待确认, 系统将自动重试. 请稍后刷新并查看日志",
    412: "该设备的限速已变化, 请重新加载后再次确认",
    424: "当前系统或局域网配置缺少 nftables 限速支持",
    503: "设备限速暂时不可用, 请稍后重试",
  },
  wifi: {
    0: "WiFi 配置响应格式异常, 请稍后重试",
    400: "WiFi 配置无效, 请检查后重试",
    409: "WiFi 配置冲突, 请检查同名网络, 无线设备状态或局域网配置",
    422: "有 WiFi 仍与有线 LAN 共用网段, 请先为这些 WiFi 启用独立网段",
    424: "WiFi 编辑等待恢复, 系统将自动重试. 请稍后刷新再试",
    500: "WiFi 配置回滚失败, 请通过有线 LAN 在 LuCI 中核对无线和防火墙设置",
    503: "WiFi 操作暂时失败, 请稍后重试",
  },
  wifiEdit: { 409: "WiFi 配置冲突, 本次修改已取消" },
  wifiHealth: {
    0: "健康检查结果不完整, 请重新检查",
    400: "WiFi 信息无效, 请刷新列表后重试",
    409: "WiFi 配置已变化, 请重新加载列表后再检查",
    429: "路由器正在进行健康检查, 请稍后重试",
    503: "暂时无法读取 WiFi 状态, 请稍后重试",
  },
  wifiDelete: { 409: "WiFi 配置冲突, 已取消删除" },
  wifiRecovered: { 409: "上次 WiFi 编辑已恢复, 请刷新后重新确认本次操作" },
  wifiRadio: {
    0: "无线网卡响应格式异常, 请刷新后重试",
    400: "无线网卡设置无效, 请检查后重试",
    409: "无线网卡配置或关联的 WiFi 已变化, 请刷新后重新确认",
    500: "无线网卡配置回滚失败, 请通过有线 LAN 在 LuCI 中核对无线设置",
    503: "无线网卡设置暂时不可用, 请稍后重试",
  },
  traffic: {
    0: "设备流量数据格式异常, 请稍后重试",
    400: "MAC 地址无效",
    409: "请将 nlbwmon 设置为按天统计",
    412: trafficMismatch,
    424: "路由器尚未安装 nlbwmon",
    502: "nlbwmon 服务未运行",
    503: "设备流量加载失败, 请稍后重试",
    507: "流量重置待确认, 请稍后重试",
  },
  trafficSetup: {
    0: "流量统计设置状态异常, 请稍后重试",
    503: "流量统计设置暂时不可用, 请稍后重试",
  },
  trafficArchive: {
    0: "流量归档计划状态异常, 请稍后重试",
    400: "归档计划版本无效, 请刷新后重试",
    412: "归档计划已变化, 请核对后重新确认",
    503: "流量归档计划暂时无法修复, 请稍后重试",
  },
  resetChanged: { 412: "该设备的流量重置记录已变化, 请重新加载后再次确认" },
  trafficReset: {
    0: "暂时无法确认重置结果, 请重新加载流量统计后核对",
    400: "设备 MAC 地址或重置请求无效",
    403: "重置请求校验失败, 请刷新页面后重试",
    409: "请先将 nlbwmon 设置为按天统计",
    412: trafficMismatch + ". 修复后请重新确认重置",
    424: "请先安装并启用 nlbwmon",
    500: "保存重置记录失败, 请检查系统日志后重试",
    502: "请先启动 nlbwmon 服务",
    503: "系统忙或暂时无法读取当天流量, 请稍后重试",
    507: "暂时无法确认 nlbwmon 已保存该设备的流量计数. 原统计已保留, 请稍后重试",
  },
};

// 只在本地错误文案后附加符合约定的编号. 响应头和异步任务共用这项校验.
export function validRequestId(value: unknown): value is string {
  return typeof value === "string" && /^[0-9a-f]{16}$/.test(value);
}

export function withRequestId(text: string, id: unknown) {
  return validRequestId(id) ? `${text} (请求编号 ${id})` : text;
}

export class SessionError extends Error {
  readonly status: number;
  readonly action: Action;

  constructor(status: number, action: Action = "session", id?: string | null, rebootPending = false) {
    const text = rebootPending ? "路由器正在重启, 请稍后重试"
      : errors[action][status] ?? errors.session[status] ?? "连接失败, 请检查网络并重试";
    super(withRequestId(text, id));
    this.status = status;
    this.action = action;
  }
}

// 连续故障沿用已写入日志的编号. 当前请求仍有独立的 X-Request-ID.
export function logRequestId(response?: Response) {
  const grouped = response?.headers.get("X-Log-Request-ID");
  return validRequestId(grouped) ? grouped : response?.headers.get("X-Request-ID");
}

export function responseError(response: Response, action: Action = "session", status = response.status): SessionError {
  // 仅替换重启期间被拒绝的操作提示, 保留业务分类和日志编号.
  const rebootPending = status === 503 && response.status === 503 && action !== "rebootNow"
    && response.headers.get("X-Capybara-Reboot-Pending") === "1";
  return new SessionError(status, action, logRequestId(response), rebootPending);
}

// 仅访问同源管理接口. 浏览器负责管理会话 Cookie.
export async function request(
  path: Endpoint,
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE",
  body?: { password: string } | SystemSettings[keyof SystemSettings] | TaskCommand | DohCommand | DohTest
    | DeviceAliasUpdate | { mac: string; revision: string } | { expected: string } | RecoveryCommand | FirmwareCommand | ProxyCommand
    | WebDAVCommand | SyncCommand | Pick<SyncCommand, "action" | "revision"> | Record<string, never> | DnsCommand | EnhancedCommand
    | DeviceLimitUpdate | WiFiBody | { debug: boolean; expectedDebugUntil: string | null } | { port: number; expectedPort: number } | UpdateCommand,
  signal?: AbortSignal,
) {
  const headers = new Headers();
  if (method !== "GET") headers.set("X-Capybara-Request", "1");
  if (method === "POST" && path === "/api/session/traffic-reset") headers.set("X-Capybara-Confirm", "reset-device-traffic");
  if (body) headers.set("Content-Type", "application/json");
  return fetch(path, {
    method, headers, mode: "same-origin", referrerPolicy: "same-origin", cache: "no-store", redirect: "error",
    body: JSON.stringify(body),
    signal: signal ?? AbortSignal.timeout(15_000),
  });
}

// 时区保存时可能需要重载 cron, 为服务重载和结果核对预留时间.
export function saveSystemSetting<K extends keyof SystemSettings>(path: K, body: SystemSettings[K]) {
  const timeout = path === "/api/session/hostname" || path === "/api/session/hosts" ? 35_000 : 60_000;
  return request(path, "PUT", body, AbortSignal.timeout(timeout));
}

// JSON 格式异常使用本地状态 0, 保留 HTTP 状态用于判断服务运行情况.
export async function readJSON<T>(response: Response, action: Action): Promise<T> {
  try {
    return await response.json();
  } catch (error) {
    if (error instanceof SyntaxError) throw responseError(response, action, 0);
    throw error;
  }
}

async function read(response: Response): Promise<Session> {
  if (!response.ok) throw responseError(response);
  const session = await readJSON<Session>(response, "session");
  if (session?.user !== "root" || !session.system) throw responseError(response, "session", 502);
  return session;
}

export async function currentSession(signal?: AbortSignal) {
  const response = await request("/api/session", "GET", undefined, signal);
  return response.status === 401 ? null : read(response);
}

export async function login(password: string) {
  return read(await request("/api/session", "POST", { password }));
}

export async function logout() {
  const response = await request("/api/session", "DELETE");
  if (!response.ok && response.status !== 401) throw responseError(response);
}

export function validHostname(name: string): boolean {
  // 校验完整的单个主机名标签, 包括首尾空格和换行.
  return name.length >= 1 && name.length <= 63 && !/[^A-Za-z0-9-]/.test(name)
    && !name.startsWith("-") && !name.endsWith("-");
}

export function message(error: unknown) {
  return (error instanceof SessionError ? error : new SessionError(0)).message;
}
