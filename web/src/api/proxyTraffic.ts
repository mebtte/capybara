import { validMAC } from "./devices.ts";
import { readJSON, request, responseError } from "./session.ts";
import { readTrafficHistory, validBytes, type Bytes, type TrafficHistory } from "./traffic.ts";

export type ProxyUsage = Bytes & { id: string; name: string; deleted?: boolean };
export interface ProxyTraffic {
  history: TrafficHistory;
  devices: ProxyUsage[];
  subscriptions: ProxyUsage[];
  features: ProxyUsage[];
  reason?: string;
}
export interface ProxyFilter {
  source?: string;
  subscription?: string;
}

export function validSource(id: string) {
  return id === "capybara" || validMAC(id);
}

export function validSubscription(id: string) {
  return /^s[0-9a-f]{16}$/.test(id);
}

function validRows(rows: ProxyUsage[], validID: (id: string) => boolean) {
  const seen = new Set<string>();
  return Array.isArray(rows) && rows.every(row => {
    if (!validBytes(row) || typeof row.id !== "string" || !validID(row.id) || seen.has(row.id)
      || typeof row.name !== "string" || (row.deleted !== undefined && typeof row.deleted !== "boolean")) return false;
    seen.add(row.id);
    return true;
  });
}

export async function loadProxyTraffic(query: string, signal: AbortSignal): Promise<ProxyTraffic | null> {
  const response = await request(`/api/session/proxy-traffic?${query}`, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (!response.ok) throw responseError(response, "proxyTraffic");
  const data = await readJSON<ProxyTraffic>(response, "proxyTraffic");
  const history = readTrafficHistory(data?.history, true);
  // 每项归属按稳定标识校验, 同名订阅和重建后的新订阅各自保留历史.
  if (!history?.daily || !validRows(data.devices, validSource)
    || !validRows(data.subscriptions, validSubscription)
    || !validRows(data.features, id => !!id)
    || (data.reason !== undefined && typeof data.reason !== "string")) {
    throw responseError(response, "proxyTraffic", 0);
  }
  return { ...data, history };
}
