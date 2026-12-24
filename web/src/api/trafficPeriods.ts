// 流量和 DNS 共用按路由器自然日划分的五档范围.
export const periods = [
  { name: "当天", days: 1 },
  { name: "近3天", days: 3 },
  { name: "近7天", days: 7 },
  { name: "近30天", days: 30 },
  { name: "近90天", days: 90 },
] as const;

export const defaultTrafficPeriodIndex = periods.findIndex(period => period.days === 7);
