import { isRevision } from "./revision.ts";
import { validMAC, type DeviceScope } from "./devices.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";
import { routerClock, validRouterTime } from "./time.ts";
import { archiveIssue, type ArchiveIssue } from "./trafficArchive.ts";

export type Bytes = { upload: number; download: number };
type TrafficState = "ready" | "loading" | "incomplete";
export type DailyTraffic = { date: string } & (
  | ({ state: "ready" | "incomplete" } & Bytes)
  | { state: "loading" | "incomplete" | "unavailable" }
);

export interface TrafficStorage {
  overdueDays?: number;
  lowSpaceBytes?: number;
}

export interface TrafficHistory {
  start: string;
  resetAt?: string;
  legacyUntil?: string;
  storage?: TrafficStorage;
  archiveIssue?: ArchiveIssue;
  // 第五档在含 daily 的响应中表示近 90 天, 在旧版响应中表示长期累计.
  totals: [Bytes, ...(Bytes | null)[]];
  states: TrafficState[];
  daily?: DailyTraffic[];
}

export interface DeviceTraffic extends TrafficHistory {
  mac: string;
  classified?: boolean;
  meterUnavailable?: boolean;
  trafficInternet?: TrafficHistory;
  trafficLAN?: TrafficHistory;
}

export function deviceHistory(data: DeviceTraffic, scope: DeviceScope) {
  return scope === "traffic" ? data : data[scope];
}

export function validBytes(value?: Bytes | null): value is Bytes {
  if (!value) return false;
  return Number.isSafeInteger(value.upload) && value.upload >= 0
    && Number.isSafeInteger(value.download) && value.download >= 0;
}

// WiFi 和代理的增量统计保留已确认的部分用量. 只有统计完整时才能确认零流量.
export function confirmedTraffic(state: DailyTraffic["state"] | "missing", value?: Bytes | null, includePartial = true) {
  if (!value || state === "ready") return value ?? null;
  return includePartial && state === "incomplete" && value.download + value.upload > 0 ? value : null;
}

// 按归档所用的路由器本地日期计算窗口, 避免浏览器时区和缺档日期改变范围.
export function firstTrafficDate(start: string, days: number): string {
  return routerClock(start, (1 - days) * 86_400_000).toISOString().slice(0, 10);
}

function readDaily(rows: DailyTraffic[], start: string, current: Bytes, state: TrafficState, confirmed: boolean): DailyTraffic[] {
  // WAN 和设备当天缺少零点快照时, 首项只用于实时差分. 代理和 WiFi 可以保留已确认的部分.
  let previous = start.slice(0, 10);
  const daily: DailyTraffic[] = [state === "ready" || (confirmed && state === "incomplete")
    ? { date: previous, state, upload: current.upload, download: current.download }
    : { date: previous, state }];
  const first = firstTrafficDate(start, 90);
  for (const row of rows.slice(0, 90)) {
    if (typeof row?.date !== "string" || row.date >= previous || row.date < first
      || !validRouterTime(row.date + "T00:00:00Z")) continue;
    const { date, state } = row;
    previous = date;
    if ((state === "ready" || (confirmed && state === "incomplete")) && "upload" in row && validBytes(row)) {
      daily.push({ date, state, download: row.download, upload: row.upload });
    } else {
      daily.push({ date, state: state === "loading" || state === "unavailable" ? state : "incomplete" });
    }
  }
  return daily;
}

// WAN 和设备共用统计响应. 单独校验可选的历史数据, 状态页的其它读数独立可用.
export function readTrafficHistory(data?: TrafficHistory, confirmed = false): TrafficHistory | undefined {
  if (!data || !validRouterTime(data.start)
    || !Array.isArray(data.totals) || data.totals.length > 5 || !validBytes(data.totals[0])
    || (data.states !== undefined && (!Array.isArray(data.states)
      || !["ready", "incomplete", "loading"].includes(data.states[0])))) return;

  // 旧版响应默认各周期已就绪. 独立校验历史项, 用 null 区分占位值和有效的零流量.
  const totals: TrafficHistory["totals"] = [data.totals[0]];
  const states: TrafficState[] = [data.states?.[0] ?? "ready"];
  for (let i = 1; i < 5; i++) {
    const state = data.states === undefined ? "ready" : data.states[i];
    const value = data.totals[i];
    if ((state === "ready" || (confirmed && state === "incomplete")) && validBytes(value)) {
      totals.push(value);
      states.push(state);
    } else {
      totals.push(null);
      states.push(state === "loading" && i < data.totals.length ? "loading" : "incomplete");
    }
  }
  const result: TrafficHistory = { start: data.start, totals, states };
  if (Array.isArray(data.daily)) result.daily = readDaily(data.daily, data.start, totals[0], states[0], confirmed);
  if (data.resetAt !== undefined && validRouterTime(data.resetAt)) result.resetAt = data.resetAt;
  if (typeof data.legacyUntil === "string" && data.legacyUntil <= data.start.slice(0, 10)
    && validRouterTime(data.legacyUntil + "T00:00:00Z")) result.legacyUntil = data.legacyUntil;
  const issue = archiveIssue(data.archiveIssue);
  if (issue) result.archiveIssue = issue;
  // 两项告警独立校验. 分区可用空间为 0 时仍需提醒, 统计和速率照常更新.
  const { overdueDays, lowSpaceBytes } = data.storage ?? {};
  if (overdueDays !== undefined && Number.isSafeInteger(overdueDays) && overdueDays > 0) {
    result.storage = { overdueDays };
  }
  if (lowSpaceBytes !== undefined && Number.isSafeInteger(lowSpaceBytes) && lowSpaceBytes >= 0 && lowSpaceBytes < 4 * 1024 ** 2) {
    result.storage = { ...result.storage, lowSpaceBytes };
  }
  return result;
}

export async function loadTraffic(mac: string, signal?: AbortSignal): Promise<DeviceTraffic | null> {
  if (!validMAC(mac)) throw new SessionError(400, "traffic");
  const address = mac.toLowerCase();
  const response = await request(`/api/session/device-traffic?mac=${encodeURIComponent(address)}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "traffic");
  const data = await readJSON<DeviceTraffic>(response, "traffic");
  const history = readTrafficHistory(data, data?.classified === true);
  if (!history || !validMAC(data.mac) || data.mac.toLowerCase() !== address) throw responseError(response, "traffic", 0);
  const result: DeviceTraffic = { mac: address, ...history };
  if (data.classified === true) result.classified = true;
  if (data.meterUnavailable === true) result.meterUnavailable = true;
  for (const key of ["trafficInternet", "trafficLAN"] as const) {
    const sample = data[key];
    const part = readTrafficHistory(sample, true);
    if (part && part.start === history.start) result[key] = part;
  }
  return result;
}

// 单独读取重置基准, 当天的 nlbwmon 数据损坏时也能确认重置.
export async function loadResetRevision(mac: string, signal?: AbortSignal): Promise<string | null> {
  if (!validMAC(mac)) throw new SessionError(400, "trafficReset");
  const response = await request(`/api/session/traffic-reset?mac=${encodeURIComponent(mac.toLowerCase())}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "trafficReset");
  const data = await readJSON<{ revision: string }>(response, "trafficReset");
  if (!isRevision(data?.revision)) throw responseError(response, "trafficReset", 0);
  return data.revision;
}

// 仅从设备的确认弹窗提交一次, 读取统计的自动重试只适用于 GET.
export async function resetTraffic(mac: string, revision: string): Promise<true | "pending" | null> {
  if (!validMAC(mac) || !isRevision(revision)) throw new SessionError(400, "trafficReset");
  const response = await request("/api/session/traffic-reset", "POST", { mac: mac.toLowerCase(), revision });
  if (response.status === 412 && response.headers.get("X-Capybara-Reset-Changed") === "1") {
    throw responseError(response, "resetChanged");
  }
  if (response.status === 401) return null;
  // 当天计数损坏时, 服务端已记录重置请求, 会在下一次有效采样时建立基线.
  if (response.status === 202) return "pending";
  if (response.status !== 204) throw responseError(response, "trafficReset", response.ok ? 0 : response.status);
  return true;
}

// 临时故障逐步延长重试间隔. 安装、启动和计费周期配置交由服务修复按钮处理.
export function trafficRetryDelay(status: number, attempt: number): number | null {
  return [0, 408, 429, 500, 503, 504].includes(status) ? Math.min(30_000, 2000 * 2 ** attempt) : null;
}

export function transferRate(prev: DeviceTraffic, next: DeviceTraffic, elapsedMs: number, scope: DeviceScope = "traffic"): Bytes | null {
  // 同一设备和统计日内按相同基准取差值. 找回零点快照后重新采样.
  const a = deviceHistory(prev, scope), b = deviceHistory(next, scope);
  if (!a || !b || prev.meterUnavailable || next.meterUnavailable || prev.mac !== next.mac || prev.classified !== next.classified ||
    a.states[0] !== b.states[0] || b.states[0] === "loading" || a.resetAt !== b.resetAt
    || Date.parse(prev.start) !== Date.parse(next.start)
    || !Number.isFinite(elapsedMs) || elapsedMs < 1 || elapsedMs > 120_000) return null;
  const upload = b.totals[0].upload - a.totals[0].upload;
  const download = b.totals[0].download - a.totals[0].download;
  if (upload < 0 || download < 0) return null;
  return { upload: upload * 1000 / elapsedMs, download: download * 1000 / elapsedMs };
}

const units = ["B", "KB", "MB", "GB", "TB"];

export function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value < 0) return "-";
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${Number(value.toFixed(2))} ${units[unit]}`;
}
