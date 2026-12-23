import { validDomain, validProviders, type DohProvider } from "./dohProviders.ts";
import { canonicalIP } from "./hosts.ts";
import { isRevision } from "./revision.ts";
import { readSetup } from "./serviceSetup.ts";
import { readJSON, request, responseError, SessionError, withRequestId } from "./session.ts";

const endpoint = "/api/session/doh";
const states = ["missing", "disabled", "running", "fallback", "failed", "stopped", "conflict", "pending", "mismatch"] as const;
export const strategies = { auto: "自动选择", ordered: "故障转移", parallel: "并发查询" };
export const failures = {
  "": "", timeout: "查询超时", bootstrap: "引导解析失败", tls: "TLS 连接失败, 请核对证书和系统时间",
  network: "网络异常", dns: "DNS 响应异常", http: "HTTP 响应异常", proxy: "代理出口不可用",
};
const reasons = {
  "": "",
  install: "安装失败, 请检查网络和 OpenWrt 软件源",
  config: "应用 DNS 配置失败, 请检查系统日志",
  start: "启动失败, 请检查服务和端口占用",
  probe: "解析验证失败, 请测试服务商并核对请求出口和引导 DNS",
  proxy: "代理出口不可用, 请检查代理服务和所选订阅或分组",
  timeout: "设置加密 DNS 超时, 请稍后重试",
  conflict: "DNS 配置存在冲突, 请核对 OpenWrt 设置",
  pending: "OpenWrt 有待应用的配置, 请处理后重试",
  recovery: "请在设置页核对系统恢复进度",
  unknown: "设置加密 DNS 失败, 请稍后重试",
};

export interface DohConfig {
  enabled: boolean;
  fallback: boolean;
  strategy: keyof typeof strategies;
  providers: DohProvider[];
}

export interface DohResult {
  latencyMs: number;
  reason: keyof typeof failures;
  addresses?: string[];
  queries?: number;
  errors?: number;
}

export interface DohState {
  revision: string;
  state: typeof states[number];
  config: DohConfig;
  statsUpdate?: boolean;
  health?: { checkedAt: number; changedAt: number; results: DohResult[] };
}

export interface DohCommand {
  action: "install" | "apply" | "repair" | "disable";
  revision: string;
  config: DohConfig;
}

export interface DohTest { providers: DohProvider[]; domain?: string }

export function validDohConfig(config: DohConfig) {
  return typeof config?.enabled === "boolean" && typeof config.fallback === "boolean"
    && typeof config.strategy === "string" && Object.hasOwn(strategies, config.strategy) && validProviders(config.providers);
}

function natural(n: number) {
  return Number.isSafeInteger(n) && n >= 0;
}

// 每项检测结果按请求中的服务商顺序返回, 数量不符时避免错配延迟和解析结果.
function validResults(rows: DohResult[], count: number) {
  return Array.isArray(rows) && rows.length === count && rows.every(r =>
    natural(r?.latencyMs) && typeof r.reason === "string" && Object.hasOwn(failures, r.reason)
    && (r.queries === undefined || natural(r.queries)) && (r.errors === undefined || natural(r.errors))
    && (r.addresses === undefined || (Array.isArray(r.addresses) && r.addresses.every(canonicalIP))));
}

export async function loadDoh(signal?: AbortSignal) {
  const response = await request(endpoint, "GET", undefined, signal);
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "doh");
  const data = await readJSON<DohState>(response, "doh");
  const health = data?.health;
  if (!isRevision(data?.revision) || !states.includes(data.state) || !validDohConfig(data.config)
    || (data.statsUpdate !== undefined && typeof data.statsUpdate !== "boolean")
    || (health !== undefined && (!natural(health?.checkedAt) || !natural(health.changedAt)
      || !validResults(health.results, data.config.providers.length)))) throw responseError(response, "doh", 0);
  return data;
}

export function setupError(reason: keyof typeof reasons, id?: string) {
  return withRequestId(reasons[reason] || reasons.unknown, id);
}

export async function loadDohSetup(signal?: AbortSignal) {
  return readSetup(await request("/api/session/doh/setup", "GET", undefined, signal), 200, "doh", reasons);
}

export async function setupDoh({ action, revision, config }: DohCommand) {
  if (!isRevision(revision) || !validDohConfig(config) || !["install", "apply", "repair", "disable"].includes(action)) {
    throw new SessionError(400, "doh");
  }
  const response = await request("/api/session/doh/setup", "POST", { action, revision, config });
  return readSetup(response, 202, "doh", reasons);
}

export async function testDoh({ providers, domain }: DohTest, signal?: AbortSignal) {
  if (!validProviders(providers) || (domain !== undefined && !validDomain(domain))) throw new SessionError(400, "doh");
  const response = await request("/api/session/doh/test", "POST", { providers, domain }, signal);
  if (response.status === 401) return null;
  if (response.status !== 200) throw responseError(response, "doh");
  const data = await readJSON<{ results: DohResult[] }>(response, "doh");
  if (!validResults(data?.results, providers.length)) throw responseError(response, "doh", 0);
  return data.results;
}
