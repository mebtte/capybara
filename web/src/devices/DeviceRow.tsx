import { Button, Chip } from "@heroui/react";
import { deviceName, type Device } from "../api/devices";
import { formatBytes, type Bytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { DeviceNetwork, devicePolicies, DeviceRates, onlineDuration, rateLabels } from "./DeviceMetrics";
import { deviceConnection } from "./connection";
import { lastOnline } from "./lastSeen";
import type { DeviceList } from "./useDeviceList";

interface Props {
  device: Device;
  list: DeviceList;
  rate?: Bytes | null;
  onOpen: () => void;
}

export function DeviceRow({ device, list, rate, onOpen }: Props) {
  const { mac, online, lastSeen, fixedIp } = device;
  const name = deviceName(device, mac.toUpperCase());
  const seen = !online && lastSeen ? lastOnline(lastSeen, list.routerTime, list.timeZone) : undefined;
  const address = online ? device.addresses[0] : device.lastAddresses?.[0];
  const { label } = deviceConnection(device);
  const blocked = list.isBlocked(device);
  const policies = devicePolicies(device);
  const uptime = onlineDuration(device);
  const labels = rateLabels(rate);
  const usage = device[`${list.scope}7d`];
  const traffic = usage === undefined ? "—" : formatBytes(usage);
  const description = [mac.toUpperCase(), label, address ?? fixedIp, device.ssid,
    device.signal !== null && device.signal + " dBm", online && "在线 " + uptime,
    rate && "下载 " + labels.download + " 上传 " + labels.upload,
    "近7天流量 " + traffic, blocked && "已拉黑", ...policies.map(policy => policy.title)]
    .filter(Boolean).join(" ");
  const summary = (
    <Button variant="ghost" fullWidth className="device-line device-summary" onPress={onOpen}
      aria-haspopup="dialog" aria-label={name} aria-describedby={"summary-" + mac}>
      <span className="device-heading">
        <span className="device-identity"><strong dir="auto">{name}</strong></span>
        {blocked && <Chip size="sm" variant="soft" color="danger">已拉黑</Chip>}
      </span>
      <DeviceNetwork device={device} />
      <span className="device-address">
        {address ? (online ? address : "上次 IP " + address) : fixedIp ? "固定 IP " + fixedIp : "—"}
      </span>
      {online && <span className="device-duration"><span>在线 </span>{uptime}</span>}
      <span className="device-usage">
        {online && <DeviceRates labels={labels} />}
        <span className="device-traffic"><span>近7天 </span>{traffic}</span>
      </span>
      {!!policies.length && <span className="device-policies">
        {policies.map(({ label, title, warning }) => (
          <Chip key={label} title={title} size="sm" variant="soft" color={warning ? "warning" : "default"}>{label}</Chip>
        ))}
      </span>}
      {!online && <small className="device-seen">{seen
        ? <time dateTime={seen.iso} title={seen.absolute}>最后在线 {seen.relative}</time>
        : "暂无连接记录"}</small>}
      <Icon name="chevron" />
    </Button>
  );
  return <>{summary}<span hidden id={"summary-" + mac}>{description}</span></>;
}
