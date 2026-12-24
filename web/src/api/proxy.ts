import { validMAC } from "./devices.ts";
import { validDohConfig, type DohConfig } from "./doh.ts";
import { isRevision } from "./revision.ts";
import { logRequestId, readJSON, request, responseError, SessionError, withRequestId } from "./session.ts";

export interface ProxyService {
  revision: string;
  packageRevision?: string;
  installed: boolean;
  enabled: boolean;
  running: boolean;
  version: string;
  recommended: string;
  latest?: string;
  downloadUrl: string;
  size: number;
  rollback: boolean;
  reason?: string;
  upload: number;
  download: number;
}

type Destination = { id: string; name: string; revision: string; current?: string };
export type ProxyNode = { name: string; alive: boolean; delay: number };
export const subscriptionHours = [1, 12, 24, 0] as const;
type UpdateHours = typeof subscriptionHours[number];
export interface Subscription extends Destination {
  autoUpdate: boolean;
  updateHours: UpdateHours;
  nodes: ProxyNode[];
  updatedAt?: number;
  nextAt?: number;
  expiresAt?: number;
  used?: number;
  total?: number;
  error?: string;
}

// 整个订阅按来源引用, 订阅刷新后由内核和节点列表分别展开最新成员.
export type Member = { subscription: string } & ({ node: string; all?: never } | { all: true; node?: never });
export const groupStrategies = { "url-test": "自动选择", fallback: "故障转移" };
export interface Group extends Destination {
  strategy: keyof typeof groupStrategies;
  members: Member[];
  currentSubscription?: string;
}

export type DeviceProxy = { mac: string; revision: string; mode: "smart" | "global"; target: string };
export type RuleEntry = { mode: "direct" | "proxy"; value: string; remark?: string };
export interface ProxyRules {
  revision: string;
  direct: string[];
  proxy: string[];
  remarks?: Record<string, string>;
  updateTarget?: string;
  updateRevision: string;
  updatedAt?: number;
  error?: string;
}

export interface NodeDNS extends DohConfig {
  revision: string;
}

export interface NodeDNSState extends NodeDNS {
  lastResult?: "doh" | "wan" | "failed";
}

export interface ProxyState {
  service: ProxyService;
  task: {
    state: "idle" | "running" | "success" | "failed";
    action?: string;
    progress?: string;
    downloaded?: number;
    reason?: string;
  };
  subscriptions: Subscription[];
  subscriptionOrderRevision: string;
  groups: Group[];
  groupOrderRevision: string;
  devices: DeviceProxy[];
  rules: ProxyRules;
  nodeDNS?: NodeDNSState;
  programUpdateTarget?: string;
  programUpdateRevision?: string;
}

export type ServiceAction = "install" | "check-update" | "update" | "start" | "stop" | "repair" | "rollback" | "uninstall";
export type OrderAction = "subscription-order" | "group-order";
export type ProxyCommand = { revision: string } & (
  | { action: ServiceAction | "refresh-rules" }
  | ({ action: "node-dns" } & NodeDNS)
  | { action: "subscription"; id?: string; name: string; updateHours: UpdateHours; url?: string }
  | { action: "group"; id?: string; name: string; strategy: Group["strategy"]; members: Member[] }
  | { action: OrderAction; ids: string[] }
  | { action: "delete" | "refresh" | "test"; id: string }
  | { action: "device"; mac: string; mode: DeviceProxy["mode"] | "direct"; target: string }
  | ({ action: "rule"; original?: RuleEntry } & RuleEntry)
  | { action: "delete-rule"; original: RuleEntry }
  | { action: "rule-update-target" | "program-update-target"; target: string }
);
export type ProxyChange = ProxyCommand | { action: "upload"; revision: string; file: File };

const endpoint = "/api/session/proxy";

function text(value: unknown): value is string {
  return typeof value === "string";
}

function count(value: number) {
  return Number.isFinite(value) && value >= 0;
}

function kernelVersion(value: unknown) {
  return text(value) && /^v\d+\.\d+\.\d+$/.test(value);
}

function destination(row: Destination) {
  return text(row?.id) && !!row.id && text(row.name) && isRevision(row.revision)
    && (row.current === undefined || text(row.current));
}

export function validRuleRemark(value: string) {
  return [...value].length <= 128 && !/[\p{Cc}\uFFFD]/u.test(value);
}

function validRemarks({ direct, proxy, remarks }: ProxyRules) {
  if (remarks === undefined) return true;
  if (!remarks || typeof remarks !== "object" || Array.isArray(remarks)) return false;
  const addresses = new Set([...direct, ...proxy]);
  return Object.entries(remarks).every(([address, note]) => addresses.has(address)
    && text(note) && !!note && note.trim() === note && validRuleRemark(note));
}

// 节点和订阅的域名需要在代理建立前完成解析, 这组服务商始终使用直连.
function validNodeDNS(dns: NodeDNS) {
  return isRevision(dns?.revision) && validDohConfig(dns) && dns.providers.every(p => p.target === undefined);
}

// Go 的空切片可能编码为 null. 校验写入时要引用的 ID 和版本, 以及主动打开的下载地址.
function valid(data: ProxyState) {
  const { service, rules, task } = data ?? {};
  if (!service || !rules || !task || !isRevision(service.revision) || !isRevision(rules.revision)
    || !isRevision(rules.updateRevision) || !isRevision(data.subscriptionOrderRevision) || !isRevision(data.groupOrderRevision)
    || ((data.programUpdateRevision !== undefined || data.programUpdateTarget) && !isRevision(data.programUpdateRevision))
    || (data.nodeDNS !== undefined && (!validNodeDNS(data.nodeDNS) || (data.nodeDNS.lastResult !== undefined
      && !["doh", "wan", "failed"].includes(data.nodeDNS.lastResult))))
    || (service.packageRevision !== undefined && !isRevision(service.packageRevision))
    || !["idle", "running", "failed", "success"].includes(task.state)
    || (task.downloaded !== undefined && (!Number.isSafeInteger(task.downloaded)
      || task.downloaded < 0 || task.downloaded > service.size))
    || [task.reason, task.progress, service.reason, rules.error].some(v => v !== undefined && !text(v))
    || ![service.installed, service.enabled, service.running, service.rollback].every(v => typeof v === "boolean")
    || !text(service.version) || !kernelVersion(service.recommended)
    || (service.latest !== undefined && !kernelVersion(service.latest))
    || (service.downloadUrl !== "" && service.downloadUrl !==
      `https://github.com/MetaCubeX/mihomo/releases/download/${service.recommended}/mihomo-linux-arm64-${service.recommended}.gz`)
    || ![service.size, service.upload, service.download].every(count)) return false;
  if (data.groups === null) data.groups = [];
  if (data.subscriptions === null) data.subscriptions = [];
  if (data.devices === null) data.devices = [];
  if (rules.direct === null) rules.direct = [];
  if (rules.proxy === null) rules.proxy = [];
  return [rules.direct, rules.proxy].every(list => Array.isArray(list) && list.every(text))
    && validRemarks(rules)
    && Array.isArray(data.devices) && data.devices.every(d => validMAC(d?.mac) && isRevision(d.revision)
      && ["smart", "global"].includes(d.mode) && text(d.target))
    && Array.isArray(data.groups) && data.groups.every(group => {
      if (!destination(group) || !["url-test", "fallback"].includes(group.strategy)) return false;
      if (group.members === null) group.members = [];
      return Array.isArray(group.members) && group.members.every(m => text(m?.subscription) && !!m.subscription
        && (m.all === true ? m.node === undefined : m.all === undefined && text(m.node) && !!m.node.trim()));
    })
    && Array.isArray(data.subscriptions) && data.subscriptions.every(sub => {
      if (!destination(sub) || !subscriptionHours.includes(sub.updateHours) || sub.autoUpdate !== (sub.updateHours > 0)
        || (sub.error !== undefined && !text(sub.error))) return false;
      if (sub.nodes === null) sub.nodes = [];
      return Array.isArray(sub.nodes) && sub.nodes.every(n => text(n?.name) && typeof n.alive === "boolean" && count(n.delay));
    })
    && [rules.updateTarget, data.programUpdateTarget].every(target => target === undefined || target === ""
      || data.groups.some(g => g.id === target) || data.subscriptions.some(s => s.id === target));
}

async function read(response: Response): Promise<ProxyState | null> {
  if (response.status === 401) return null;
  if (!response.ok) {
    const error = responseError(response, "proxy");
    if (response.status !== 412 && response.headers.get("Content-Type")?.includes("application/json")) {
      const detail = await response.json().catch(() => null);
      if (text(detail?.error) && detail.error) error.message = withRequestId(detail.error, logRequestId(response));
    }
    throw error;
  }
  const data = await readJSON<ProxyState>(response, "proxy");
  if (!valid(data)) throw responseError(response, "proxy", 0);
  return data;
}

export async function loadProxy(signal?: AbortSignal) {
  return read(await request(endpoint, "GET", undefined, signal));
}

export async function changeProxy(command: ProxyChange) {
  if (command.action === "node-dns" && !validNodeDNS(command)) throw new SessionError(400, "proxy");
  if (command.action !== "upload") {
    return read(await request(endpoint, "POST", command, AbortSignal.timeout(60_000)));
  }
  if (!command.file.size) throw new SessionError(400, "proxy");
  // 文件原样传输, 避免路由器再为 Base64 编码分配一份内存.
  return read(await fetch(endpoint + "/upload?revision=" + encodeURIComponent(command.revision), {
    method: "POST", headers: { "X-Capybara-Request": "1", "Content-Type": "application/octet-stream" },
    body: command.file, mode: "same-origin", referrerPolicy: "same-origin", cache: "no-store", redirect: "error",
    signal: AbortSignal.timeout(180_000),
  }));
}
