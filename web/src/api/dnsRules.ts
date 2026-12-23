import { actions, subscriptionConfig, validRules, validSubscription, type DnsRule, type DnsSubscription } from "./dnsConfig.ts";
import { canonicalIP, canonicalName } from "./hosts.ts";
import { isRevision } from "./revision.ts";
import { logRequestId, readJSON, request, responseError, SessionError, withRequestId } from "./session.ts";

const endpoint = "/api/session/dns-rules";

export interface SubscriptionStatus extends DnsSubscription {
  count?: number;
  ignored?: number;
  updatedAt?: number;
  error?: string;
  updating?: boolean;
  pending?: boolean;
}

export interface DnsState {
  revision: string;
  subscriptionsRevision: string;
  customRevision?: string;
  presetRevision?: string;
  rules: DnsRule[];
  subscriptions: SubscriptionStatus[];
  running: boolean;
  error?: string;
}

export type DnsCommand = { revision: string } & (
  | { action: "rules"; rules: DnsRule[] }
  | { action: "save"; subscription: DnsSubscription }
  | { action: "reorder"; preset: boolean; ids: string[] }
  | { action: "update" | "delete"; id: string }
);

export interface Lookup {
  action: keyof typeof actions | "default";
  name: string;
  source: string;
  ipv4: string;
  ipv6: string;
}

function validStatus(row: SubscriptionStatus) {
  return validSubscription(row) && !!row.id && (row.error === undefined || typeof row.error === "string")
    && (row.pending === undefined || typeof row.pending === "boolean")
    && (row.updating === undefined || typeof row.updating === "boolean")
    && [row.count, row.ignored, row.updatedAt].every(n => n === undefined || (Number.isSafeInteger(n) && n >= 0));
}

async function read<T>(response: Response, valid: (data: T) => boolean): Promise<T | null> {
  if (response.status === 401) return null;
  if (!response.ok) {
    const error = responseError(response, "dnsRules");
    if (response.headers.get("Content-Type")?.includes("application/json")) {
      const detail = await response.json().catch(() => null);
      if (typeof detail?.error === "string" && detail.error) error.message = withRequestId(detail.error, logRequestId(response));
    }
    throw error;
  }
  const data = await readJSON<T>(response, "dnsRules");
  if (!valid(data)) throw responseError(response, "dnsRules", 0);
  return data;
}

function validState(data: DnsState) {
  return isRevision(data?.revision) && isRevision(data.subscriptionsRevision)
    && [data.customRevision, data.presetRevision].every(v => v === undefined || isRevision(v))
    && validRules(data.rules) && typeof data.running === "boolean" && (data.error === undefined || typeof data.error === "string")
    && Array.isArray(data.subscriptions) && data.subscriptions.every(validStatus)
    && new Set(data.subscriptions.map(s => s.id)).size === data.subscriptions.length;
}

export async function loadDnsRules(signal?: AbortSignal) {
  // 更新任务提交规则时会短暂持锁. 只重试读取, 写操作按用户提交的快照单次执行.
  let response = await request(endpoint, "GET", undefined, signal);
  for (const delay of [250, 750, 1500]) {
    if (response.status !== 423 || signal?.aborted) break;
    await new Promise(resolve => setTimeout(resolve, delay));
    signal?.throwIfAborted();
    response = await request(endpoint, "GET", undefined, signal);
  }
  return read(response, validState);
}

export async function changeDnsRules(command: DnsCommand) {
  if (!isRevision(command.revision) || (command.action === "rules" ? !validRules(command.rules)
    : command.action === "save" ? !validSubscription(command.subscription)
    : command.action === "reorder" ? typeof command.preset !== "boolean" || !Array.isArray(command.ids) || !command.ids.length
      || command.ids.some(id => typeof id !== "string" || !id) || new Set(command.ids).size !== command.ids.length
    : typeof command.id !== "string" || (command.action === "delete" && !command.id))) {
    throw new SessionError(400, "dnsRules");
  }
  const body = command.action === "save" ? { ...command, subscription: subscriptionConfig(command.subscription) } : command;
  return read(await request(endpoint, "POST", body, AbortSignal.timeout(80_000)), validState);
}

export async function lookupDnsRule(input: string, signal?: AbortSignal) {
  const name = canonicalName(input.trim());
  if (!name) throw new SessionError(400, "dnsRules");
  const response = await request(`${endpoint}/lookup?name=${encodeURIComponent(name)}`, "GET", undefined, signal);
  return read<Lookup>(response, v => typeof v?.action === "string" && typeof v.source === "string"
    && typeof v.ipv4 === "string" && typeof v.ipv6 === "string"
    && (v.action === "default" || (Object.hasOwn(actions, v.action) && !!canonicalName(v.name)
      && (v.action !== "map" || !!(canonicalIP(v.ipv4) || canonicalIP(v.ipv6))))));
}
