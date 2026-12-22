import { bandwidthDuration, type BandwidthSample } from "../api/speed.ts";

export function speedTrend(samples: BandwidthSample[]) {
  // 两个方向都从各自的预热结束时计时. 最后一次回报和结算同刻时, 采用结算值.
  const groups = { download: new Map<number, number>(), upload: new Map<number, number>() };
  for (const { direction, elapsed, mbps } of samples) groups[direction].set(elapsed, mbps);

  const duration = Math.max(bandwidthDuration, ...samples.map(sample => sample.elapsed));
  const seconds = Math.floor(duration / 1000);
  const interval = Math.max(1, Math.ceil(seconds / 4));
  const times = Array.from({ length: Math.floor(seconds / interval) + 1 }, (_, i) => i * interval);

  // 两条曲线共用四档等距刻度, 让低速和千兆链路都能看清变化.
  const quarter = Math.max(0.001, ...groups.download.values(), ...groups.upload.values()) / 4;
  const increment = 10 ** Math.floor(Math.log10(quarter)) / 2;
  const step = Math.ceil(quarter / increment) * increment;
  const ticks = [4, 3, 2, 1, 0].map(i => Number((i * step).toPrecision(4)));
  const lines = (["download", "upload"] as const).filter(direction => groups[direction].size).map(direction => {
    const group = groups[direction];
    const points = Array.from(group, ([ms, rate]) => ({
      x: ms / duration * 100, y: (1 - rate / ticks[0]) * 100,
    }));
    return { direction, points, min: Math.min(...group.values()), max: Math.max(...group.values()) };
  });
  return { lines, ticks, times, duration };
}
