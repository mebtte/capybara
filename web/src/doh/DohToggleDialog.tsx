import { Button, Modal } from "@heroui/react";
import { ServiceSetupButton } from "../components/ServiceSetup";

interface Props {
  enabled: boolean;
  edited: boolean;
  busy: boolean;
  error: string;
  confirm: () => void;
  close: () => void;
}

export function DohToggleDialog({ enabled, edited, busy, error, confirm, close }: Props) {
  // 查询进度时断线仍可关闭弹窗, 页面继续跟踪已提交的任务.
  const locked = busy && !error;
  return (
    <Modal.Backdrop isOpen isDismissable={!locked} isKeyboardDismissDisabled={locked}
      onOpenChange={open => { if (!open && !locked) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>{enabled ? "启用 DoH" : "停用 DoH"}</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3">
            <p>{enabled
              ? "路由器将通过 HTTPS 向所选服务商查询域名."
              : "路由器将恢复启用前的系统 DNS, 域名查询可能以明文传输."}</p>
            {edited && <p className="text-muted">确认后将同时保存本次修改的 DoH 设置.</p>}
            {busy && <p role="status">{enabled ? "正在验证加密 DNS 解析." : "正在恢复系统 DNS."}</p>}
            {error && <p role="alert" className="text-danger">{error}</p>}
          </Modal.Body>
          <Modal.Footer>
            <Button variant="secondary" isDisabled={locked} onPress={close}>{busy && error ? "关闭" : "取消"}</Button>
            <ServiceSetupButton action={enabled ? "确认启用" : "确认停用"} busy={busy} onPress={confirm} />
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
