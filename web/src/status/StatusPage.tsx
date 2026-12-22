import { Card } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { clockDuration } from "../format";
import type { Point } from "./history";
import { NetworkCard } from "./NetworkCard";
import { ResourceMeter } from "./ResourceMeter";
import { SystemCard } from "./SystemCard";
import { TrafficCard } from "./TrafficCard";
import { WanTrafficCard } from "./WanTrafficCard";

interface Props {
  session: Session;
  history: Point[];
  refresh: () => void;
  onChange: (session: null) => void;
}

export function StatusPage({ session, history, refresh, onChange }: Props) {
  const { system } = session;
  return (
    <div className="status-page">
      <Card className="device-banner" aria-label="路由器">
        <h2 className="device-name">{system.hostname}</h2>
        <p><Icon name="clock" />运行时间 <strong>{clockDuration(system.uptime)}</strong></p>
      </Card>
      <div className="status-grid resources">
        <ResourceMeter metric="cpu" system={system} history={history} />
        <ResourceMeter metric="memory" system={system} history={history} />
        <TrafficCard system={system} history={history} />
        <SystemCard system={system} />
        <WanTrafficCard session={session} refresh={refresh} onChange={onChange} />
        <NetworkCard name="WAN" info={system.wan} />
        <NetworkCard name="LAN" info={system.lan} />
      </div>
    </div>
  );
}
