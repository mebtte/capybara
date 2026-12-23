import type { ProxyTraffic } from "../src/api/proxyTraffic.ts";

export const source = "02:12:34:56:78:9a";
export const subscription = "s0000000000000001";
const devices = [
  { id: source, name: "客厅电视" },
  { id: "02:12:34:56:78:9b", name: "MacBook Pro" },
  { id: "capybara", name: "卡皮巴拉" },
  { id: "02:12:34:56:78:9c", name: "02:12:34:56:78:9C", deleted: true },
];
const subscriptions = [
  { id: subscription, name: "日常订阅" },
  { id: "s0000000000000002", name: "影音专线" },
  { id: "s0000000000000003", name: "备用订阅", deleted: true },
];
const features = [
  { id: "dns", name: "代理 DNS" }, { id: "test", name: "节点测速及未归属流量" },
  { id: "rules", name: "分流规则库更新" }, { id: "update", name: "卡皮巴拉更新" },
];

// 设备、订阅、功能来自同一张用量表. 每个维度独立汇总, 与趋势图的同日或同窗口合计相等.
export function proxyReport(params = new URLSearchParams()): ProxyTraffic {
  const days = Number(params.get("days") ?? 7);
  const source = params.get("source"), subscription = params.get("subscription"), date = params.get("date");
  const weights = [[20, 4, 0], [12, 31, 0], [4, 2, 1], [0, 0, 2]];
  const rows = devices.flatMap((device, i) => subscriptions.map((sub, j) => ({
    device, sub, amount: weights[i][j] * 1024 ** 2,
  })));
  const factor = [3, 6, 5, 10, 7, 2, 4];
  const calendar = Array.from({ length: 90 }, (_, i) => ({
    date: new Date(Date.UTC(2026, 11, 20 - i)).toISOString().slice(0, 10), weight: factor[i % 7],
  }));
  const inWindow = (n: number) => calendar.slice(0, n).reduce((sum, item) => sum + item.weight, 0);
  const weight = date ? calendar.find(item => item.date === date)?.weight ?? 0 : inWindow(days);
  const sum = (id?: string | null, sub?: string | null) => rows.filter(r =>
    (!id || r.device.id === id) && (!sub || r.sub.id === sub)).reduce((total, r) => total + r.amount, 0);
  const counts = (n: number) => ({ download: n * 7, upload: n });
  const amount = sum(source, subscription);
  return {
    history: {
      start: "2026-12-20T00:00:00+08:00",
      daily: calendar.map(day => ({ date: day.date, state: "ready", ...counts(day.weight * amount) })),
      totals: [counts(amount * inWindow(1)), ...[3, 7, 30, 90].map(n => counts(amount * inWindow(n)))],
      states: Array(5).fill("ready"),
    },
    devices: devices.map(item => ({ ...item, ...counts(sum(item.id, subscription) * weight) })),
    subscriptions: subscriptions.map(item => ({ ...item, ...counts(sum(source, item.id) * weight) })),
    features: source === "capybara" ? features.map(item => ({ ...item, ...counts(amount * weight / 4) })) : [],
  };
}
