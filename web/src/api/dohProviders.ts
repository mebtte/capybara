import { canonicalIP } from "./hosts.ts";
import { validHostname } from "./session.ts";

export interface DohProvider {
  name: string;
  url: string;
  bootstrap: string[];
  target?: string;
}

export const presets: DohProvider[] = [
  { name: "阿里 DNS", url: "https://dns.alidns.com/dns-query", bootstrap: ["223.5.5.5", "223.6.6.6"] },
  { name: "腾讯 DNSPod", url: "https://doh.pub/dns-query", bootstrap: ["119.29.29.29"] },
  { name: "360 安全 DNS", url: "https://doh.360.cn/dns-query", bootstrap: ["101.226.4.6", "218.30.118.6"] },
  { name: "Cloudflare", url: "https://cloudflare-dns.com/dns-query", bootstrap: ["1.1.1.1", "1.0.0.1"] },
  { name: "Google", url: "https://dns.google/dns-query", bootstrap: ["8.8.8.8", "8.8.4.4"] },
  { name: "Quad9", url: "https://dns.quad9.net/dns-query", bootstrap: ["9.9.9.9", "149.112.112.112"] },
  { name: "AdGuard DNS", url: "https://dns.adguard-dns.com/dns-query", bootstrap: ["94.140.14.14", "94.140.15.15"] },
];

export const providerLimit = 8;

export function filtering(url: string) {
  if (url === "https://dns.adguard-dns.com/dns-query") return "过滤广告和跟踪器";
  if (url === "https://dns.quad9.net/dns-query") return "过滤已知恶意域名";
  return "";
}

export function validDomain(domain: string) {
  return typeof domain === "string" && domain.length <= 253 && domain.includes(".")
    && !/\.\d+$/.test(domain) && domain.split(".").every(validHostname);
}

function validURL(url: string) {
  if (typeof url !== "string" || !url.startsWith("https://") || /[\s\\#]/.test(url)
    || new TextEncoder().encode(url).length > 512) return false;
  try {
    const { hostname, port } = new URL(url);
    const address = hostname.replace(/^\[|\]$/g, "");
    const host = url.slice(8).split(/[/?]/)[0];
    return !!host && !host.includes("@") && !host.endsWith(":") && port !== "0"
      && (validDomain(hostname) || publicIP(address));
  } catch {
    return false;
  }
}

// 引导 DNS 单独解析上游域名. 页面提前提示常见的本地地址错误, 路由器负责校验实际目标.
function publicIP(ip: string) {
  const addr = canonicalIP(ip);
  if (!addr) return false;
  if (addr.includes(":")) return !/^(?:::(?:1)?$|f[cd]..:|fe[89ab].:|ff..:)/.test(addr);
  const [first, second] = addr.split(".").map(Number);
  return first > 0 && first < 224 && ![10, 127].includes(first)
    && !(first === 100 && second >= 64 && second <= 127) && !(first === 172 && second >= 16 && second <= 31)
    && !(first === 192 && second === 168) && !(first === 169 && second === 254);
}

export function bootstrapError(addresses: string[]) {
  if (!Array.isArray(addresses) || !addresses.length || addresses.length > 4
    || !addresses.every(publicIP)) return "请输入 1 到 4 个公网 DNS IP 地址";
  if (new Set(addresses.map(canonicalIP)).size !== addresses.length) return "请移除重复的引导 DNS 地址";
  return "";
}

export function providerError(provider: DohProvider, others: DohProvider[]) {
  if (typeof provider?.name !== "string" || !provider.name || provider.name.trim() !== provider.name || [...provider.name].length > 40
    || /\p{Cc}/u.test(provider.name)) return "请输入 1 到 40 个字符的服务商名称";
  if (!validURL(provider.url)) return "请输入有效的公网 HTTPS 地址, 最多 512 字节";
  if (provider.target !== undefined && (typeof provider.target !== "string"
    || (provider.target && !/^[sg][0-9a-f]{16}$/.test(provider.target)))) return "请选择有效的请求出口";
  // 代理出口负责解析服务商域名, 仍可保留有效的引导地址供切回直连时使用.
  if (!provider.target || !Array.isArray(provider.bootstrap) || provider.bootstrap.length) {
    const error = bootstrapError(provider.bootstrap);
    if (error) return error;
  }
  if (others.some(p => p.name.toLowerCase() === provider.name.toLowerCase())) return "服务商名称已存在";
  if (others.some(p => p.url === provider.url)) return "DoH 地址已存在";
  return "";
}

export function validProviders(rows: DohProvider[]) {
  return Array.isArray(rows) && rows.length >= 1 && rows.length <= providerLimit
    && rows.every((row, i) => !providerError(row, rows.slice(0, i)));
}
