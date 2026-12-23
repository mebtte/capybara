import { canonicalIP, canonicalName } from "./hosts.ts";
import { subscriptionHours, validRuleRemark, type Subscription } from "./proxy.ts";

export const actions = { map: "IP 映射", block: "域名拦截", allow: "域名放行" };
export const matches = { exact: "精确匹配", suffix: "域名及子域名", subdomains: "仅子域名" };
export const formats = { auto: "自动识别", domains: "纯域名列表", hosts: "Hosts", adguard: "AdGuard DNS", dnsmasq: "dnsmasq" };
export const maxRules = 256;
export const maxSubscriptions = 32;

export interface DnsRule {
  name: string;
  match: keyof typeof matches;
  action: keyof typeof actions;
  enabled: boolean;
  ipv4: string;
  ipv6: string;
  remark: string;
}

export interface DnsSubscription {
  id: string;
  name: string;
  url: string;
  format: keyof typeof formats;
  action: keyof typeof actions;
  target: string;
  preset: boolean;
  enabled: boolean;
  updateHours: Subscription["updateHours"];
}

export function normalizeRule(rule: DnsRule): DnsRule {
  return {
    name: canonicalName(rule.name.trim()), match: rule.match, action: rule.action,
    enabled: rule.enabled, remark: rule.remark.trim(),
    ipv4: rule.action === "map" ? canonicalIP(rule.ipv4.trim()) : "",
    ipv6: rule.action === "map" ? canonicalIP(rule.ipv6.trim()) : "",
  };
}

export function ruleError(draft: DnsRule, others: DnsRule[]) {
  const rule = normalizeRule(draft);
  if (!rule.name) return "请输入有效的主机名或域名.";
  if (others.some(r => r.name === rule.name && r.match === rule.match)) return "该域名已有相同匹配方式的规则, 请编辑原规则.";
  if (!validRuleRemark(rule.remark)) return "备注最多 128 个字符, 请使用单行文本.";
  if (rule.action !== "map") return "";
  if (draft.ipv4.trim() && (!rule.ipv4 || rule.ipv4.includes(":"))) return "请核对 IPv4 地址.";
  if (draft.ipv6.trim() && !rule.ipv6.includes(":")) return "请核对 IPv6 地址.";
  if (!rule.ipv4 && !rule.ipv6) return "请填写 IPv4 或 IPv6 地址.";
  return "";
}

export function validRule(rule: DnsRule) {
  return !!rule && typeof rule.name === "string" && typeof rule.match === "string" && Object.hasOwn(matches, rule.match)
    && typeof rule.action === "string" && Object.hasOwn(actions, rule.action) && typeof rule.enabled === "boolean"
    && typeof rule.ipv4 === "string" && typeof rule.ipv6 === "string" && typeof rule.remark === "string"
    && !ruleError(rule, []) && (rule.action === "map" || (!rule.ipv4 && !rule.ipv6));
}

export function validRules(rows: DnsRule[]) {
  return Array.isArray(rows) && rows.length <= maxRules && rows.every(validRule)
    && new Set(rows.map(row => row.match + ":" + canonicalName(row.name))).size === rows.length;
}

// 订阅列表还包含最近一次下载的统计. 写入仅提交配置, 预置订阅保持原始来源和格式.
export function subscriptionConfig({ id, name, url, action, format, enabled, preset, target, updateHours }: DnsSubscription): DnsSubscription {
  return { id, name: name.trim(), url: url.trim(), action, format, enabled, preset, target, updateHours };
}

export function subscriptionError(draft: DnsSubscription) {
  const { name, url, action, format } = subscriptionConfig(draft);
  if (!name || [...name].length > 64 || /\p{Cc}/u.test(name)) return "请输入 1 到 64 个字符的订阅名称.";
  if (action === "map" && !["auto", "hosts", "dnsmasq"].includes(format)) return "IP 映射请选择 Hosts, dnsmasq 或自动识别.";
  const invalidURL = "请填写有效的公网 HTTP 或 HTTPS 地址.";
  if (!/^https?:\/\/[^/]/i.test(url) || /[\s\\#]/.test(url) || new TextEncoder().encode(url).length > 4096) return invalidURL;
  try {
    const parsed = new URL(url);
    if (parsed.username || parsed.password || parsed.port === "0") return invalidURL;
  } catch {
    return invalidURL;
  }
  return "";
}

export function validSubscription(sub: DnsSubscription) {
  return !!sub && typeof sub.id === "string" && typeof sub.name === "string" && typeof sub.url === "string"
    && typeof sub.action === "string" && Object.hasOwn(actions, sub.action)
    && typeof sub.format === "string" && Object.hasOwn(formats, sub.format) && typeof sub.enabled === "boolean"
    && typeof sub.preset === "boolean"
    && typeof sub.target === "string" && (!sub.target || /^[sg][0-9a-f]{16}$/.test(sub.target))
    && subscriptionHours.includes(sub.updateHours) && !subscriptionError(sub);
}
