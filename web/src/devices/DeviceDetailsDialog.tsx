import { Button, Chip, Modal } from "@heroui/react";
import { deviceName, type Device } from "../api/devices";
import { Icon } from "../components/Icon";
import { duration } from "../format";
import { deviceConnection } from "./connection";
import { DeviceLimitsPanel } from "./DeviceLimitsPanel";
import { DeviceProxyPanel } from "./DeviceProxyPanel";
import { DeviceTrafficPanel } from "./DeviceTrafficPanel";
import { lastOnline } from "./lastSeen";
import type { DeviceList, SessionExpired } from "./useDeviceList";

export type DeviceAction = "alias" | "hostname" | "ip" | "forget";

interface Props {
  device: Device;
  list: DeviceList;
  edit: (field: DeviceAction) => void;
  onChange: SessionExpired;
  onClose: () => void;
}

function DeviceFacts({ device, list }: Pick<Props, "device" | "list">) {
  const { alias, hostname, online, lastSeen, ssid, signal, connectedSeconds, fixedIp } = device;
  const seen = !online && lastSeen ? lastOnline(lastSeen, list.routerTime, list.timeZone) : undefined;
  const addresses = online ? device.addresses : device.lastAddresses ?? [];
  return (
    <>
      <div className="mb-4">
        <h3 className="text-lg font-semibold"><bdi>{deviceName(device)}</bdi></h3>
        <p className="text-muted">MAC {device.mac.toUpperCase()}</p>
      </div>
      <dl className="device-facts">
        {alias && hostname && <div className="col-span-full"><dt>设备名</dt><dd><bdi>{hostname}</bdi></dd></div>}
        {!online && <div className="col-span-full"><dt>最后在线</dt><dd>{seen
          ? <time dateTime={seen.iso}>{seen.absolute}</time> : "暂无连接记录"}</dd></div>}
        <div><dt>{online ? "连接方式" : "上次连接"}</dt><dd>{deviceConnection(device).label}</dd></div>
        {ssid && <div><dt>{online ? "WiFi 名称" : "上次 WiFi"}</dt><dd><bdi>{ssid}</bdi></dd></div>}
        <div><dt>{online ? "网络接口" : "上次接口"}</dt><dd>{device.interface || "—"}</dd></div>
        {signal !== null && <div><dt>信号强度</dt><dd>{signal} dBm</dd></div>}
        {connectedSeconds !== null && <div><dt>连接时长</dt><dd>{duration(connectedSeconds)}</dd></div>}
        {device.observedSeconds !== undefined && <div><dt>连续观测时长</dt><dd>{duration(device.observedSeconds)}</dd></div>}
        {fixedIp && <div><dt>固定 IP</dt><dd>{fixedIp}</dd></div>}
        <div className="col-span-full">
          <dt>{online ? "IP 地址" : "上次 IP 地址"}</dt>
          <dd className="flex flex-wrap gap-x-4">{addresses.length
            ? addresses.map(ip => <span key={ip}>{ip}</span>) : "—"}</dd>
        </div>
      </dl>
    </>
  );
}

export function DeviceDetailsDialog({ device, list, edit, onChange, onClose }: Props) {
  const blocked = list.isBlocked(device);
  const canForget = !device.online && !blocked && !!device.forgetRevision;
  return (
    <Modal.Backdrop isOpen onOpenChange={open => { if (!open) onClose(); }}>
      <Modal.Container placement="center" size="lg" scroll="inside">
        <Modal.Dialog className="device-dialog">
          <Modal.Header className="flex-row items-center gap-2">
            <Modal.Heading>设备详情</Modal.Heading>
            <Chip size="sm" variant="soft" color={device.online ? "success" : "default"}>{device.online ? "在线" : "离线"}</Chip>
            {blocked && <Chip size="sm" variant="soft" color="danger">已拉黑</Chip>}
            <Button isIconOnly variant="ghost" className="ml-auto" aria-label="关闭" onPress={onClose}><Icon name="close" /></Button>
          </Modal.Header>
          <Modal.Body className="text-foreground">
            <div className="device-details">
              <DeviceFacts device={device} list={list} />
              <div className="device-actions" role="group" aria-label="设备操作">
                <Button size="sm" variant="secondary" onPress={() => edit("alias")}>{device.alias ? "修改设备别名" : "设置设备别名"}</Button>
                <Button size="sm" variant="secondary" onPress={() => edit("hostname")}>修改设备名</Button>
                <Button size="sm" variant="secondary" onPress={() => edit("ip")}>{device.fixedIp ? "编辑固定 IP" : "设置固定 IP"}</Button>
                <Button size="sm" variant={blocked ? "secondary" : "danger-soft"} onPress={() => list.showBlocks(blocked ? "list" : device)}>
                  {blocked ? "查看黑名单" : "拉黑"}
                </Button>
                {canForget && <Button size="sm" variant="danger-soft" onPress={() => edit("forget")}>忘记设备</Button>}
              </div>
              <DeviceLimitsPanel device={device} onChange={onChange} />
              <DeviceProxyPanel device={device} onChange={onChange} />
              <DeviceTrafficPanel device={device} onChange={onChange} list={list} />
            </div>
          </Modal.Body>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
