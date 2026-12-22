import type { DailyTraffic } from "../api/traffic.ts";

export type ChartDay = DailyTraffic | { date: string; state: "missing" };

// 按路由器的日历日期从左到右排列. 仅补齐记录之间的空档, 保留重置后的实际统计范围.
export function chartDays(rows: DailyTraffic[]): ChartDay[] {
  const days: ChartDay[] = [];
  for (const row of rows.slice().reverse()) {
    const last = days.at(-1);
    if (last) {
      const end = Date.parse(row.date);
      for (let ms = Date.parse(last.date) + 86_400_000; ms < end; ms += 86_400_000) {
        days.push({ date: new Date(ms).toISOString().slice(0, 10), state: "missing" });
      }
    }
    days.push(row);
  }
  return days;
}

// 堆叠高度以单日合计为准. 纵轴用统一单位和四个等距区间, 最小刻度为 1 B.
export function chartScale(days: ChartDay[]) {
  const peak = Math.max(0, ...days.map(day => day.state === "ready" ? day.download + day.upload : 0));
  const units = ["B", "KB", "MB", "GB", "TB"];
  let unit = 0;
  while (unit < units.length - 1 && peak >= 1024 ** (unit + 1)) unit++;
  const size = 1024 ** unit;
  const quarter = peak / (4 * size);
  const increment = quarter >= 10 ? 10 ** Math.floor(Math.log10(quarter)) / 2
    : quarter >= 2 || unit === 0 ? 1 : 0.25;
  const step = Math.max(1, Math.ceil(quarter / increment)) * increment;
  const ticks = [4, 3, 2, 1, 0].map(i => i === 0 ? "0" : peak ? `${i * step} ${units[unit]}` : "");
  return { ceiling: step * size * 4, ticks, peak };
}

// 保留首尾日期, 其余标签均匀分布到对应的柱子下方.
export function dateTicks(count: number, limit: number) {
  const length = Math.min(limit, count);
  return Array.from({ length }, (_, i) => Math.round(i * (count - 1) / Math.max(1, length - 1)));
}

// 横坐标对齐各柱中心, 纵坐标共用堆叠柱的字节刻度. 遇到缺档从下一条有效记录重新起笔.
export function totalTrend(days: ChartDay[], ceiling: number) {
  return days.map((day, i) => {
    if (day.state !== "ready") return "";
    const command = days[i - 1]?.state === "ready" ? "L" : "M";
    return command + (i + 0.5) + " " + (1 - (day.download + day.upload) / ceiling);
  }).join("");
}
