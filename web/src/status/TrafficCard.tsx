import { Card } from "@heroui/react";
import type { Session } from "../api/session";
import { formatBytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { liveStatus, type StatusHistory } from "./history";
import type { Series } from "./plot";
import { Trend } from "./Trend";

function count(value: number | undefined, unit: string) {
  return value !== undefined && Number.isSafeInteger(value) && value >= 0 ? `${value} ${unit}` : "—";
}

function speed(value?: number) {
  return value === undefined ? "—" : formatBytes(value) + "/s";
}

const rateSeries: Series[] = [
  { key: "download", value: point => point.download },
  { key: "upload", value: point => point.upload, dash: "5 3" },
];

function rateAxis(value: number) {
  return value ? speed(value) : "0";
}

export function TrafficCard({ system, history }: { system: Session["system"]; history: StatusHistory }) {
  const rate = liveStatus(system);
  // 两条曲线共用峰值刻度, 便于比较下载和上传.
  const ceiling = history.points.reduce((top, point) => Math.max(top, point.download ?? 0, point.upload ?? 0), 1);
  return (
    <Card className="status-card traffic-card">
      <Card.Title>
        <Icon name="exchange" />网络
      </Card.Title>
      <dl className="network-metrics wan-rates" aria-label="WAN 网速">
        <div><dt data-series="download"><Icon name="download" />下载</dt><dd>{speed(rate.download)}</dd></div>
        <div><dt data-series="upload"><Icon name="upload" />上传</dt><dd>{speed(rate.upload)}</dd></div>
      </dl>
      <Trend points={history.points} end={history.time} series={rateSeries} top={ceiling}
        label="WAN 下载和上传速率趋势" axis={rateAxis} />
      <dl className="network-metrics status-footer">
        <div><dt><Icon name="wifi" />WiFi 网络</dt><dd>{count(system.wifiCount, "个")}</dd></div>
        <div><dt><Icon name="devices" />连接设备</dt><dd>{count(system.deviceCount, "台")}</dd></div>
      </dl>
    </Card>
  );
}
