import { Spinner } from "@heroui/react";
import type { ProxyFilter } from "../../api/proxyTraffic";
import { formatBytes } from "../../api/traffic";
import { Icon } from "../../components/Icon";
import { defaultTrafficPeriodIndex, periods } from "../../devices/trafficPeriods";
import type { SessionChange } from "../useProxy";
import { selectedUsage, total, trafficLink } from "./selection";
import { useProxyTraffic } from "./useProxyTraffic";

type Props = ProxyFilter & { onChange: SessionChange };

export function TrafficEntry({ onChange, ...filter }: Props) {
  const { data, error } = useProxyTraffic(filter, onChange);
  const period = defaultTrafficPeriodIndex;
  const usage = data && selectedUsage(data.history, { period });
  const label = periods[period].name + "代理流量";
  const note = error || data?.reason || (usage?.state === "incomplete" ? "数据不完整, 仅展示已确认的用量"
    : usage?.state === "loading" ? "暂无统计记录" : "");
  const pending = !error && !data;
  return (
    <div className="proxy-usage-entry">
      <span className="text-muted">{label}</span>
      {pending ? <Spinner size="sm" /> : <strong>{usage?.value ? formatBytes(total(usage.value)) : "—"}</strong>}
      <a className="proxy-usage-link" href={trafficLink(filter)}>查看明细<Icon name="chevron" /></a>
      {note && <span className="w-full text-xs text-muted">{note}</span>}
    </div>
  );
}
