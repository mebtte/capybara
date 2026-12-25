import type { Session } from "../api/session";
import { useMobileLayout } from "../hooks/useMobileLayout";
import { NetworkCard } from "./NetworkCard";
import { ResourceMeter } from "./ResourceMeter";
import { SystemCard } from "./SystemCard";
import { TemperatureCard } from "./TemperatureCard";
import { TrafficCard } from "./TrafficCard";
import { WanTrafficCard } from "./WanTrafficCard";
import { useStatusHistory } from "./useStatusHistory";

const empty = { points: [], time: 0 };

interface Props {
  session: Session;
  refresh: () => void;
  onChange: (session: null) => void;
}

export function StatusPage({ session, refresh, onChange }: Props) {
  const { system } = session;
  const history = useStatusHistory(onChange);
  const mobile = useMobileLayout();
  return (
    <div className="status-page">
      <div className="status-grid resources">
        <ResourceMeter metric="cpu" system={system} history={history ?? empty} />
        <ResourceMeter metric="memory" system={system} history={history ?? empty} />
        <TrafficCard system={system} history={history ?? empty} />
        <SystemCard system={system} />
        {!!history?.temperatures?.length && <TemperatureCard history={history} sensors={history.temperatures} mobile={mobile} />}
        <WanTrafficCard session={session} refresh={refresh} onChange={onChange} />
        <NetworkCard name="WAN" info={system.wan} />
        <NetworkCard name="LAN" info={system.lan} />
      </div>
    </div>
  );
}
