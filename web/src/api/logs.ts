import { readJSON, request, responseError, SessionError, validRequestId } from "./session.ts";
import { validRouterTime } from "./time.ts";

const endpoint = "/api/session/logs";
export const levels = ["ERROR", "WARN", "INFO", "DEBUG"] as const;
export const modules = {
  service: "服务", auth: "登录", system: "系统", devices: "设备管理", wifi: "WiFi", proxy: "代理",
  hosts: "自定义 host", dns: "加密 DNS", traffic: "流量统计", tasks: "定时任务", reboot: "系统重启", speed: "测速", http: "HTTP",
};

export interface LogEntry {
  time: string;
  level: typeof levels[number];
  module: keyof typeof modules;
  action: string;
  result: string;
  message: string;
  requestId?: string;
  reason?: string;
  durationMs?: number;
  status?: number;
  count?: number;
  exitCode?: number;
  version?: string;
  sizeBytes?: number;
}

export interface DebugState { serverTime: string; debugUntil: string | null }
export interface LogSnapshot extends DebugState { entries: LogEntry[] }

function readState(data: DebugState, response: Response): DebugState {
  if (!validRouterTime(data?.serverTime) || (data.debugUntil !== null && !validRouterTime(data.debugUntil))) {
    throw responseError(response, "logs", 0);
  }
  return { serverTime: data.serverTime, debugUntil: data.debugUntil };
}

function code(value: string) {
  return typeof value === "string" && /^[a-zA-Z0-9_.-]{1,96}$/.test(value);
}

// 仅提取日志接口约定的公开字段. 页面展示, 复制与导出都使用同一份校验结果.
function readEntry(row: LogEntry, response: Response): LogEntry {
  if (!validRouterTime(row?.time) || !levels.includes(row.level) ||
    typeof row.module !== "string" || !Object.hasOwn(modules, row.module) ||
    !code(row.action) || !row.action.startsWith(row.module + ".") || !code(row.result) || typeof row.message !== "string" ||
    !row.message || /\p{Cc}/u.test(row.message) || (row.requestId !== undefined && !validRequestId(row.requestId)) ||
    (row.reason !== undefined && !code(row.reason)) ||
    (row.version !== undefined && row.version !== "开发版" &&
      (typeof row.version !== "string" || !/^\d+\.\d+\.\d+$/.test(row.version)))) {
    throw responseError(response, "logs", 0);
  }
  const { time, level, module, action, result, message } = row;
  const entry: LogEntry = { time, level, module, action, result, message };
  for (const key of ["requestId", "reason", "version"] as const) {
    if (row[key] !== undefined) entry[key] = row[key];
  }
  for (const key of ["durationMs", "status", "count", "exitCode", "sizeBytes"] as const) {
    const value = row[key];
    if (value === undefined) continue;
    if (!Number.isSafeInteger(value) || (key === "status" && (value < 100 || value > 599)) ||
      (key === "exitCode" ? value < -1 || value > 255 : value < 0)) {
      throw responseError(response, "logs", 0);
    }
    entry[key] = value;
  }
  return entry;
}

export async function loadLogs(signal?: AbortSignal): Promise<LogSnapshot | null> {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "logs");
  const data = await readJSON<LogSnapshot>(response, "logs");
  const state = readState(data, response);
  if (!Array.isArray(data.entries)) throw responseError(response, "logs", 0);
  const entries = data.entries.map(row => readEntry(row, response))
    .sort((a, b) => Date.parse(b.time) - Date.parse(a.time)).slice(0, 200);
  return { ...state, entries };
}

export async function setDebug(debug: boolean, expectedDebugUntil: string | null): Promise<DebugState | null> {
  if (typeof debug !== "boolean" || (expectedDebugUntil !== null && !validRouterTime(expectedDebugUntil))) {
    throw new SessionError(400, "logs");
  }
  // 按服务端返回的原始时间戳核对调试时段, 保留纳秒精度.
  const response = await request(endpoint, "PUT", { debug, expectedDebugUntil });
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "logs");
  return readState(await readJSON<DebugState>(response, "logs"), response);
}
