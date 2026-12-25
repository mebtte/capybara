import { Button, ButtonGroup } from "@heroui/react";
import { deviceScopes } from "../api/devices";
import { Icon } from "../components/Icon";
import { SingleChoiceMenu } from "../components/SingleChoiceMenu";
import { useMobileLayout } from "../hooks/useMobileLayout";
import type { DeviceList } from "./useDeviceList";

const options = {
  traffic: { icon: "sum", name: "总流量" },
  trafficInternet: { icon: "globe", name: "公网" },
  trafficLAN: { icon: "lan", name: "局域网" },
} as const;

export function DeviceTrafficFilter({ scope, setScope }: Pick<DeviceList, "scope" | "setScope">) {
  const mobile = useMobileLayout();
  if (mobile) return (
    <SingleChoiceMenu label="设备流量类型" options={deviceScopes.map(value => ({ value, ...options[value] }))}
      value={scope} onChange={setScope} />
  );
  return (
    <ButtonGroup size="sm" aria-label="设备流量类型" className="device-scopes">
      {deviceScopes.map(key => (
        <Button key={key} variant={scope === key ? "primary" : "secondary"}
          aria-pressed={scope === key} onPress={() => setScope(key)}>
          <Icon name={options[key].icon} />{options[key].name}
        </Button>
      ))}
    </ButtonGroup>
  );
}
