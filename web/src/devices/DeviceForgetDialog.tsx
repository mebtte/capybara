import { Button, Modal, Spinner } from "@heroui/react";
import { useState } from "react";
import { forgetDevice, type Device } from "../api/devices";
import { message, SessionError } from "../api/session";
import { DeviceLabel } from "./DeviceLabel";
import { lastOnline } from "./lastSeen";
import type { DeviceList, SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  list: DeviceList;
  onChange: SessionExpired;
  onClose: () => void;
  onReturn: () => void;
}

export function DeviceForgetDialog({ device, list, onChange, onClose, onReturn }: Props) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<SessionError>();
  // 冲突后刷新列表, 由用户从最新设备行重新发起确认.
  const reload = failure && [0, 412, 422, 424].includes(failure.status);

  async function confirm() {
    if (busy || reload || !device.forgetRevision) return;
    setBusy(true);
    setFailure(undefined);
    try {
      if (!await forgetDevice(device.mac, device.forgetRevision)) return onChange(null);
      onReturn();
    } catch (cause) {
      setFailure(cause instanceof SessionError ? cause : new SessionError(0, "deviceForget"));
      setBusy(false);
    } finally {
      list.refresh();
      list.blocks.retry();
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) onClose(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>忘记设备</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3">
            <div className="wrap-anywhere">
              <p className="font-medium"><DeviceLabel device={device} /></p>
              {device.lastSeen && <p className="text-sm text-muted">
                最后在线 {lastOnline(device.lastSeen, list.routerTime, list.timeZone).absolute}
              </p>}
              {device.fixedIp && <p className="text-sm text-muted">固定 IP {device.fixedIp}</p>}
            </div>
            <p>将清除这台设备的连接记录, {device.alias && "别名, "}设备名, 固定 IP{device.proxyConfigured ? ", 代理设置" : " "}和限速. 设备流量和代理流量统计按原日期保留 90 天.</p>
            {failure && <p role="alert" className="text-danger">{message(failure)}</p>}
          </Modal.Body>
          <Modal.Footer>
            {reload ? <Button onPress={onReturn}>返回列表</Button> : (
              <>
                <Button variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
                <Button variant="danger" isPending={busy} onPress={confirm}>
                  {busy && <Spinner color="current" size="sm" />}{busy ? "正在清理" : "确认忘记"}
                </Button>
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
