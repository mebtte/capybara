import { Button, Label, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import type { SyncStatus } from "../api/webdav";
import { Icon } from "../components/Icon";
import { SyncSchedule } from "./SyncSchedule";
import { SyncDialog } from "./SyncDialog";
import { useSync, type SyncProps } from "./useSync";

const files = { hosts: "hosts.json", subscriptions: "dns-subscriptions.json", rules: "proxy-rules.json" };
const link = "text-accent underline underline-offset-2";
const line = "flex flex-wrap items-center justify-between gap-2";

export function SyncPanel(props: SyncProps & { resource: keyof typeof files }) {
  const sync = useSync(props);
  const file = files[props.resource];
  const interval = props.resource === "subscriptions" ? "每小时" : "每天";
  const { status, submit, locked, sending, loadError, error } = sync;
  const [snapshot, setSnapshot] = useState<SyncStatus>();
  const { enabled, configured, running, cron, missing, conflicts } = status ?? {};
  const waiting = cron === "pending" || cron === "conflict";
  const disabled = locked || waiting || (!enabled && (!configured || cron === "missing"));
  return (
    <section className="flex flex-col gap-2 border-t border-separator pt-3 text-sm wrap-anywhere" aria-label="WebDAV 同步">
      {status ? (
        <>
          <div className={line}>
            <Switch isSelected={enabled} isDisabled={disabled}
              onChange={on => submit(on ? "enable" : "disable", status)}>
              <Switch.Content><Label>WebDAV 同步</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
            </Switch>
            {sending === "enable" || sending === "disable" ? <Spinner size="sm" aria-label="正在保存" />
              : !configured ? <a href="#settings" className={link}>前往设置</a>
              : enabled && (
                <Button size="sm" variant="secondary" isPending={running || sending === "sync"}
                  isDisabled={locked || waiting} onPress={() => submit("sync", status)}>
                  {running || sending === "sync" ? <><Spinner size="sm" color="current" />正在同步</> :
                    <><Icon name="refresh" />立即同步</>}
                </Button>
              )}
          </div>
          {!configured ? <p className="text-muted">请先配置 WebDAV 地址和登录信息.</p> : (
            <p className="text-muted">{enabled ? "" : "开启后, "}本地修改立即同步到 {file}, {interval}检查远端更改.</p>
          )}
          {props.resource === "subscriptions" && <p className="text-muted">
            仅同步自定义订阅配置和顺序, 包括地址中的访问令牌. 预置订阅, 请求出口和规则内容由本机管理.
          </p>}
          <SyncSchedule sync={sync} label="同步" />
          {enabled && !running && (missing || !!conflicts?.length) && (
            <div className={line}>
              <p className="text-danger">{missing ? "远端文件 " + file + " 已丢失." : "有 " + conflicts?.length + " 处同步冲突."}</p>
              <Button size="sm" variant="secondary" isDisabled={locked || waiting}
                onPress={() => { sync.clearError(); setSnapshot(status); }}>{missing ? "恢复远端文件" : "处理冲突"}</Button>
            </div>
          )}
          {enabled && !running && status.error && <p role="alert" className="text-danger">{status.error}</p>}
        </>
      ) : !loadError && <Spinner size="sm" aria-label="正在读取 WebDAV 同步状态" />}
      {!snapshot && (loadError || error) && (
        <div role="alert" className={line + " text-danger"}>{loadError || error}
          {loadError && <Button size="sm" variant="secondary" onPress={sync.retry}>重新加载</Button>}
        </div>
      )}
      {snapshot && <SyncDialog file={file} sync={sync} snapshot={snapshot} close={() => setSnapshot(undefined)} />}
    </section>
  );
}
