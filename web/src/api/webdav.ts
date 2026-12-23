import { maxSubscriptions, validRule, validSubscription, type DnsRule, type DnsSubscription } from "./dnsConfig.ts";
import type { Host } from "./hosts.ts";
import type { RuleEntry } from "./proxy.ts";
import { isRevision } from "./revision.ts";
import { logRequestId, readJSON, request, responseError, SessionError, withRequestId } from "./session.ts";

const endpoint = "/api/session/webdav";
const syncEndpoints = {
  rules: "/api/session/proxy/rules-sync",
  hosts: "/api/session/hosts/sync",
  subscriptions: "/api/session/dns-subscriptions/sync",
  tasks: "/api/session/tasks/backup",
} as const;
export type SyncResource = keyof typeof syncEndpoints;

export interface WebDAVSettings {
  revision: string;
  address: string;
  username: string;
  hasPassword: boolean;
}
export type WebDAVCommand = Omit<WebDAVSettings, "hasPassword"> & {
  action: "test" | "save" | "clear";
  password: string;
};

type SubscriptionOrder = { order: { id: string; name: string }[] };
export type SyncEntry = RuleEntry | Host | { dnsRule: DnsRule } | { subscription: DnsSubscription } | SubscriptionOrder;
export interface SyncConflict {
  id: string;
  base?: SyncEntry;
  local?: SyncEntry;
  remote?: SyncEntry;
}
export interface SyncStatus {
  revision: string;
  deleteRevision?: string;
  configured: boolean;
  enabled: boolean;
  running: boolean;
  lastAt: number;
  nextAt: number;
  error?: string;
  conflicts?: SyncConflict[];
  missing?: boolean;
  cron?: "" | "missing" | "stopped" | "pending" | "conflict";
}
export interface SyncCommand {
  action: "enable" | "disable" | "sync" | "resolve" | "restore" | "repair";
  revision: string;
  choices: Record<string, "local" | "remote">;
}

export function validAddress(value: string) {
  try {
    const url = new URL(value);
    return /^https?:\/\/[^/]/i.test(value) && !url.username && !url.password && !/[?#\\]/.test(value);
  } catch {
    return false;
  }
}

export async function readWebDAV<T>(response: Response, valid: (data: T) => boolean): Promise<T | null> {
  if (response.status === 401) return null;
  if (!response.ok) {
    const error = responseError(response, "webdav");
    if (response.headers.get("Content-Type")?.includes("application/json")) {
      const detail = await response.json().catch(() => null);
      if (typeof detail?.error === "string" && detail.error) error.message = withRequestId(detail.error, logRequestId(response));
    }
    throw error;
  }
  const data = await readJSON<T>(response, "webdav");
  if (!valid(data)) throw responseError(response, "webdav", 0);
  return data;
}

function validSettings(data: WebDAVSettings) {
  return isRevision(data?.revision) && typeof data.username === "string" && typeof data.hasPassword === "boolean"
    && typeof data.address === "string" && (!data.address || validAddress(data.address)) && !("password" in data);
}

function ordered(entry?: SyncEntry): entry is SubscriptionOrder {
  return !!entry && typeof entry === "object" && "order" in entry;
}

// 双方只比较共同订阅的顺序. 上次同步的基线可以只含其中一部分.
function validOrderConflict({ local, remote, base }: SyncConflict) {
  if (!ordered(local) || !ordered(remote)) return false;
  for (const entry of [local, remote, base]) {
    if (entry === undefined) continue;
    if (!ordered(entry) || "subscription" in entry || !Array.isArray(entry.order)
      || !entry.order.length || entry.order.length > maxSubscriptions
      || !entry.order.every(row => isRevision(row?.id) && typeof row.name === "string" && row.name)
      || new Set(entry.order.map(row => row.id)).size !== entry.order.length) return false;
  }
  const ids = new Set(local.order.map(row => row.id));
  return ids.size >= 2 && ids.size === remote.order.length && remote.order.every(row => ids.has(row.id))
    && (!ordered(base) || base.order.every(row => ids.has(row.id)));
}

function validConflict(row: SyncConflict, resource: SyncResource) {
  if (!isRevision(row?.id)) return false;
  if ([row.local, row.remote, row.base].some(ordered)) return resource === "subscriptions" && validOrderConflict(row);
  return !!(row.local || row.remote) && [row.local, row.remote, row.base].every(entry => {
    if (entry === undefined) return true;
    if (!entry || typeof entry !== "object") return false;
    if (resource === "subscriptions") {
      return "subscription" in entry && validSubscription(entry.subscription) && !entry.subscription.preset && !entry.subscription.target;
    }
    if (resource === "hosts") {
      if ("dnsRule" in entry) return validRule(entry.dnsRule);
      return "name" in entry && typeof entry.name === "string" && !!entry.name && typeof entry.ip === "string" && !!entry.ip;
    }
    return "value" in entry && typeof entry.value === "string" && !!entry.value && ["direct", "proxy"].includes(entry.mode)
      && (entry.remark === undefined || typeof entry.remark === "string");
  });
}

function validSync(data: SyncStatus, resource: SyncResource) {
  return isRevision(data?.revision) && [data.configured, data.enabled, data.running].every(v => typeof v === "boolean")
    && [data.lastAt, data.nextAt].every(t => Number.isSafeInteger(t) && t >= 0)
    && (data.error === undefined || typeof data.error === "string")
    && (data.missing === undefined || typeof data.missing === "boolean")
    && (data.cron === undefined || ["", "missing", "stopped", "pending", "conflict"].includes(data.cron))
    && (resource !== "tasks" || (!data.missing && data.conflicts === undefined
      && (data.enabled ? isRevision(data.deleteRevision) : data.deleteRevision === undefined)))
    && (data.conflicts === undefined || (Array.isArray(data.conflicts) && data.conflicts.every(row => validConflict(row, resource))
      && new Set(data.conflicts.map(row => row.id)).size === data.conflicts.length));
}

export async function loadWebDAV(signal?: AbortSignal) {
  return readWebDAV(await request(endpoint, "GET", undefined, signal), validSettings);
}

export async function changeWebDAV(command: WebDAVCommand) {
  if (!isRevision(command.revision) || (command.action !== "clear" && !validAddress(command.address))) {
    throw new SessionError(400, "webdav");
  }
  return readWebDAV(await request(endpoint, "POST", command, AbortSignal.timeout(60_000)), validSettings);
}

export async function loadSync(resource: SyncResource, signal: AbortSignal) {
  const response = await request(syncEndpoints[resource], "GET", undefined, signal);
  return readWebDAV<SyncStatus>(response, data => validSync(data, resource));
}

export async function changeSync(resource: SyncResource, command: SyncCommand) {
  if (!isRevision(command.revision)) throw new SessionError(400, "webdav");
  // 定时任务单向备份, 单条恢复由独立的核对流程提交.
  const { action, revision } = command;
  if (resource === "tasks" && (action === "resolve" || action === "restore")) throw new SessionError(400, "webdav");
  const body = resource === "tasks" ? { action, revision } : command;
  const response = await request(syncEndpoints[resource], "POST", body, AbortSignal.timeout(60_000));
  return readWebDAV<SyncStatus>(response, data => validSync(data, resource));
}
