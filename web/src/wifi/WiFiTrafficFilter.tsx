import { Button, ButtonGroup } from "@heroui/react";
import { wiFiTrafficScopes, type WiFiTrafficScope } from "../api/wifi";
import { Icon } from "../components/Icon";
import { SingleChoiceMenu } from "../components/SingleChoiceMenu";
import { useMobileLayout } from "../hooks/useMobileLayout";

const options = {
  traffic: { label: "总流量", icon: "sum" },
  trafficInternet: { label: "公网", icon: "globe" },
  trafficLAN: { label: "局域网", icon: "lan" },
} as const;

export interface TrafficFilter {
  scope: WiFiTrafficScope;
  onSelect: (scope: WiFiTrafficScope) => void;
}

export function usageLabel(scope: WiFiTrafficScope) {
  return "近7天" + options[scope].label + (scope === "traffic" ? "" : "流量");
}

export function usageNote(scope: WiFiTrafficScope, dual: boolean) {
  if (scope === "traffic") {
    const base = dual ? "双频合并统计, 包含局域网传输." : "包含公网和局域网传输.";
    return base + " 分类启用前的用量保留在总流量中.";
  }
  const detail = scope === "trafficInternet" ? "按通信对端地址统计公网流量." : "局域网包含路由器, 本地 IPv4 和 IPv6 设备及组播流量.";
  return detail + " 分类从启用时起算, 硬件分载可能影响计数.";
}

export function WiFiTrafficFilter({ scope, onSelect }: TrafficFilter) {
  const mobile = useMobileLayout();
  if (mobile) return (
    <SingleChoiceMenu label="WiFi 流量类型" options={wiFiTrafficScopes.map(value => ({
      value, name: options[value].label, icon: options[value].icon,
    }))} value={scope} onChange={onSelect} />
  );
  return (
    <ButtonGroup size="sm" aria-label="WiFi 流量类型" className="wifi-traffic-filter">
      {wiFiTrafficScopes.map(key => (
        <Button key={key} variant={scope === key ? "primary" : "secondary"}
          aria-pressed={scope === key} onPress={() => onSelect(key)}>
          <Icon name={options[key].icon} />{options[key].label}
        </Button>
      ))}
    </ButtonGroup>
  );
}
