import { validSource, validSubscription, type ProxyFilter, type ProxyUsage } from "../../api/proxyTraffic.ts";
import { validRouterTime } from "../../api/time.ts";
import { confirmedTraffic, type Bytes, type TrafficHistory } from "../../api/traffic.ts";
import { defaultTrafficPeriodIndex, periods, trafficPeriod } from "../../devices/trafficPeriods.ts";

export type View = "source" | "subscription";
export interface Selection extends ProxyFilter {
  period: number;
  date?: string;
  view: View;
}

export function trafficParams({ source, subscription, period = defaultTrafficPeriodIndex, date }: Partial<Selection>) {
  const params = new URLSearchParams({ days: String(periods[period].days) });
  if (source) params.set("source", source.toLowerCase());
  if (subscription) params.set("subscription", subscription);
  if (date) params.set("date", date);
  return params.toString();
}

// 详情入口只传标识, 按服务器给出的最新名称展示. 刷新和浏览器返回时恢复同一组筛选.
export function trafficLink(selection: Partial<Selection>) {
  const natural = selection.source ? "subscription" : "source";
  const view = selection.view && selection.view !== natural ? "&view=" + selection.view : "";
  return "#proxy?" + trafficParams(selection) + view;
}

export function readSelection(hash: string): Selection {
  const params = new URLSearchParams(hash.split("?")[1]);
  const source = params.get("source")?.toLowerCase();
  const subscription = params.get("subscription");
  const date = params.get("date");
  const index = periods.findIndex(p => String(p.days) === params.get("days"));
  const period = index < 0 ? defaultTrafficPeriodIndex : index;
  const result: Selection = { period, view: "source" };
  if (source && validSource(source)) result.source = source;
  if (subscription && validSubscription(subscription)) result.subscription = subscription;
  if (periods[period].days > 1 && date && validRouterTime(date + "T00:00:00Z")) result.date = date;
  if (result.source) result.view = result.subscription && params.get("view") === "source" ? "source" : "subscription";
  else if (!result.subscription && params.get("view") === "subscription") result.view = "subscription";
  return result;
}

// 选择一项后切换到另一维度. 切回原维度时只解除这一项, 保留另一个筛选和日期.
export function drill(state: Selection, key: View, id?: string): Selection {
  return { ...state, [key]: id, view: id ? (key === "source" ? "subscription" : "source") : key };
}

export function selectedUsage(history: TrafficHistory, { period, date }: Pick<Selection, "period" | "date">) {
  const { daily } = trafficPeriod(history, period);
  const day = date ? daily.find(row => row.date === date) : undefined;
  const state = date ? day?.state ?? "missing" : history.states[period];
  const bytes = date ? (day && "upload" in day ? day : null) : history.totals[period];
  const value = confirmedTraffic(state, bytes);
  return { daily, state, value };
}

export function total(row: Bytes) {
  return row.download + row.upload;
}

export function ranked(rows: ProxyUsage[], selected?: string) {
  return rows.filter(row => (!selected || row.id === selected) && total(row) > 0)
    .sort((a, b) => total(b) - total(a));
}

export function percentage(n: number) {
  return n > 0 && n < 0.1 ? "<0.1%" : n.toFixed(1) + "%";
}
