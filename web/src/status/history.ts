import type { Session } from "../api/session.ts";

export const historySeconds = 24 * 60 * 60;

export interface Point {
  time: number;
  cpu?: number;
  memory?: number;
  download?: number;
  upload?: number;
  temperatures?: Record<string, number>;
}

export interface Temperature {
  id: string;
  name: string;
  celsius: number;
}

export interface StatusHistory {
  time: number;
  points: Point[];
  temperatures?: Temperature[];
}

export function bounded(value?: number, max = Infinity) {
  return value !== undefined && Number.isFinite(value) && value >= 0 && value <= max ? value : undefined;
}

export function liveStatus(system: Session["system"]) {
  const { memoryTotal, memoryAvailable, wan } = system;
  return {
    cpu: bounded(system.cpuUsage, 100),
    memory: Number.isFinite(memoryTotal) && memoryTotal > 0 && bounded(memoryAvailable, memoryTotal) !== undefined
      ? (memoryTotal - memoryAvailable) / memoryTotal * 100 : undefined,
    download: wan.up ? bounded(wan.rate?.download) : undefined,
    upload: wan.up ? bounded(wan.rate?.upload) : undefined,
  };
}

// 以路由器时钟和返回的时间戳为准, 上次响应之后增量读取, 滚动移除过期点.
export function mergeHistory(previous: StatusHistory | undefined, next: StatusHistory): StatusHistory {
  const windowStart = next.time - historySeconds;
  const currentStart = next.points[0]?.time ?? next.time + 1;
  const prefix = previous && previous.time <= next.time
    ? previous.points.filter(point => point.time > windowStart && point.time < currentStart) : [];
  return { ...next, points: [...prefix, ...next.points] };
}
