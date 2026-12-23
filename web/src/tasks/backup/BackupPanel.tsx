import { Button, Label, Modal, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import type { Snapshot } from "../../api/tasks";
import type { SyncStatus } from "../../api/webdav";
import { Icon } from "../../components/Icon";
import { SyncSchedule } from "../../webdav/SyncSchedule";
import type { useSync } from "../../webdav/useSync";
import { RemoteDialog } from "./RemoteDialog";

interface Props {
  sync: ReturnType<typeof useSync>;
  snapshot: Snapshot;
  onChange: (session: null) => void;
  refresh: () => void;
}

const schedule = "每天自动备份一次, 任务变更后立即备份.";

export function BackupPanel({ sync, ...props }: Props) {
  const { status, submit, locked, sending, loadError, error } = sync;
  const [confirm, setConfirm] = useState<SyncStatus>();
  const [remote, setRemote] = useState(false);
  const { enabled, configured, running, cron } = status ?? {};
  const waiting = cron === "pending" || cron === "conflict";
  const disabled = locked || waiting || (!enabled && (!configured || cron === "missing"));
  const stale = confirm && confirm.revision !== status?.revision;
  return (
    <section className="flex flex-col gap-2 border-t border-separator pt-3 text-sm" aria-label="WebDAV 自动备份">
      {status ? (
        <>
          <div className="task-row">
            <Switch isSelected={enabled} isDisabled={disabled} onChange={on => {
              sync.clearError();
              if (on) setConfirm(status);
              else void submit("disable", status);
            }}>
              <Switch.Content><Label>WebDAV 自动备份</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
            </Switch>
            {!configured ? <a href="#settings" className="text-accent underline underline-offset-2">前往设置</a> : (
              <div className="flex flex-wrap items-center gap-2">
                {sending === "disable" && <Spinner size="sm" aria-label="正在关闭自动备份" />}
                {enabled && (
                  <Button size="sm" variant="secondary" isDisabled={locked || waiting} isPending={running || sending === "sync"}
                    onPress={() => submit("sync", status)}>
                    {running || sending === "sync" ? <><Spinner size="sm" color="current" />正在备份</> :
                      <><Icon name="upload" />立即备份</>}
                  </Button>
                )}
                <Button size="sm" variant="secondary" isDisabled={locked} onPress={() => setRemote(true)}>
                  <Icon name="cloud" />查看远程
                </Button>
              </div>
            )}
          </div>
          {!configured && <p className="text-muted">请先配置 WebDAV 地址和登录信息.</p>}
          {enabled && <p className="text-muted">{schedule} 脚本以明文保存.</p>}
          <SyncSchedule sync={sync} label="备份" />
          {enabled && !running && status.error && <p role="alert" className="text-danger">{status.error}</p>}
        </>
      ) : !loadError && <Spinner size="sm" aria-label="正在读取备份状态" />}
      {!confirm && (loadError || error) && (
        <div role="alert" className="task-row text-danger">{loadError || error}
          {loadError && <Button size="sm" variant="secondary" onPress={sync.retry}>重新加载</Button>}
        </div>
      )}
      {remote && <RemoteDialog {...props} close={() => setRemote(false)} />}
      {confirm && (
        <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={!!sending}
          onOpenChange={open => { if (!open && !sending) setConfirm(undefined); }}>
          <Modal.Container placement="center" size="md" scroll="inside">
            <Modal.Dialog>
              <Modal.Header><Modal.Heading>开启 WebDAV 自动备份</Modal.Heading></Modal.Header>
              <Modal.Body className="flex flex-col gap-3 text-sm wrap-anywhere">
                <p>将本机预设任务和自定义脚本备份到 tasks.json, 保留仅远程存在的任务. 删除本机任务时会同时删除对应备份.</p>
                <p>{schedule}</p>
                <p className="task-warning">脚本以明文保存, 有权读取 WebDAV 目录的人都能查看. 建议将密码和令牌单独保存在路由器本地.</p>
                {confirm.cron === "stopped" && <p>开启后将启动 cron 并设置开机自启.</p>}
                {(stale || loadError || error) && <p role="alert" className="text-danger">
                  {stale ? "备份设置已变化, 请关闭后重新核对." : loadError || error}
                </p>}
              </Modal.Body>
              <Modal.Footer>
                <Button variant="secondary" isDisabled={!!sending} onPress={() => setConfirm(undefined)}>取消</Button>
                <Button isDisabled={disabled || stale} isPending={!!sending} onPress={async () => {
                  if (await submit("enable", confirm)) setConfirm(undefined);
                }}>
                  {sending && <Spinner size="sm" color="current" />}确认开启
                </Button>
              </Modal.Footer>
            </Modal.Dialog>
          </Modal.Container>
        </Modal.Backdrop>
      )}
    </section>
  );
}
