const scale = [10, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 25000, 50000, 100000];

// 保留常用局域网速率作主刻度. 整轮按峰值扩大量程, 避免在临界值附近反复切换.
export function dialScale(peak: number) {
  const end = scale.findIndex(limit => limit >= Math.max(1000, peak));
  const last = end === -1 ? scale.length : end + 1;
  return [0, ...scale.slice(last - 6, last)];
}

// 每段的刻度值不同, 指示点在相邻两条主刻度间线性移动.
export function dialFraction(value: number, ticks: number[]) {
  const next = ticks.findIndex(tick => tick > value);
  if (next < 0) return 1;
  if (next === 0) return 0;
  const base = ticks[next - 1];
  return (next - 1 + (value - base) / (ticks[next] - base)) / (ticks.length - 1);
}

export function displayValue(value: number | null) {
  return value === null ? "—" : value.toFixed(value < 10 ? 2 : 1);
}
