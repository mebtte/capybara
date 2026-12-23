import { Label, Switch } from "@heroui/react";
import type { WiFiNetwork } from "../api/wifi";
import { permissions } from "./access";
import type { WiFiDraft } from "./actions";
import { WiFiLimitFields } from "./WiFiLimitFields";

interface Props {
  draft: WiFiDraft;
  network?: WiFiNetwork;
  busy: boolean;
  change: (patch: Partial<WiFiDraft>) => void;
}

export function AccessChange({ draft, network, busy, change }: Props) {
  const shared = network?.canToggle && !network.gateway;
  const canEdit = !network || (network.canToggle && (network.gateway || draft.isolate));
  function toggle(key: "enabled" | "isolate" | "internet" | "lan" | "admin", title: string) {
    return (
      <Switch key={key} isSelected={!!draft[key]} isDisabled={busy} onChange={value => change({ [key]: value })}>
        <Switch.Content>
          <Label>{title}</Label>
          <Switch.Control><Switch.Thumb /></Switch.Control>
        </Switch.Content>
      </Switch>
    );
  }

  return (
    <div className="wifi-switches">
      {toggle("enabled", "启用 WiFi")}
      {(network?.encryption ?? draft.encryption) === "none" && !draft.password && draft.enabled && (
        <p className="text-sm text-danger">开放网络允许附近的设备直接连接.</p>
      )}
      {shared && toggle("isolate", "启用独立网段")}
      {shared && <p className="text-sm text-muted">
        {draft.isolate ? "迁移后设备需重新获取 IP 地址." : (
          <>
            {network.adminInherited ? "管理页访问沿用 OpenWrt 防火墙规则. " : "当前使用共享网段. "}
            启用独立网段后可单独设置访问权限和限速.
          </>
        )}
      </p>}
      {network && !network.canToggle && <p className="text-sm text-muted">此 WiFi 的访问权限和限速由系统管理.</p>}
      {canEdit && permissions.map(({ key, title }) => toggle(key, title))}
      {shared && network.adminInherited && draft.isolate && !draft.admin && (
        <p className="text-sm text-muted">如需继续通过此 WiFi 管理路由器, 请开启 "允许访问管理页".</p>
      )}
      {canEdit && draft.admin && (
        <p className="text-sm text-muted">请仅对可信网络开启.</p>
      )}
      {canEdit && draft.lan && !network?.lan && (
        <p className="text-sm text-muted">此 WiFi 和有线 LAN 中的设备将可以互相访问.</p>
      )}
      {canEdit && <WiFiLimitFields draft={draft} busy={busy} change={change} />}
    </div>
  );
}
