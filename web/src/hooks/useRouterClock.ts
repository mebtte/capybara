import { useEffect, useState } from "react";
import { routerClock } from "../api/time";

// 以最近一次读取的路由器时间为准, 在浏览器端逐秒更新显示.
export function useRouterClock(routerTime?: string) {
  const [elapsed, setElapsed] = useState(0);
  useEffect(() => {
    if (!routerTime) return;
    const start = Date.now();
    const update = () => setElapsed(Date.now() - start);
    update();
    const timer = setInterval(update, 1000);
    return () => clearInterval(timer);
  }, [routerTime]);
  if (!routerTime) return;
  const offset = routerTime.endsWith("Z") ? "" : routerTime.slice(-6);
  return { clock: routerClock(routerTime, elapsed), now: Date.parse(routerTime) + elapsed, offset: "UTC" + offset };
}
