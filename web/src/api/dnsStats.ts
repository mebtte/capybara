import { isRevision } from "./revision.ts";
import { readJSON, request, responseError, SessionError } from "./session.ts";

export const periods = {
  "1h": { name: "1 小时", step: 60, size: 60 },
  "24h": { name: "24 小时", step: 300, size: 288 },
  "7d": { name: "7 天", step: 3600, size: 168 },
  "30d": { name: "30 天", step: 86400, size: 30 },
};
export type Period = keyof typeof periods;
export interface EnhancedCommand { revision: string; enhanced: boolean }
export interface Count { name: string; count: number }
const fields = ["queries", "blocked", "mapped", "allowed", "requests", "failures", "checks", "healthy",
  "latencyMs", "latencyCount", "fallbacks", "fallbackSeconds"] as const;
export type Point = Record<typeof fields[number], number> & { at: number; rules: boolean; doh: boolean; upstream: boolean };
export interface DnsStats extends EnhancedCommand {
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

function validStats(data: DnsStats, period: Period) {
  if (!isRevision(data?.revision) || typeof data.enhanced !== "boolean" || !timestamp(data.since)
    || typeof data.live !== "boolean" || !timestamp(data.sampledAt) || data.step !== periods[period].step
    || !Array.isArray(data.points) || data.points.length !== periods[period].size
    || (data.warning !== undefined && typeof data.warning !== "string")) return false;
  for (const [i, p] of data.points.entries()) {
    if (!timestamp(p?.at) || i > 0 && p.at !== data.points[i - 1].at + data.step ||
      [p.rules, p.doh, p.upstream].some(v => typeof v !== "boolean")) return false;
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
  if (!Object.hasOwn(periods, period) || command && (!isRevision(command.revision) || typeof command.enhanced !== "boolean")) {
    throw new SessionError(400, "dnsStats");
  }
  const response = await request(`/api/session/dns-stats?range=${period}`, command ? "POST" : "GET", command, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "dnsStats");
  const data = await readJSON<DnsStats>(response, "dnsStats");
  if (!validStats(data, period)) throw responseError(response, "dnsStats", 0);
  return data;
}
