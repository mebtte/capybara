import { Button, Label, Modal, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import type { SyncResource, SyncStatus } from "../api/webdav";
import { Icon } from "../components/Icon";
import { names, planText } from "./plan";
import type { Sync } from "./useSync";

interface Confirmation {
  sync: Sync;
  snapshot: SyncStatus;
  action: "enable" | "sync";
  close: () => void;
}

export const syncHints: Partial<Record<SyncResource, string>> = {
  subscriptions: "同步自定义订阅配置和顺序, 包括地址中的访问令牌. 预置订阅, 请求出口和规则内容由本机管理.",
  outlets: "完整订阅地址会以明文保存到 WebDAV, 包括账号, 密码和访问令牌. 请使用私有目录, 只向可信的用户和路由器授权.",
};

function Confirm({ sync, snapshot, action, close }: Confirmation) {
  const { resource, label, submit, sending, locked, loadError, error, status } = sync;
  const enabling = action === "enable";
  const title = enabling ? (resource === "tasks" ? "开启 WebDAV 自动备份" : "开启" + names[resource] + "自动同步")
    : "立即" + label + names[resource];
  const stale = snapshot.revision !== status?.revision;
  return (
    <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={!!sending}
      onOpenChange={open => { if (!open && !sending) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{title}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3 text-sm wrap-anywhere">
            {resource === "tasks" ? (
              <>
                <p>将本机预设任务和自定义脚本备份到 tasks.json, 保留仅远程存在的任务.</p>
                {enabling && (
                  <p>{planText(snapshot.plan)} 自动备份, 任务变更后立即备份. 删除本机任务时会同时删除对应备份.</p>
                )}
                <p className="task-warning">脚本以明文保存, 有权读取 WebDAV 目录的人都能查看. 建议将密码和令牌单独保存在路由器本地.</p>
              </>
            ) : (
              <>
                {resource === "outlets" && (
                  <p>订阅和分组一起双向同步, 包括更新周期, 选择策略, 成员和排列顺序. 删除操作也会同步到其他路由器.</p>
                )}
                {enabling && <p>开启时和本地修改后立即同步, 并于{planText(snapshot.plan)} 自动同步.</p>}
                <p className="task-warning">{syncHints[resource]}</p>
              </>
            )}
            {enabling && snapshot.cron === "stopped" && <p>开启后将启动 cron 并设置开机自启.</p>}
            {(stale || loadError || error) && <p role="alert" className="text-danger">
              {stale ? label + "设置已变化, 请关闭后重新核对." : loadError || error}
            </p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={!!sending} onPress={close}>取消</Button>
            <Button isDisabled={locked || stale} isPending={!!sending} onPress={async () => {
              if (await submit(action, snapshot)) close();
            }}>
              {sending && <Spinner size="sm" color="current" />}{enabling ? "确认开启" : "确认" + label}
            </Button>
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

export function RunButton({ sync }: { sync: Sync }) {
  const [confirm, setConfirm] = useState<SyncStatus>();
  const { status, resource, label, sending, manualLocked } = sync;
  if (!status) return null;
  const running = status.running || sending === "sync";
  return (
    <>
      <Button size="sm" variant="secondary" isDisabled={manualLocked || !status.configured} isPending={running} onPress={() => {
        // 首次手动上传含脚本或令牌的数据时, 在两个入口都提示目录的可见范围.
        if (!status.enabled && !status.lastAt && (resource === "tasks" || syncHints[resource])) {
          sync.clearError();
          setConfirm(status);
        } else void sync.submit("sync", status);
      }}>
        {running ? <><Spinner size="sm" color="current" />正在{label}</> :
          <><Icon name={resource === "tasks" ? "upload" : "refresh"} />立即{label}</>}
      </Button>
      {confirm && <Confirm sync={sync} action="sync" snapshot={confirm} close={() => setConfirm(undefined)} />}
    </>
  );
}

export function AutoSwitch({ sync }: { sync: Sync }) {
  const [confirm, setConfirm] = useState<SyncStatus>();
  const { status, resource, label, sending, locked, waiting } = sync;
  if (!status) return null;
  const disabled = locked || waiting || (!status.enabled && (!status.configured || status.cron === "missing"));
  return (
    <>
      <Switch isSelected={status.enabled} isDisabled={disabled} onChange={on => {
        if (on && (resource === "tasks" || resource === "outlets")) {
          sync.clearError();
          setConfirm(status);
        } else void sync.submit(on ? "enable" : "disable", status);
      }}>
        <Switch.Content>
          <Label>自动{label}</Label>
          {sending === "enable" || sending === "disable" ? <Spinner size="sm" aria-label="正在保存" /> :
            <Switch.Control><Switch.Thumb /></Switch.Control>}
        </Switch.Content>
      </Switch>
      {confirm && <Confirm sync={sync} action="enable" snapshot={confirm} close={() => setConfirm(undefined)} />}
    </>
  );
}
