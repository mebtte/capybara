import { canonicalIP } from "../api/hosts.ts";
import type { ProxyRules, RuleEntry } from "../api/proxy.ts";

export const modes = ["direct", "proxy"] as const;
export const labels = { all: "全部", direct: "直连", proxy: "代理" };
export const modeIcons = { direct: "arrow", proxy: "globe" } as const;
export const types = { all: "全部类型", domain: "域名", ip: "IP 地址", cidr: "CIDR 网段" };
export type RuleTab = keyof typeof labels;
export type RuleType = keyof typeof types;

function addressType(value: string) {
  return value.includes("/") ? "cidr" : canonicalIP(value) ? "ip" : "domain";
}

// 一次筛选生成三个标签的列表, 计数与展示共用同一份结果. 列表项也保留编辑时需要的原备注.
export function visibleRules(rules: ProxyRules, type: RuleType, query: string): Record<RuleTab, RuleEntry[]> {
  const search = query.trim().toLowerCase();
  const notes = new Map(Object.entries(rules.remarks ?? {}));
  const rows: Record<RuleTab, RuleEntry[]> = { all: [], direct: [], proxy: [] };
  for (const mode of modes) {
    for (const value of rules[mode]) {
      if (type !== "all" && type !== addressType(value)) continue;
      const remark = notes.get(value);
      if (search && !value.toLowerCase().includes(search) && !remark?.toLowerCase().includes(search)) continue;
      const entry = remark ? { mode, value, remark } : { mode, value };
      rows[mode].push(entry);
      rows.all.push(entry);
    }
  }
  return rows;
}
