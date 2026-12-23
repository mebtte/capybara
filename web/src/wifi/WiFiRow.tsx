import { Button, Chip } from "@heroui/react";
import type { ReactNode } from "react";
import { formatMbps } from "../api/limits";
import type { WiFiNetwork, WiFiRadio } from "../api/wifi";
import { Icon } from "../components/Icon";
import { permissions } from "./access";
import { encryptionName } from "./labels";
import { networkRuntime, runtimeLabels } from "./runtime";

const colors = {
  running: "success", starting: "accent", dfs: "warning", failed: "danger", disabled: "default", unknown: "default",
} as const;

interface Props {
  network: WiFiNetwork;
  radios: WiFiRadio[];
  traffic: ReactNode;
  onCheck: () => void;
  onEdit: () => void;
}

function AccessSummary({ network }: { network: WiFiNetwork }) {
  if (!network.canToggle) return <span className="text-sm text-muted">由系统管理</span>;
  const visible = network.gateway ? permissions : permissions.filter(p => p.key === "internet");
  return (
    <div className="wifi-permissions">
      {visible.map(({ key, label }) => (
        <Chip key={key} size="sm" variant="soft" color={network[key] ? "success" : "default"}
          className={network[key] ? undefined : "text-muted"}>
          <Icon name={network[key] ? "check" : "close"} />
          {label}<span className="sr-only"> {network[key] ? "已开启" : "已关闭"}</span>
        </Chip>
      ))}
      {!network.gateway && network.adminInherited && (
        <Chip size="sm" variant="soft">管理页沿用系统规则</Chip>
      )}
    </div>
  );
}

export function WiFiRow({ network, radios, traffic, onEdit, onCheck }: Props) {
  const { bands, partial, details } = networkRuntime(network, radios);
  return (
    <article className="wifi-row wifi-network">
      <div className="wifi-heading">
        <div className="wifi-identity">
          <strong className="wifi-name"><bdi>{network.ssid}</bdi></strong>
          <Chip size="sm" variant="soft" color={network.disabled ? "default" : "success"}>
            {network.disabled ? "已停用" : "已启用"}
          </Chip>
        </div>
        <span className="wifi-subnet">{network.gateway
          ? network.gateway.replace(/\.\d+$/, ".0/24") : network.canToggle ? "共享网段" : "自定义网络"}</span>
      </div>
      {/* 顶部显示保存的启用状态, 每个频段单独展示运行结果. */}
      <div className="wifi-radio">
        {bands.map(band => (
          <div key={band.id} className="wifi-band">
            <span>{band.name}</span>
            <Chip size="sm" variant="soft" color={colors[band.state]}>{runtimeLabels[band.state]}</Chip>
          </div>
        ))}
      </div>
      <span className="wifi-clients" title={network.connected == null ? "暂时无法读取连接设备数" : "连接设备"}>
        <Icon name="devices" />{network.connected == null ? "—" : network.connected + " 台"}
      </span>
      {traffic}
      <div className="wifi-policy">
        <span className="wifi-encryption">{encryptionName(network.encryption)}</span>
        <AccessSummary network={network} />
      </div>
      {network.limit && (
        <div className="col-span-full flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted tabular-nums">
          {network.limit.download > 0 && <span>下载限速 {formatMbps(network.limit.download)} Mbps</span>}
          {network.limit.upload > 0 && <span>上传限速 {formatMbps(network.limit.upload)} Mbps</span>}
        </div>
      )}
      {(partial || details.length > 0) && (
        <div className="wifi-runtime-detail">
          {partial && <Chip size="sm" color="warning" variant="soft">部分异常</Chip>}
          {details.map(detail => <span key={detail}>{detail}</span>)}
        </div>
      )}
      <div className="wifi-actions">
        <Button size="sm" variant="secondary" className="wifi-edit" aria-label={network.ssid + " 编辑 WiFi"} onPress={onEdit}>
          <Icon name="edit" />编辑
        </Button>
        <Button size="sm" variant="secondary" className="wifi-health" aria-label={network.ssid + " 健康检查"} onPress={onCheck}>
          <Icon name="activity" />健康检查
        </Button>
      </div>
    </article>
  );
}
