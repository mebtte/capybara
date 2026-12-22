import { Button, Card, Spinner } from "@heroui/react";
import type { HostnameSnapshot } from "../api/hostname";
import type { Session } from "../api/session";
import { loadTimezones } from "../api/timezone";
import { Icon } from "../components/Icon";
import { useRouterClock } from "../hooks/useRouterClock";
import { useSetting } from "../hooks/useSetting";
import { PowerHistory } from "../reboot/PowerHistory";
import { FirmwareRow } from "./firmware/FirmwareRow";
import { HostnameEditor } from "./HostnameEditor";
import { TimezoneEditor } from "./TimezoneEditor";

interface Props {
  session: Session;
  onRename: (name: string, expected: HostnameSnapshot) => Promise<void>;
  onChange: (session: Session | null) => void;
}

function LocalTime({ time, onChange }: { time?: string; onChange: Props["onChange"] }) {
  // 运行时长和设备时间共用读到的时钟, 包括打开记录弹窗前经过的时间.
  const local = useRouterClock(time);
  return (
    <div className="system-row">
      <Card.Title><Icon name="clock" />路由器时间</Card.Title>
      {local ? (
        <p>{local.clock.toISOString().slice(0, 19).replace("T", " ")} <span className="text-muted">{local.offset}</span></p>
      ) : <p className="text-muted">—</p>}
      <PowerHistory now={local?.now} onChange={onChange} />
    </div>
  );
}

export function SystemPage({ session, onRename, onChange }: Props) {
  const { saved, apply, error, retry } = useSetting(loadTimezones, onChange);

  return (
    <Card className="system-settings">
      <div className="system-row">
        <Card.Title><Icon name="router" />设备名</Card.Title>
        <p>{session.system.hostname}</p>
        <HostnameEditor session={session} onChange={onChange} onSave={onRename} />
      </div>
      <div className="system-row">
        <Card.Title><Icon name="globe" />系统时区</Card.Title>
        {saved ? (
          <>
            <p>{saved.current}</p>
            <TimezoneEditor saved={saved} apply={apply} />
          </>
        ) : error ? (
          <>
            <p className="text-danger">{error}</p>
            <Button variant="secondary" size="sm" onPress={retry}>重新加载</Button>
          </>
        ) : <Spinner size="sm" />}
      </div>
      <LocalTime time={saved?.routerTime} onChange={onChange} />
      <FirmwareRow onChange={onChange} />
    </Card>
  );
}
