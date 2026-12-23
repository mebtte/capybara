import type { Device, DeviceScope } from "../api/devices.ts";

type Connection = "all" | "wired" | `wifi:${string}`;
export interface Filters {
  connection: Connection;
  search: string;
  trafficDesc: boolean;
}

export const allDevices: Filters = { connection: "all", search: "", trafficDesc: false };

export function filterDevices(rows: Device[], { connection, search, trafficDesc }: Filters, scope: DeviceScope = "traffic") {
  const term = search.trim().toLowerCase();
  // 按搜索前的列表判断有线分组. 最后一台有线设备离开时回到全部, 保留搜索词.
  if (connection === "wired" && !rows.some(row => row.connection === "wired")) connection = "all";
  const counts = new Map<Connection, number>([["all", 0], [connection, 0]]);
  const visible: Device[] = [];

  for (const row of rows) {
    // 同名双频共享分组. 离线设备按上次接入的 SSID 归组, 空 SSID 单独显示.
    const group = row.connection === "wifi" ? `wifi:${row.ssid}` as const : row.connection;
    if (group !== "unknown" && !counts.has(group)) counts.set(group, 0);
    if (term && ![row.alias ?? "", row.hostname, row.mac, row.ssid, row.interface, row.fixedIp ?? "", ...row.addresses, ...(row.lastAddresses ?? [])]
      .some(text => text.toLowerCase().includes(term))) continue;

    // 先按搜索条件计算各分组数量, 再按选中分组过滤.
    counts.set("all", counts.get("all")! + 1);
    if (group !== "unknown") counts.set(group, counts.get(group)! + 1);
    if (connection === "all" || connection === group) visible.push(row);
  }
  // 按原始字节数稳定排序. 缺少统计的设备排在零流量之后, 相同数值沿用列表顺序.
  if (trafficDesc) visible.sort((a, b) => (b[`${scope}7d`] ?? -1) - (a[`${scope}7d`] ?? -1));

  // 搜索时保留已有分组, 刷新时保留选中的 WiFi.
  const networks = Array.from(counts, ([key, count]) => ({
    key, count, label: key === "all" ? "全部" : key === "wired" ? "有线" : key.slice(5) || "未识别 WiFi",
  }));
  const rank = (key: Connection) => key === "all" ? 0 : key === "wired" ? 1 : key === "wifi:" ? 3 : 2;
  networks.sort((a, b) => rank(a.key) - rank(b.key) || a.label.localeCompare(b.label, "zh-CN"));
  return { networks, visible, connection };
}
