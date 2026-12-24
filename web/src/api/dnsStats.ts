import { validRouterTime } from "./time.ts";
import { periods } from "./trafficPeriods.ts";
import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

export type Period = `${typeof periods[number]["days"]}d`;
export interface EnhancedCommand { revision: string; enhanced: boolean }
export interface Count { name: string; count: number }
const fields = ["queries", "blocked", "mapped", "allowed", "requests", "failures", "checks", "healthy",
  "latencyMs", "latencyCount", "fallbacks", "fallbackSeconds"] as const;
export type Point = Record<typeof fields[number], number> & { at: number; rules: boolean; doh: boolean; upstream: boolean };
export interface DnsStats extends EnhancedCommand {
  start: string;
  since: number;
  live: boolean;
  sampledAt: number;
  step: number;
  points: Point[];
  sources: Record<string, number>;
  subscriptionHits: Record<string, number>;
  hits: Record<string, number>;
  domains: Count[];
  devices: Count[];
  warning?: string;
}

function natural(n: number) {
  return Number.isSafeInteger(n) && n >= 0;
}

function timestamp(n: number) {
  return natural(n) && n < 8640000000000;
}

function validStats(data: DnsStats, days: number) {
  if (!isRevision(data?.revision) || typeof data.enhanced !== "boolean" || !timestamp(data.since)
    || typeof data.live !== "boolean" || !timestamp(data.sampledAt) || data.step !== 86400
    || !Array.isArray(data.points) || data.points.length !== days
    || !validRouterTime(data.start) || data.points.at(-1)?.at !== Date.parse(data.start) / 1000
    || (data.warning !== undefined && typeof data.warning !== "string")) return false;
  for (const [i, p] of data.points.entries()) {
    // 每个点是路由器当地的日界线. 夏令时切换会改变两个零点之间的秒数.
    if (!timestamp(p?.at) || p.at % 60 !== 0 ||
      [p.rules, p.doh, p.upstream].some(v => typeof v !== "boolean")) return false;
    if (i > 0) {
      const elapsed = p.at - data.points[i - 1].at;
      if (elapsed < 22 * 3600 || elapsed > 26 * 3600) return false;
    }
    // 有效样本中省略的计数按 0 处理. 三个采集标记各自决定相应曲线是否留空.
    for (const key of fields) {
      if (p[key] === undefined) p[key] = 0;
      if (!natural(p[key])) return false;
    }
    if (p.healthy > p.checks || p.blocked > p.queries) return false;
  }
  for (const key of ["sources", "subscriptionHits", "hits"] as const) {
    const map = data[key] ?? {};
    if (typeof map !== "object" || Array.isArray(map) || !Object.values(map).every(natural)) return false;
    data[key] = map;
  }
  for (const key of ["domains", "devices"] as const) {
    const rows = data[key] ?? [];
    if (!Array.isArray(rows) || rows.length > 20 || rows.some(r => typeof r?.name !== "string" || !r.name || !natural(r.count))) return false;
    data[key] = data.enhanced ? rows : [];
  }
  return true;
}

export async function dnsStats(period: Period, signal: AbortSignal, command?: EnhancedCommand) {
  const option = periods.find(p => p.days + "d" === period);
  if (!option || command && (!isRevision(command.revision) || typeof command.enhanced !== "boolean")) {
    throw new SessionError(400, "dnsStats");
  }
  const response = await request(`/api/session/dns-stats?range=${period}`, command ? "POST" : "GET", command, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "dnsStats");
  const data = await readJSON<DnsStats>(response, "dnsStats");
  if (!validStats(data, option.days)) throw responseError(response, "dnsStats", 0);
  return data;
}
