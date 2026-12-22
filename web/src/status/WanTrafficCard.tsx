import { Card } from "@heroui/react";
import { useMemo, useState } from "react";
import type { Session } from "../api/session";
import { formatBytes, readTrafficHistory, validBytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { TrafficArchiveWarning } from "../devices/TrafficArchiveWarning";
import { defaultTrafficPeriodIndex } from "../devices/trafficPeriods";
import { TrafficStorageWarning } from "../devices/TrafficStorageWarning";
import { TrafficSummary } from "../devices/TrafficSummary";
import type { SessionExpired } from "../devices/useDeviceList";

interface Props {
  session: Session;
  refresh: () => void;
  onChange: SessionExpired;
}

export function WanTrafficCard({ session, refresh, onChange }: Props) {
  const [selected, setSelected] = useState(defaultTrafficPeriodIndex);
  const data = useMemo(() => readTrafficHistory(session.wanTraffic), [session.wanTraffic]);
  const counter = session.system.wan.traffic;
  const title = <Card.Title><Icon name="activity" />路由器流量</Card.Title>;
  return (
    <Card className="status-card wan-traffic" aria-label="路由器流量">
      {data ? <TrafficSummary data={data} title={title} selected={selected} onSelect={setSelected} /> : <>
        {title}
        <p className="text-muted">暂时无法读取按日统计, 请稍后刷新.</p>
      </>}
      {/* 接口累计值会随 WAN 网络设备重建而清零, 与上方的按日统计独立展示. */}
      {validBytes(counter) && (
        <div className="wan-counter">
          <span>WAN 接口累计</span>
          <span><Icon name="arrow" />下载 <strong>{formatBytes(counter.download)}</strong></span>
          <span><Icon name="arrow" />上传 <strong>{formatBytes(counter.upload)}</strong></span>
        </div>
      )}
      {data?.archiveIssue && <TrafficArchiveWarning issue={data.archiveIssue} refresh={refresh} onChange={onChange} />}
      {data?.storage && <TrafficStorageWarning {...data.storage} />}
    </Card>
  );
}
