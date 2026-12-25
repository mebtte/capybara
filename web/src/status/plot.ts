import { historySeconds, type Point } from "./history.ts";

export interface Series {
  key: string;
  value: (point: Point) => number | undefined;
  dash?: string;
  color?: string;
}

const width = 360;
const height = 72;

export function xPosition(time: number, now: number) {
  return (time - now + historySeconds) * width / historySeconds;
}

export function yPosition(value: number, bottom: number, top: number) {
  return 2 + (top - value) * (height - 4) / (top - bottom);
}

// 每条曲线分别丢弃缺测和跨间隔连接, 包括有效的零值和负温.
export function seriesLines(points: readonly Point[], series: Series, end: number, bottom: number, top: number, maxGap: number) {
  const lines: { path: string; x: number; y: number; count: number }[] = [];
  let last: number | undefined;
  for (const point of points) {
    const value = series.value(point);
    if (value === undefined || !Number.isFinite(value) || value < bottom || value > top) {
      last = undefined;
      continue;
    }
    const x = xPosition(point.time, end);
    if (x < 0 || x > width) continue;
    const y = yPosition(value, bottom, top);
    const more = last !== undefined && point.time - last <= maxGap;
    const coord = `${x.toFixed(2)} ${y.toFixed(2)}`;
    const line = lines.at(-1);
    if (more && line) {
      line.path += "L" + coord;
      line.count++;
      line.x = x;
      line.y = y;
    } else {
      lines.push({ path: "M" + coord, x, y, count: 1 });
    }
    last = point.time;
  }
  return lines;
}

export const chartWidth = width;
export const chartHeight = height;
