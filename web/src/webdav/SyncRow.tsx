import { Button, Spinner } from "@heroui/react";
import { useState } from "react";
import type { SyncStatus } from "../api/webdav";
import { Icon } from "../components/Icon";
import { names, planText, syncTime } from "./plan";
import { ScheduleEditor } from "./ScheduleEditor";
import { AutoSwitch, RunButton, syncHints } from "./SyncActions";
import { SyncIssues } from "./SyncIssues";
import type { Sync } from "./useSync";

export function SyncRow({ sync, active }: { sync: Sync; active: boolean }) {
  const [editing, setEditing] = useState<SyncStatus>();
  const { status, label, resource, locked, waiting, loadError } = sync;
  const name = names[resource];
  return (
    <section id={"sync-" + resource} aria-label={name} className="sync-row" data-active={active}>
      <div className="sync-summary">
        <div className="sync-name">
          <h3 className="font-semibold">{name}</h3>
          <AutoSwitch sync={sync} />
        </div>
        {status ? (
          <>
            <dl className="sync-values">
              <div><dt>{label}周期</dt><dd>{status.cron === "conflict" ? "待核对" : planText(status.plan)}</dd></div>
              <div><dt>上次{label}</dt><dd>{syncTime(status.lastAt, status.timezone)}</dd></div>
              <div><dt>下次{label}</dt><dd>{waiting ? "待核对" : !status.enabled ? "仅手动" : status.cron ? "待恢复" :
                syncTime(status.nextAt, status.timezone)}</dd></div>
            </dl>
            <div className="sync-actions">
              <RunButton sync={sync} />
              <Button size="sm" variant="ghost" isDisabled={locked || waiting || !status.configured}
                onPress={() => { sync.clearError(); setEditing(status); }}>
                <Icon name="edit" />编辑
              </Button>
            </div>
          </>
        ) : !loadError && <Spinner size="sm" aria-label={"正在读取" + name + "状态"} />}
      </div>
      {syncHints[resource] && <p className="text-muted">{syncHints[resource]}</p>}
      <SyncIssues sync={sync} />
      {editing && <ScheduleEditor snapshot={editing} sync={sync} close={() => setEditing(undefined)} />}
    </section>
  );
}
