export function duration(seconds: number) {
  const minutes = Math.floor(seconds / 60);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  if (seconds < 60) return `${seconds} 秒`;
  return [days && `${days} 天`, hours && `${hours % 24} 小时`, `${minutes % 60} 分钟`]
    .filter(Boolean).join(" ");
}

export function clockDuration(seconds: number): string {
  // 以 24 小时为一天, 单独显示完整天数和剩余时分秒.
  const days = Math.floor(seconds / 86400);
  const clock = [Math.floor(seconds / 3600) % 24, Math.floor(seconds / 60) % 60, Math.floor(seconds) % 60]
    .map(value => String(value).padStart(2, "0")).join(":");
  return days ? `${days} 天 ${clock}` : clock;
}

export function memory(bytes: number) {
  return `${Math.round(bytes / 1024 / 1024)} MiB`;
}

const capacityUnits = ["B", "KiB", "MiB", "GiB", "TiB"];

// 状态页按容量选择单位. 空间检查按 MiB 或更小单位向上或向下取整, 保留细小差额.
export function capacity(bytes: number, round?: (n: number) => number) {
  const maxUnit = round ? 2 : capacityUnits.length - 1;
  let unit = 0;
  while (bytes >= 1024 && unit < maxUnit) {
    bytes /= 1024;
    unit++;
  }
  return `${(round ?? Math.round)(bytes * 100) / 100} ${capacityUnits[unit]}`;
}

export function date(seconds?: number) {
  return seconds ? new Date(seconds * 1000).toLocaleString("zh-CN", { hour12: false }) : "暂无";
}
