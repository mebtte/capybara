import { Button, Modal, Spinner } from "@heroui/react";
import { useCallback, useRef, useState } from "react";
import type { Device } from "../api/devices";
import { message, SessionError } from "../api/session";
import { useSetting } from "../hooks/useSetting";
import { loadResetRevision, resetTraffic } from "../api/traffic";
import { DeviceLabel } from "./DeviceLabel";
import type { SessionExpired } from "./useDeviceList";

interface Props {
  device: Device;
  onClose: () => void;
  onRefresh: () => void;
  onMismatch: (error: SessionError) => void;
  onChange: SessionExpired;
}

export function TrafficResetDialog({ device, onClose, onRefresh, onMismatch, onChange }: Props) {
  const read = useCallback((signal: AbortSignal) => loadResetRevision(device.mac, signal), [device.mac]);
  const { saved: revision, error: loadError, retry } = useSetting(read, onChange);
  const sending = useRef(false);
  const [phase, setPhase] = useState<"confirm" | "saving" | "pending" | "unknown">("confirm");
  const [error, setError] = useState("");
  const busy = phase === "saving";
  const finished = phase === "pending" || phase === "unknown";

  async function confirm() {
    if (!revision || sending.current || finished) return;
    sending.current = true;
    setPhase("saving");
    setError("");
    try {
      const result = await resetTraffic(device.mac, revision);
      if (result === null) return onChange(null);
      if (result === "pending") return setPhase("pending");
      onRefresh();
    } catch (cause) {
      // 网络中断时服务端可能已经写入, 先重新查询结果再决定是否重新发起.
      const failure = cause instanceof SessionError ? cause : new SessionError(0, "trafficReset");
      // 交给设备详情修复服务, 再次重置由用户确认.
      if (failure.status === 412 && failure.action !== "resetChanged") return onMismatch(failure);
      setPhase(failure.status === 0 || failure.action === "resetChanged" ? "unknown" : "confirm");
      setError(message(failure));
      sending.current = false;
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!busy} isKeyboardDismissDisabled={busy}
      onOpenChange={open => { if (!open && !busy) (finished ? onRefresh : onClose)(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Modal.Header><Modal.Heading>重置流量统计</Modal.Heading></Modal.Header>
          <Modal.Body className="flex flex-col gap-3">
            <p className="font-medium"><DeviceLabel device={device} /></p>
            {phase === "pending" && <p>已收到重置请求. 当天数据损坏, 将在下一次有效采样保存成功后重新计数.</p>}
            {!finished && (
              <>
                <p>此 MAC 地址的总流量, 公网和局域网流量将一起重新起算. 重置后无法撤销.</p>
                <p className="text-sm text-muted">代理流量, 其他设备的统计和 OpenWrt 原始归档(含损坏记录)均保留.</p>
              </>
            )}
            {(loadError || error) && <p role="alert" className="text-danger">{loadError || error}</p>}
          </Modal.Body>
          <Modal.Footer>
            {finished ? <Button onPress={onRefresh}>{phase === "pending" ? "完成" : "重新加载"}</Button> : (
              <>
                <Button variant="secondary" isDisabled={busy} onPress={onClose}>取消</Button>
                {loadError ? <Button onPress={retry}>重新加载</Button> : (
                  <Button variant="danger" isDisabled={!revision} isPending={busy} onPress={confirm}>
                    {busy && <Spinner size="sm" color="current" />}{busy ? "正在重置" : "确认重置"}
                  </Button>
                )}
              </>
            )}
          </Modal.Footer>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
