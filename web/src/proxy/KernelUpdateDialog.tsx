import { Button, Modal, Spinner } from "@heroui/react";
import { type ReactNode, useState } from "react";
import { Icon } from "../components/Icon";
import { capacity } from "../format";
import type { DialogProps } from "./Editor";
import { isKernelUpdate, KernelDownload, KernelProgress, updateImpact } from "./KernelProgress";

type Props = DialogProps & { alert: ReactNode };

export function KernelUpdateDialog({ panel, close, alert }: Props) {
  const { service, task } = panel.state;
  const running = isKernelUpdate(task) && task.state === "running";
  return (
    <Modal.Backdrop isOpen onOpenChange={open => { if (!open) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>更新 Mihomo 内核</Modal.Heading></Modal.Header>
          {running ? (
            <>
              <Modal.Body className="proxy-page flex flex-col gap-4">
                {alert}
                {task.action === "check-update" ? (
                  <div role="status" className="proxy-line"><Spinner size="sm" />正在检查 Mihomo 更新</div>
                ) : (
                  <>
                    <p>目标版本 {service.recommended}</p>
                    <KernelProgress task={task} service={service} />
                  </>
                )}
              </Modal.Body>
              <Modal.Footer><Button variant="secondary" onPress={close}>关闭</Button></Modal.Footer>
            </>
          ) : (
            <UpdateReview panel={panel} close={close} alert={alert} />
          )}
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}

function UpdateReview({ panel, close, alert }: Props) {
  const { state: { service, task }, busy, save } = panel;
  // 轮询期间保留用户核对的版本、大小和提交凭据. 重新检查或版本冲突后重新载入.
  const [original] = useState(service);
  const { version, recommended, size, packageRevision, revision } = original;
  const available = original.installed && version !== recommended;
  const failed = isKernelUpdate(task) && task.state === "failed";
  const updated = task.action === "update" && task.state === "success";
  return (
    <>
      <Modal.Body className="proxy-page flex flex-col gap-4">
        {alert}
        <div className="proxy-line justify-between">
          <span>{original.installed ? `当前版本 ${version}` : "Mihomo 内核已卸载"}</span>
          {original.installed && (
            <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => save({ action: "check-update", revision })}>
              <Icon name="refresh" />重新检查
            </Button>
          )}
        </div>
        {failed && <p role="alert" className="rounded-xl bg-danger-soft p-3 text-danger">{task.reason || "操作失败, 请重试"}</p>}
        {available ? (
          <>
            <div className="proxy-line">
              <strong className="text-foreground">可更新至 {recommended}{size > 0 && " · " + capacity(size)}</strong>
              <a href={`https://github.com/MetaCubeX/mihomo/releases/tag/${recommended}`} target="_blank" rel="noreferrer">发布说明</a>
            </div>
            <p>{updateImpact(original)}</p>
          </>
        ) : !failed && (updated || original.latest) && (
          <p className="proxy-line text-success" role="status">
            <Icon name="check" />{updated ? "更新成功" : original.latest === version ? "已是最新版本" : `最新稳定版 ${original.latest}`}
          </p>
        )}
        {original.installed && <KernelDownload service={original} />}
      </Modal.Body>
      <Modal.Footer>
        <Button variant="secondary" onPress={close}>关闭</Button>
        {available && (
          <Button isDisabled={busy} onPress={() => save({ action: "update", revision: packageRevision ?? revision })}>
            {failed && task.action === "update" ? "重试更新" : "确认更新"}
          </Button>
        )}
      </Modal.Footer>
    </>
  );
}
