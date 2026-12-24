import { Button } from "@heroui/react";
import { useState } from "react";
import type { SyncStatus } from "../api/webdav";
import { CronStatus } from "./CronStatus";
import { SyncDialog } from "./SyncDialog";
import type { Sync } from "./useSync";

const files = {
  hosts: "hosts.json", subscriptions: "dns-subscriptions.json", rules: "proxy-rules.json", outlets: "proxy-outlets.json",
};

export function SyncIssues({ sync, compact = false }: { sync: Sync; compact?: boolean }) {
  const [snapshot, setSnapshot] = useState<SyncStatus>();
  const { status, resource, loadError, error, manualLocked } = sync;
  const file = resource !== "tasks" && files[resource];
  // 手动同步和自动同步共用同一份冲突记录, 关闭计划后仍能完成核对.
  return (
    <>
      <CronStatus sync={sync} compact={compact} />
      {file && status && !status.running && (status.missing || !!status.conflicts?.length) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-danger">{status.missing ? "远端文件 " + file + " 已丢失." : "有 " + status.conflicts?.length + " 处同步冲突."}</p>
          <Button size="sm" variant="secondary" isDisabled={manualLocked}
            onPress={() => { sync.clearError(); setSnapshot(status); }}>{status.missing ? "恢复远端文件" : "处理冲突"}</Button>
        </div>
      )}
      {!status?.running && status?.error && <p role="alert" className="text-danger">{status.error}</p>}
      {!snapshot && (loadError || error) && (
        <div role="alert" className="flex flex-wrap items-center justify-between gap-2 text-danger">{loadError || error}
          {loadError && <Button size="sm" variant="secondary" onPress={sync.retry}>重新加载</Button>}
        </div>
      )}
      {file && snapshot && <SyncDialog file={file} sync={sync} snapshot={snapshot} close={() => setSnapshot(undefined)} />}
    </>
  );
}
