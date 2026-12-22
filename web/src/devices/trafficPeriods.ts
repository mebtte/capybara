import { firstTrafficDate, type TrafficHistory } from "../api/traffic.ts";

export const periods = [
  { name: "当天", days: 1 },
  { name: "近3天", days: 3 },
  { name: "近7天", days: 7 },
  { name: "近30天", days: 30 },
  { name: "近90天", days: 90 },
] as const;

export const defaultTrafficPeriodIndex = periods.findIndex(period => period.days === 7);

export function trafficPeriod(data: TrafficHistory, selected: number) {
  // 旧接口仅前四档与当前统计窗口一致. 兼容服务升级或回退后继续采样.
  const options = data.daily ? periods : periods.slice(0, 4);
  const index = selected < options.length ? selected : 0;
  const first = firstTrafficDate(data.start, options[index].days);
  const daily = data.daily?.filter(row => row.date >= first) ?? [];
  // 旧周期保留原始日期和日值. 各档汇总边界以服务端给出的起算时刻为准.
  const oldest = daily.at(-1);
  const legacyUntil = data.legacyUntil && oldest && oldest.date <= data.legacyUntil ? data.legacyUntil : undefined;
  return { options, index, daily, legacyUntil };
}

export function trafficCaption({ start, resetAt }: Pick<TrafficHistory, "start" | "resetAt">, index: number) {
  // 自然日以路由器日历为准, 跨夏令时也按日期比较. 旧接口保留原有起算时间.
  const { days } = periods[index];
  const natural = start.slice(11, 19) === "00:00:00";
  if (resetAt && (natural ? resetAt.slice(0, 10) >= firstTrafficDate(start, days)
    : Date.parse(resetAt) >= Date.parse(start) - (days - 1) * 86_400_000)) {
    return resetAt.slice(0, 19).replace("T", " ") + " 起算";
  }
  return "按路由器时间每天 " + start.slice(11, 16) + " 起算";
}
