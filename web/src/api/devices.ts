import { readJSON, request, responseError, SessionError } from "./session.ts";
import { validDeviceAlias } from "./alias.ts";
import { validUnicastIPv4 } from "./ipv4.ts";
import { isRevision } from "./revision.ts";
import { validRouterTime } from "./time.ts";

export const deviceScopes = ["traffic", "trafficInternet", "trafficLAN"] as const;
export type DeviceScope = typeof deviceScopes[number];
type UsageKey = `${DeviceScope}7d`;

export interface Device {
  mac: string;
  hostname: string;
  alias?: string;
  online: boolean;
  traffic7d?: number;
  trafficInternet7d?: number;
  trafficLAN7d?: number;
  blocked?: boolean;
  proxyConfigured?: boolean;
  proxyMode?: "smart" | "global";
  proxyRunning?: boolean;
  limitConfigured?: boolean;
  limitActive?: boolean;
  observedSeconds?: number;
  // 仅有手动配置的设备可能没有历史快照. 最后在线时间以 Unix 秒计.
  lastSeen?: number;
  lastAddresses?: string[];
  forgetRevision?: string;
  addresses: string[];
  // DHCP 预留地址独立于设备此刻正在使用的地址.
  fixedIp?: string;
  connection: "wifi" | "wired" | "unknown";
  interface: string;
  ssid: string;
  band?: string;
  signal: number | null;
  connectedSeconds: number | null;
}

export interface DeviceSnapshot {
  devices: Device[];
  routerTime?: string;
  timeZone?: string;
}

// 别名仅用于展示, DHCP 编辑和按原名搜索仍使用 hostname.
export function deviceName(device: Pick<Device, "alias" | "hostname">, fallback = "未知设备"): string {
  return device.alias || device.hostname || fallback;
}

export function validMAC(mac: string): boolean {
  // 以非零单播地址作为设备标识, 首字节最低位为 0.
  return typeof mac === "string" && /^(?:[a-f0-9]{2}:){5}[a-f0-9]{2}$/i.test(mac)
    && mac !== "00:00:00:00:00:00" && (Number.parseInt(mac.slice(0, 2), 16) & 1) === 0;
}

function validLastSeen(value: number) {
  return Number.isSafeInteger(value) && value > 0 && value <= 253402300799;
}

function validAddresses(value: string[]) {
  return Array.isArray(value) && value.every(address => typeof address === "string" && address.length > 0);
}

function readDevice(row: Device, response: Response): Device {
  if (!validMAC(row?.mac)
    || typeof row.hostname !== "string" || typeof row.interface !== "string" || typeof row.ssid !== "string"
    || (row.alias !== undefined && !validDeviceAlias(row.alias))
    || (row.band !== undefined && typeof row.band !== "string")
    || (row.fixedIp !== undefined && !validUnicastIPv4(row.fixedIp))
    || (row.online !== undefined && typeof row.online !== "boolean")
    || (row.blocked !== undefined && typeof row.blocked !== "boolean")
    || (row.proxyConfigured !== undefined && typeof row.proxyConfigured !== "boolean")
    || (row.lastSeen !== undefined && !validLastSeen(row.lastSeen))
    || (row.lastAddresses !== undefined && !validAddresses(row.lastAddresses))
    || (row.forgetRevision !== undefined && (row.online !== false || row.blocked || !isRevision(row.forgetRevision)))
    || !validAddresses(row.addresses)
    || !["wifi", "wired", "unknown"].includes(row.connection)
    || (row.signal !== null && !Number.isSafeInteger(row.signal))
    || (row.connectedSeconds !== null && (!Number.isSafeInteger(row.connectedSeconds) || row.connectedSeconds < 0))) {
    throw responseError(response, "devices", 502);
  }
  // 旧版接口仅返回在线设备. 离线设备的上次地址只用于展示和搜索.
  const online = row.online ?? true;
  const device: Device = {
    mac: row.mac.toLowerCase(), hostname: row.hostname, addresses: online ? row.addresses : [], connection: row.connection,
    interface: row.interface, ssid: row.ssid, online, signal: online ? row.signal : null,
    connectedSeconds: online ? row.connectedSeconds : null,
  };
  if (row.alias) device.alias = row.alias;
  if (row.blocked !== undefined) device.blocked = row.blocked;
  if (row.proxyConfigured !== undefined) device.proxyConfigured = row.proxyConfigured;
  if (row.proxyConfigured && (row.proxyMode === "smart" || row.proxyMode === "global")) device.proxyMode = row.proxyMode;
  if (row.limitConfigured === true) device.limitConfigured = true;
  if (online && device.proxyConfigured && typeof row.proxyRunning === "boolean") device.proxyRunning = row.proxyRunning;
  if (online && device.limitConfigured && typeof row.limitActive === "boolean") device.limitActive = row.limitActive;
  if (online && row.connectedSeconds === null && row.observedSeconds !== undefined &&
    Number.isSafeInteger(row.observedSeconds) && row.observedSeconds >= 0) device.observedSeconds = row.observedSeconds;
  if (row.lastSeen !== undefined) device.lastSeen = row.lastSeen;
  if (!online && row.lastAddresses !== undefined) device.lastAddresses = row.lastAddresses;
  if (row.forgetRevision !== undefined) device.forgetRevision = row.forgetRevision;
  if (row.fixedIp !== undefined) device.fixedIp = row.fixedIp;
  if (row.band !== undefined) device.band = row.band;
  return device;
}

export async function loadDevices(signal?: AbortSignal): Promise<DeviceSnapshot | null> {
  const response = await request("/api/session/devices", "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "devices");
  const data = await readJSON<DeviceSnapshot & Partial<Record<UsageKey, Record<string, number>>>>(response, "devices");
  if (!Array.isArray(data?.devices) || (data.routerTime !== undefined && !validRouterTime(data.routerTime))) {
    throw responseError(response, "devices", 502);
  }
  const snapshot: DeviceSnapshot = { devices: data.devices.map(row => readDevice(row, response)), routerTime: data.routerTime };
  // 汇总值按 MAC 匹配. 数据缺失时保留设备行, 零字节是有效的统计结果.
  for (const device of snapshot.devices) {
    for (const scope of deviceScopes) {
      const key: UsageKey = `${scope}7d`;
      const bytes = data[key]?.[device.mac];
      if (bytes !== undefined && Number.isSafeInteger(bytes) && bytes >= 0) device[key] = bytes;
    }
  }
  if (typeof data.timeZone === "string" && data.timeZone.length <= 128) snapshot.timeZone = data.timeZone;
  return snapshot;
}

export async function forgetDevice(mac: string, revision: string): Promise<true | null> {
  if (!validMAC(mac) || !isRevision(revision)) throw new SessionError(400, "deviceForget");
  // 提交打开确认弹窗时的设备版本, 为 DHCP 和限速规则的应用预留时间.
  const response = await request("/api/session/device-forget", "POST",
    { mac: mac.toLowerCase(), revision }, AbortSignal.timeout(120_000));
  if (response.status === 401) return null;
  if (response.status !== 204) throw responseError(response, "deviceForget", response.ok ? 0 : response.status);
  return true;
}
