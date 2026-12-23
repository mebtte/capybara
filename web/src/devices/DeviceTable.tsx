import { Spinner } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import type { Bytes } from "../api/traffic";
import { Icon } from "../components/Icon";
import { DeviceFilters, TrafficSort } from "./DeviceFilters";
import { DeviceRow } from "./DeviceRow";
import { DeviceTrafficFilter } from "./DeviceTrafficFilter";
import { allDevices, filterDevices } from "./filters";
import type { DeviceList } from "./useDeviceList";

interface Props {
  list: DeviceList;
  rows?: Device[];
  offline?: boolean;
  rates?: Map<string, Bytes> | null;
  onOpen: (mac: string) => void;
}

export function DeviceTable({ list, rows, offline, rates, onOpen }: Props) {
  const [filters, setFilters] = useState(allDevices);
  const result = rows && filterDevices(rows, filters, list.scope);
  if (result && result.connection !== filters.connection) {
    setFilters({ ...filters, connection: result.connection });
  }
  return (
    <>
      {!rows && !list.error && <Spinner className="mx-auto my-10" />}
      {list.error && <p className="text-danger">{list.error}</p>}
      {result && <DeviceFilters value={filters} result={result} onChange={setFilters} />}
      {result && !!rows?.length && <DeviceTrafficFilter scope={list.scope} setScope={list.setScope} />}
      {result && (result.visible.length ? (
        <div className={offline ? "device-rows" : "device-rows online-rows"}>
          <div className="device-columns device-line">
            <span>设备</span><span>连接方式</span>
            {offline ? <span>上次 IP 地址</span> : <><span>在线时长</span><span>实时速率</span></>}
            <span className="justify-self-end" title={filters.trafficDesc ? "恢复默认排序" : "近7天流量从高到低"}>
              <TrafficSort value={filters} onChange={setFilters} header />
            </span>
          </div>
          {result.visible.map(row => (
            <DeviceRow key={row.mac} device={row} list={list} rate={rates === null ? null : rates?.get(row.mac)}
              onOpen={() => onOpen(row.mac)} />
          ))}
        </div>
      ) : (
        <div className="device-empty">
          <Icon name="devices" />{rows?.length ? "没有匹配的设备" : offline ? "暂无离线设备" : "暂无在线设备"}
        </div>
      ))}
    </>
  );
}
