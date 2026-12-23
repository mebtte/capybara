import type { TrafficHistory } from "../src/api/traffic.ts";

// 不同热点各用一组上传和下载基数, 五档总量均由同一组每日读数累加.
export function wifiTraffic(download: number, upload: number, partial = false): TrafficHistory {
  const weekly = [2, 4, 5, 3, 6, 8, 4];
  const daily = Array.from({ length: 90 }, (_, age) => ({
    date: new Date(Date.UTC(2026, 11, 20 - age)).toISOString().slice(0, 10),
    state: partial && age === 1 ? "incomplete" as const : "ready" as const,
    download: download * weekly[age % 7] * 1024 ** 2,
    upload: upload * weekly[age % 7] * 1024 ** 2,
  }));
  const sum = (days: number) => daily.slice(0, days).reduce((total, row) => ({
    download: total.download + row.download, upload: total.upload + row.upload,
  }), { download: 0, upload: 0 });
  return {
    start: daily[0].date + "T00:00:00+08:00", daily,
    totals: [sum(1), ...[3, 7, 30, 90].map(sum)],
    states: ["ready", ...Array(4).fill(partial ? "incomplete" : "ready")],
  };
}
