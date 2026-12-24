import { lazy, Suspense, useState } from "react";
import { Spinner } from "@heroui/react";
import { useDeviceList } from "../devices/useDeviceList";
import { DevicesPage, DeviceActions } from "../devices/DevicesPage";
import type { Session } from "../api/session";
import { LogActions, LogsPage } from "../logs/LogsPage";
import { useLogs } from "../logs/useLogs";
import { SystemPage } from "../system/SystemPage";
import { SettingsPage } from "../settings/SettingsPage";
import { RebootNow } from "../reboot/RebootNow";
import { SpeedPage } from "../speed/SpeedPage";
import { StatusActions } from "../status/StatusActions";
import { StatusPage } from "../status/StatusPage";
import { useStatus } from "../status/useStatus";
import { WiFiPage } from "../wifi/WiFiPage";
import { isDnsPage, isProxyPage, useNavigation } from "./navigation";
import { PageHeader } from "./PageHeader";
import { Sidebar } from "./Sidebar";

const ProxyPage = lazy(() => import("../proxy/ProxyPage").then(m => ({ default: m.ProxyPage })));
const TasksPage = lazy(() => import("../tasks/TasksPage"));
const SyncPage = lazy(() => import("../webdav/SyncPage"));
const DnsPage = lazy(() => import("../dnsStats/DnsPage"));

interface Props {
  session: Session;
  onChange: (session: Session | null) => void;
}

export default function Overview({ session, onChange }: Props) {
  const navigation = useNavigation();
  const [taskActions, setTaskActions] = useState<HTMLDivElement | null>(null);
  const showingStatus = navigation.page === "status";
  const status = useStatus(session.system, onChange, showingStatus);
  const logs = useLogs(navigation.page === "logs", onChange);
  const devices = useDeviceList(navigation.page === "devices", onChange);

  return (
    <div className="dashboard">
      <Sidebar navigation={navigation} onSignOut={status.signOut} signingOut={status.signingOut} />
      <main className="workspace">
        <PageHeader navigation={navigation}>
          {showingStatus && <StatusActions status={status} />}
          {navigation.page === "devices" && <DeviceActions list={devices} />}
          {navigation.page === "logs" && <LogActions logs={logs} />}
          {navigation.page === "tasks" && <div ref={setTaskActions} />}
          {navigation.page === "system" && <RebootNow onChange={onChange} />}
        </PageHeader>
        <div className="page-width page-content">
          {status.error && <p role="alert" className="page-error">{status.error}</p>}
          {showingStatus && <StatusPage session={session} history={status.history} refresh={status.refresh} onChange={onChange} />}
          {navigation.page === "devices" && <DevicesPage list={devices} onChange={onChange} />}
          {navigation.page === "wifi" && <WiFiPage onChange={onChange} />}
          {navigation.page === "tasks" && (
            <Suspense fallback={<Spinner className="mx-auto my-10" />}>
              <TasksPage actions={taskActions} onChange={onChange} />
            </Suspense>
          )}
          {navigation.page === "sync" && (
            <Suspense fallback={<Spinner className="mx-auto my-10" />}>
              <SyncPage onChange={onChange} />
            </Suspense>
          )}
          {isProxyPage(navigation.page) && (
            <Suspense fallback={<Spinner className="mx-auto my-10" />}>
              <ProxyPage page={navigation.page} key={navigation.page} onChange={onChange} />
            </Suspense>
          )}
          {navigation.page === "speed" && <SpeedPage hostname={session.system.hostname} onChange={onChange} />}
          {navigation.page === "logs" && <LogsPage logs={logs} onChange={onChange} />}
          {navigation.page === "system" && (
            <SystemPage session={session} onRename={status.rename} onChange={onChange} />
          )}
          {navigation.page === "settings" && <SettingsPage runtimeUser={session.runtimeUser} onChange={onChange} />}
          {isDnsPage(navigation.page) && (
            <Suspense fallback={<Spinner className="mx-auto my-10" />}>
              <DnsPage page={navigation.page} onChange={onChange} />
            </Suspense>
          )}
        </div>
      </main>
    </div>
  );
}
