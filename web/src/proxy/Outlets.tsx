import { Button, Card, Chip, Label, ListBox, Select } from "@heroui/react";
import type { ReactNode } from "react";
import { loadDevices } from "../api/devices";
import { Icon } from "../components/Icon";
import { DeviceLabel } from "../devices/DeviceLabel";
import { useSetting } from "../hooks/useSetting";
import { SyncPanel } from "../webdav/SyncPanel";
import { Editor, type DialogProps } from "./Editor";
import type { Outlet } from "./model";
import type { ProxyPanel } from "./useProxy";

export function outletName(outlet: Outlet) {
  return ("members" in outlet ? "分组" : "订阅") + " · " + outlet.name;
}

interface SelectProps {
  outlets: Outlet[];
  value: string | null;
  onChange: (value: string) => void;
  busy: boolean;
  allowDirect?: boolean;
  label?: string;
}

// 设备通过代理模式选择直连. 更新和 DoH 出口列表单独提供直连, 提交时使用空字符串.
export function OutletSelect({ outlets, value, onChange, busy, allowDirect, label }: SelectProps) {
  return (
    <Select fullWidth isDisabled={busy} value={allowDirect && value === "" ? "direct" : value}
      placeholder="选择分组或订阅" onChange={id => {
        if (typeof id === "string") onChange(id === "direct" ? "" : id);
      }}>
      <Label>{label ?? (allowDirect ? "更新出口" : "代理出口")}</Label>
      <Select.Trigger><Select.Value className="truncate" /><Select.Indicator /></Select.Trigger>
      <Select.Popover className="zone-popover"><ListBox>
        {allowDirect && <ListBox.Item id="direct" textValue="直连">直连</ListBox.Item>}
        {outlets.map(o => {
          const label = outletName(o);
          return <ListBox.Item key={o.id} id={o.id} textValue={label}><bdi className="wrap-anywhere">{label}</bdi></ListBox.Item>;
        })}
      </ListBox></Select.Popover>
    </Select>
  );
}

interface HeaderProps {
  name: "订阅" | "分组";
  panel: ProxyPanel;
  add: () => void;
  children: ReactNode;
}

export function OutletHeader({ name, panel, add, children }: HeaderProps) {
  const { state: { subscriptions, groups }, busy, reload, onChange } = panel;
  const count = name === "订阅" ? subscriptions.length : groups.length;
  // 订阅和分组在同一份文件中同步. 用有序配置版本跟踪两边的编辑和排序, 排除节点测速等运行数据.
  const revision = [...subscriptions, ...groups].map(item => item.revision).join();
  return (
    <Card className="proxy-card">
      <div className="proxy-line justify-between">
        <Card.Title><Icon name={name === "订阅" ? "download" : "lan"} />
          代理{name}<Chip variant="secondary" size="sm">{count}</Chip>
        </Card.Title>
        <Button onPress={add} isDisabled={busy || count >= (name === "订阅" ? 32 : 64)}><Icon name="plus" />添加{name}</Button>
      </div>
      <p className="text-muted">{children}{count > 1 && " 拖动标签可排序, 触屏请先长按."}</p>
      <SyncPanel resource="outlets" revision={revision} busy={busy} reload={reload} onChange={onChange} />
    </Card>
  );
}

export function DeleteOutlet({ original, ...props }: DialogProps & { original: Outlet }) {
  const { groups, devices, rules, programUpdateTarget } = props.panel.state;
  const updatesRules = rules.updateTarget === original.id;
  const updatesProgram = programUpdateTarget === original.id;
  const subscription = "nodes" in original;
  const affected = devices.filter(d => d.target === original.id);
  // 只在有设备引用该出口时补充显示名. 列表加载期间和读取失败时仍可按 MAC 定位.
  const { saved } = useSetting(loadDevices, props.panel.onChange, affected.length ? 0 : null);
  const byMAC = new Map(saved?.devices.map(d => [d.mac, d]));
  const refs = subscription ? groups.filter(group => group.members.some(m => m.subscription === original.id)) : [];
  return (
    <Editor {...props} action="删除" danger disabled={updatesRules || updatesProgram || !!(affected.length || refs.length)}
      title={subscription ? "删除订阅" : "删除分组"}
      command={{ action: "delete", id: original.id, revision: original.revision }}>
      <p>确认删除 <strong>{original.name}</strong>?</p>
      {subscription && <p className="text-muted">历史代理流量按原统计日期保留 90 天, 订阅将标记为已删除.</p>}
      {updatesRules && <p className="text-danger">规则库正在使用此出口, 请先在分流规则中更换更新出口.</p>}
      {updatesProgram && <p className="text-danger">卡皮巴拉版本更新正在使用此出口, 请先在设置中更换更新出口.</p>}
      {!!affected.length && <div>使用此出口的设备有 {affected.length} 台, 请先在设备管理中更换出口.
        <ul className="mt-2 space-y-1">{affected.map(({ mac }) => {
          const device = byMAC.get(mac.toLowerCase());
          return <li key={mac}>{device ? <DeviceLabel device={device} /> : mac.toUpperCase()}</li>;
        })}</ul>
      </div>}
      {!!refs.length && <p className="text-danger">请先在以下分组移除此订阅及其节点.{" "}
        {refs.map(g => g.name).join(", ")}</p>}
    </Editor>
  );
}
