import { Button, InputGroup, TextField } from "@heroui/react";
import { Icon } from "../components/Icon";
import type { filterDevices, Filters } from "./filters";

interface Props {
  value: Filters;
  result: ReturnType<typeof filterDevices>;
  onChange: (next: Filters) => void;
}

export function TrafficSort({ value, onChange, header }: Pick<Props, "value" | "onChange"> & { header?: boolean }) {
  return (
    <Button size="sm" className="device-sort" variant={value.trafficDesc ? "primary" : header ? "ghost" : "secondary"}
      aria-label="近3天流量从高到低" aria-pressed={value.trafficDesc}
      onPress={() => onChange({ ...value, trafficDesc: !value.trafficDesc })}>
      <Icon name="sortDescending" />近3天流量
    </Button>
  );
}

export function DeviceFilters({ value, result, onChange }: Props) {
  return (
    <div className="device-filters">
      <div role="group" aria-label="连接方式" className="device-networks">
        {result.networks.map(({ key, label, count }) => (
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
        <InputGroup fullWidth>
          <InputGroup.Prefix><Icon name="search" /></InputGroup.Prefix>
          <InputGroup.Input type="search" placeholder="搜索设备" title="别名, 设备名, IP, MAC" autoComplete="off" />
        </InputGroup>
      </TextField>
      <TrafficSort value={value} onChange={onChange} />
    </div>
  );
}
