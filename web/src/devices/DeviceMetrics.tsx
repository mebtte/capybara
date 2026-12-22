import type { Device } from "../api/devices";
import { formatBytes, type Bytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { duration } from "../format";
import { deviceBand, deviceConnection } from "./connection";

export function devicePolicies(device: Device) {
  const policies: { label: string; title: string; warning: boolean }[] = [];
  if (device.limitConfigured) {
    const warning = device.online && !device.limitActive;
    const status = device.limitActive === false ? "限速未生效" : "限速待确认";
    policies.push({
      label: warning ? status : "限速",
      title: warning ? status : device.limitActive ? "限速规则已生效" : "已设置限速",
      warning,
    });
  }
  if (device.proxyConfigured) {
    const mode = device.proxyMode === "smart" ? "智能分流" : device.proxyMode === "global" ? "全局代理" : "代理";
    const warning = device.online && !device.proxyRunning;
    const status = device.proxyRunning === false ? "代理未运行" : "代理待确认";
    policies.push({
      label: warning ? status : mode,
      title: "已设置" + mode + (warning ? ", " + status : device.proxyRunning ? ", 代理运行中" : ""),
      warning,
    });
  }
  return policies;
}

// 缺少连接时长时, 用 ≈ 标记连续观测得到的估计值.
export function onlineDuration({ connectedSeconds, observedSeconds }: Device) {
  const seconds = connectedSeconds ?? observedSeconds;
  if (seconds === undefined) return "—";
  const compact = seconds >= 86400
    ? Math.floor(seconds / 86400) + "天" + Math.floor(seconds / 3600) % 24 + "小时"
    : duration(seconds).replaceAll(" ", "").replace("分钟", "分");
  return (connectedSeconds === null ? "≈" : "") + compact;
}

function Signal({ dbm }: { dbm: number }) {
  // 用弧线的深浅区分信号档位, 读屏与桌面端同时提供原始 dBm 值.
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round">
      <path opacity={dbm >= -55 ? 1 : 0.22} d="M2 8a15 15 0 0 1 20 0" />
      <path opacity={dbm >= -67 ? 1 : 0.22} d="M5.5 11.5a10 10 0 0 1 13 0" />
      <path opacity={dbm >= -75 ? 1 : 0.22} d="M9 15a4.5 4.5 0 0 1 6 0" />
      <path d="M12 18.5v.2" />
    </svg>
  );
}

export function DeviceNetwork({ device }: { device: Device }) {
  const { icon, label } = deviceConnection(device);
  const wifi = device.online && device.connection === "wifi";
  const ssid = wifi && device.ssid;
  const signal = wifi ? device.signal : null;
  const reading = signal === null ? "" : signal + " dBm";
  return (
    <>
      <span className="device-link" title={[ssid, label, reading].filter(Boolean).join(" · ")}>
        {signal === null ? <Icon name={icon} /> : <Signal dbm={signal} />}
        {ssid ? <><bdi>{ssid}</bdi><small>{deviceBand(device)}</small></> : label}
      </span>
      {reading && <span className="device-signal">{reading}</span>}
    </>
  );
}

export function rateLabels(rate?: Bytes | null) {
  if (!rate) return { message: rate === null ? "—" : "采样中" };
  return { download: formatBytes(rate.download) + "/s", upload: formatBytes(rate.upload) + "/s" };
}

export function DeviceRates({ labels }: { labels: ReturnType<typeof rateLabels> }) {
  return (
    <span className="device-rates">
      {labels.message ? <span className="text-muted">{labels.message}</span> : <>
        <span title="实时下载"><Icon name="arrow" />{labels.download}</span>
        <span title="实时上传"><Icon name="arrow" />{labels.upload}</span>
      </>}
    </span>
  );
}
