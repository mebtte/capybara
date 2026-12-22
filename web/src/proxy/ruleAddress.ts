import { canonicalIP, canonicalName } from "../api/hosts.ts";

// 单地址前缀等同于 IP. 其它网段由服务端统一掩码并在写锁内检查重复.
export function ruleAddress(input: string): string {
  const [address, bits, extra] = input.trim().split("/");
  const ip = canonicalIP(address);
  if (bits === undefined) return ip || canonicalName(address);
  const width = ip.includes(":") ? 128 : 32;
  if (!ip || extra !== undefined || !/^(0|[1-9]\d{0,2})$/.test(bits) || Number(bits) > width) return "";
  return Number(bits) === width ? ip : ip + "/" + bits;
}
