import { useEffect, useState } from "react";
import type { Snapshot } from "../api/tasks";

// 按路由器时区显示, 兼容只提供 UTC 偏移的固定时区, 未知 IANA 别名回退到 UTC.
export function localTime(seconds: number, timezone: string) {
  const offset = /^([+-])(\d\d):(\d\d)$/.exec(timezone);
  if (offset) {
    const minutes = (+offset[2] * 60 + +offset[3]) * (offset[1] === "+" ? 1 : -1);
    return new Date(seconds * 1000 + minutes * 60000).toISOString().slice(0, 19).replace("T", " ");
  }
  const date = new Date(seconds * 1000);
  try {
    return date.toLocaleString("sv-SE", { timeZone: timezone });
  } catch {
    return date.toISOString().slice(0, 19).replace("T", " ") + " UTC";
  }
}

export function RouterTime({ time, timezone }: Pick<Snapshot, "time" | "timezone">) {
  const [now, setNow] = useState(time);
  useEffect(() => {
    const start = Date.now();
    setNow(time);
    const timer = setInterval(() => setNow(time + (Date.now() - start) / 1000), 1000);
    return () => clearInterval(timer);
  }, [time]);
  return (
    <p className="text-sm text-muted">路由器时间 {localTime(now, timezone).slice(11)} · {timezone}</p>
  );
}
