import { Button, Card, Spinner } from "@heroui/react";
import type { Session } from "../api/session";
import { loadSettings } from "../api/settings";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { PortEditor } from "./PortEditor";
import { RecoveryPanel } from "./RecoveryPanel";
import { UpdateRow } from "./UpdateRow";
import { WebDAVRow } from "./WebDAVRow";

interface Props {
  runtimeUser: Session["runtimeUser"];
  onChange: (session: null) => void;
}

function RuntimeUser({ user }: { user: Session["runtimeUser"] }) {
  if (!user || !Number.isSafeInteger(user.uid) || user.uid < 0) return "暂不可用";
  if (typeof user.name !== "string" || !user.name) return `UID ${user.uid}`;
  return <>{user.name} <span className="text-muted">UID {user.uid}</span></>;
}

export function SettingsPage({ runtimeUser, onChange }: Props) {
  const { saved, error, retry, clear } = useSetting(loadSettings, onChange);

  return (
    <div className="system-stack">
      <RecoveryPanel onChange={onChange} />
      <Card className="system-settings">
        <div className="system-row">
          <Card.Title><Icon name="wired" />运行端口</Card.Title>
          {saved ? (
            <>
              <p>{saved.port} {saved.fixed && <span className="text-muted">由启动参数 -listen 指定</span>}</p>
              {!saved.fixed && <PortEditor port={saved.port} onChange={onChange} onReload={() => { clear(); retry(); }} />}
            </>
          ) : error ? (
            <>
              <p role="alert" className="text-danger">{error}</p>
              <Button variant="secondary" size="sm" onPress={retry}>重新加载</Button>
            </>
          ) : <Spinner size="sm" />}
        </div>
        <div className="system-row">
          <Card.Title><Icon name="user" />运行用户</Card.Title>
          <p><RuntimeUser user={runtimeUser} /></p>
        </div>
        <WebDAVRow onChange={onChange} />
        <UpdateRow onChange={onChange} />
      </Card>
    </div>
  );
}
