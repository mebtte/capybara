import type { SyncPlan, SyncResource } from "../api/webdav";
import { date } from "../format";
import { weekdays } from "../tasks/plans";
import { localTime } from "../tasks/Time";

export const names: Record<SyncResource, string> = {
  rules: "代理分流规则", outlets: "代理订阅与分组",
  hosts: "DNS 自定义规则", subscriptions: "DNS 自定义订阅", tasks: "定时任务",
};

export function planText({ kind, time, day }: SyncPlan) {
  if (kind === "hour") return time === "00:00" ? "每小时整点" : "每小时第 " + Number(time.slice(-2)) + " 分钟";
  return (kind === "week" ? "每" + weekdays[day] : "每天") + " " + time;
}

export function syncTime(seconds: number, timezone?: string) {
  if (!seconds || !timezone) return date(seconds);
  return localTime(seconds, timezone).replace(/:(\d\d)( UTC)?$/, "$2");
}
