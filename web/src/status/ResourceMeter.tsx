import { Card, Meter } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { memory } from "../format";
import { liveStatus, type StatusHistory } from "./history";
import type { Series } from "./plot";
import { Trend } from "./Trend";

interface Props {
  metric: "cpu" | "memory";
  system: Session["system"];
  history: StatusHistory;
}

const resourceSeries: Record<Props["metric"], Series[]> = {
  cpu: [{ key: "cpu", value: point => point.cpu }],
  memory: [{ key: "memory", value: point => point.memory }],
};

export function ResourceMeter({ metric, system, history }: Props) {
  const cpu = metric === "cpu";
  const label = cpu ? "CPU 使用率" : "内存使用率";
  const percent = liveStatus(system)[metric];
  const cores = system.cpuCores ?? 0;
  const used = system.memoryTotal - system.memoryAvailable;
  const title = (
    <Card.Title>
      <Icon name={metric} />{label}
      {cpu && Number.isSafeInteger(cores) && cores > 0 && <span className="status-note">{cores} 核</span>}
      {!cpu && percent !== undefined && <span className="status-note">{memory(used)} / {memory(system.memoryTotal)}</span>}
    </Card.Title>
  );
  const trend = <Trend points={history.points} end={history.time} series={resourceSeries[metric]} label={label + "趋势"} />;
  if (percent === undefined) {
    return (
      <Card className="status-card resource-card">
        {title}
        <div className="resource-value text-muted">暂不可用</div>
        {trend}
      </Card>
    );
  }

  const value = cpu ? Math.round(percent * 10) / 10 : Math.round(percent);
  return (
    <Card className="status-card resource-card">
      <Meter value={cpu ? percent : used} maxValue={cpu ? 100 : system.memoryTotal}
        aria-label={label} valueLabel={`${value}%`}>
        {title}
        <div className="resource-value">
          <Meter.Output>{value}<small>%</small></Meter.Output>
        </div>
      </Meter>
      {trend}
    </Card>
  );
}
