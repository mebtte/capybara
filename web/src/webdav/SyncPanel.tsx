import { Button, Label, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import type { SyncStatus } from "../api/webdav";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { date } from "../format";
import { SyncDialog } from "./SyncDialog";
import { useSync, type SyncProps } from "./useSync";

const link = "text-accent underline underline-offset-2";
const line = "flex flex-wrap items-center justify-between gap-2";
const cronMessage = {
  missing: "请检查 OpenWrt 的 cron 服务和卡皮巴拉程序是否已安装.",
  stopped: "cron 未运行或已关闭开机自启.",
  conflict: "同步计划已被修改, 请核对 /etc/crontabs/root 中的 WebDAV 同步任务.",
  pending: <>同步计划待恢复, 可在<a href="#settings" className={link}>设置</a>中查看进度.</>,
};

export function SyncPanel(props: SyncProps) {
  const sync = useSync(props);
  const file = props.resource === "hosts" ? "hosts.json" : "proxy-rules.json";
  const { status, submit, locked, sending, loadError, error } = sync;
  const [snapshot, setSnapshot] = useState<SyncStatus>();
  const { enabled, configured, running, lastAt, nextAt, cron, missing, conflicts } = status ?? {};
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
            <p className="text-muted">{enabled ? "" : "开启后, "}本地修改立即同步到 {file}, 每小时检查远端更改.</p>
          )}
          {enabled && (
            <dl className="flex flex-wrap gap-x-6 gap-y-1">
              <div className="flex gap-2"><dt className="text-muted">上次同步</dt><dd>{date(lastAt)}</dd></div>
              <div className="flex gap-2"><dt className="text-muted">下次同步</dt><dd>{date(nextAt)}</dd></div>
            </dl>
          )}
          {cron && (configured || enabled) && (
            <div className={line}>
              <p className="text-muted">{cronMessage[cron]}{cron === "stopped" && !enabled && " 开启同步时会启动 cron 并设置开机自启."}</p>
              {cron === "stopped" && enabled && <ServiceSetupButton size="sm" variant="secondary" busy={sending === "repair"}
                isDisabled={locked} action="启动并启用 cron" onPress={() => submit("repair", status)} />}
              {(cron === "missing" || cron === "conflict") &&
                <Button size="sm" variant="secondary" isDisabled={locked} onPress={sync.retry}>重新检查</Button>}
            </div>
          )}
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
