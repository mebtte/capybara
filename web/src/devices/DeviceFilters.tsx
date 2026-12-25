import { Button, TextField } from "@heroui/react";
import { Icon } from "../components/Icon";
import { SearchInput } from "../components/SearchInput";
import { SingleChoiceMenu } from "../components/SingleChoiceMenu";
import { useMobileLayout } from "../hooks/useMobileLayout";
import type { filterDevices, Filters } from "./filters";

interface Props {
  value: Filters;
  result: ReturnType<typeof filterDevices>;
  onChange: (next: Filters) => void;
}

export function TrafficSort({ value, onChange, header }: Pick<Props, "value" | "onChange"> & { header?: boolean }) {
  return (
    <Button size="sm" className="device-sort" variant={value.trafficDesc ? "primary" : header ? "ghost" : "secondary"}
      aria-label="近7天流量从高到低" aria-pressed={value.trafficDesc}
      onPress={() => onChange({ ...value, trafficDesc: !value.trafficDesc })}>
      <Icon name="sortDescending" />近7天流量
    </Button>
  );
}

export function DeviceFilters({ value, result, onChange }: Props) {
  const mobile = useMobileLayout();
  return (
    <div className="device-filters">
      <div role="group" aria-label="连接方式" className="device-networks">
        {mobile ? <SingleChoiceMenu label="连接方式" value={result.connection}
          options={result.networks.map(({ key, label, count }) => ({
            value: key, name: label, detail: String(count),
            icon: key === "all" ? undefined : key === "wired" ? "wired" : "wifi",
          }))} onChange={connection => onChange({ ...value, connection })} /> : result.networks.map(({ key, label, count }) => (
          <Button key={key} size="sm" variant={value.connection === key ? "primary" : "secondary"}
            aria-pressed={value.connection === key} onPress={() => onChange({ ...value, connection: key })}>
            <span className="device-network-name">
              {key !== "all" && <Icon name={key === "wired" ? "wired" : "wifi"} />}
              <bdi>{label}</bdi>
            </span>
            <span className="device-count">{count}</span>
          </Button>
        ))}
      </div>
      <TextField aria-label="搜索设备" className="device-search" value={value.search}
        onChange={search => onChange({ ...value, search })}>
        <SearchInput placeholder="搜索设备" title="别名, 设备名, IP, MAC" />
      </TextField>
      <TrafficSort value={value} onChange={onChange} />
    </div>
  );
}
