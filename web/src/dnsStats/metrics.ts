import type { Point } from "../api/dnsStats.ts";

type Value = number | undefined;
type Counters = Omit<Point, "at" | "doh" | "rules" | "upstream">;
export interface Metric {
  name: string;
  icon: "check" | "exchange" | "clock" | "block" | "globe" | "activity" | "back" | "refresh" | "speed";
  unit: "次" | "%" | "ms" | "秒";
  group: "doh" | "rules" | "upstream";
  value: (point: Counters) => Value;
  secondary?: boolean;
}

export const ruleMetrics: Metric[] = [
  { name: "查询量", group: "rules", unit: "次", icon: "globe", value: p => p.queries },
  { name: "拦截量", group: "rules", unit: "次", icon: "block", value: p => p.blocked, secondary: true },
  { name: "拦截率", group: "rules", unit: "%", icon: "activity", value: p => p.queries ? p.blocked / p.queries * 100 : undefined },
];

export const dohMetrics: Metric[] = [
  { name: "上游查询", group: "upstream", unit: "次", icon: "globe", value: p => p.requests },
  { name: "上游失败", group: "upstream", unit: "次", icon: "block", value: p => p.failures, secondary: true },
  { name: "可用率", group: "doh", unit: "%", icon: "check", value: p => p.checks ? p.healthy / p.checks * 100 : undefined },
  { name: "平均探测延迟", group: "doh", unit: "ms", icon: "speed", value: p => p.latencyCount ? p.latencyMs / p.latencyCount : undefined },
  { name: "回退次数", group: "doh", unit: "次", icon: "back", value: p => p.fallbacks },
  { name: "回退时长", group: "doh", unit: "秒", icon: "clock", value: p => p.fallbackSeconds },
];

// 比例和延迟由完整分子分母计算, 避免不同采样次数的时段被等权平均.
export function summary(points: Point[]) {
  const total = { queries: 0, blocked: 0, mapped: 0, allowed: 0, requests: 0, failures: 0, checks: 0, healthy: 0,
    latencyMs: 0, latencyCount: 0, fallbacks: 0, fallbackSeconds: 0 };
  const coverage = { rules: 0, doh: 0, upstream: 0 };
  for (const p of points) {
    if (p.rules) {
      coverage.rules++;
      total.queries += p.queries;
      total.blocked += p.blocked;
      total.mapped += p.mapped;
      total.allowed += p.allowed;
    }
    if (p.upstream) {
      coverage.upstream++;
      total.requests += p.requests;
      total.failures += p.failures;
    }
    if (p.doh) {
      coverage.doh++;
      total.checks += p.checks;
      total.healthy += p.healthy;
      total.latencyMs += p.latencyMs;
      total.latencyCount += p.latencyCount;
      total.fallbacks += p.fallbacks;
      total.fallbackSeconds += p.fallbackSeconds;
    }
  }
  return { total, coverage };
}

export function format(value: Value, unit: Metric["unit"]) {
  if (value === undefined) return "—";
  if (unit === "%") return value.toLocaleString("zh-CN", { maximumFractionDigits: 2 }) + "%";
  if (unit === "秒" && value >= 60) {
    const minutes = Math.floor(value / 60);
    return value >= 3600 ? Math.floor(minutes / 60) + " 小时 " + minutes % 60 + " 分" : minutes + " 分 " + value % 60 + " 秒";
  }
  return value.toLocaleString("zh-CN", { maximumFractionDigits: 1 }) + " " + unit;
}

// 纵轴最多四格, 按 1/2/2.5/5 的十进制步长选择整刻度.
export function scale(max: number, unit: Metric["unit"]) {
  if (unit === "%") return [100, 75, 50, 25, 0];
  const step = Math.max(1, max / 4);
  const power = 10 ** Math.floor(Math.log10(step));
  const stride = Math.ceil([1, 2, 2.5, 5, 10].find(v => v * power >= step)! * power);
  const n = Math.min(4, Math.max(2, Math.ceil(max / stride)));
  return Array.from({ length: n + 1 }, (_, i) => (n - i) * stride);
}

export function tick(n: number) {
  return n >= 1e8 ? n / 1e8 + "亿" : n >= 1e4 ? n / 1e4 + "万" : String(n);
}
