import { Button, Label, ListBox, Select, Spinner } from "@heroui/react";
import { useState } from "react";
import type { Device } from "../api/devices";
import type { DeviceProxy } from "../api/proxy";
import { Editor, type DialogProps } from "../proxy/Editor";
import { currentNode, inventory } from "../proxy/model";
import { NodeLabel } from "../proxy/NodeLabel";
import { OutletSelect } from "../proxy/Outlets";
import { TrafficEntry } from "../proxy/traffic/TrafficEntry";
import { useProxy } from "../proxy/useProxy";
import { DeviceLabel } from "./DeviceLabel";
import type { SessionExpired } from "./useDeviceList";

const modes = { direct: "直连", smart: "智能分流", global: "全局代理" };
type Mode = keyof typeof modes;

function DeviceEditor({ device, original, ...props }: DialogProps & { device: Device; original?: DeviceProxy }) {
  const { state, busy } = props.panel;
  const [mode, setMode] = useState<Mode>(original?.mode ?? "direct");
  const [target, setTarget] = useState(original?.target ?? "");
  // 只列本地分组和订阅, 单个节点的变化由对应出口管理.
  const outlets = [...state.groups, ...state.subscriptions];
  const selected = outlets.find(o => o.id === target);
  const unchanged = mode === (original?.mode ?? "direct") && (mode === "direct" || target === original?.target);
  return (
    <Editor {...props} title="设备代理" disabled={unchanged || (mode !== "direct" && !selected)}
      command={{ action: "device", mac: device.mac, revision: original?.revision ?? "", mode, target: mode === "direct" ? "" : target }}>
      <DeviceLabel device={device} />
      <Select fullWidth isDisabled={busy} value={mode} onChange={value => {
        if (value === "direct" || value === "smart" || value === "global") setMode(value);
      }}>
        <Label>代理模式</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover><ListBox>
          {Object.entries(modes).map(([id, name]) => <ListBox.Item key={id} id={id} textValue={name}>{name}</ListBox.Item>)}
        </ListBox></Select.Popover>
      </Select>
      {mode !== "direct" && (
        <>
          {!!outlets.length ? (
            <OutletSelect outlets={outlets} value={selected?.id ?? null} onChange={setTarget} busy={busy} />
          ) : <p className="text-muted">请先在代理菜单中添加订阅或分组.</p>}
          {mode === "smart" && <p className="text-muted">按照分流规则选择直连或代理.</p>}
          {selected && "members" in selected && inventory(state).empty(selected)
            && <p className="text-danger">所选分组为空, 设备将使用直连.</p>}
          {!state.service.running && <p className="text-muted">代理设置在服务启动后生效.</p>}
        </>
      )}
    </Editor>
  );
}

export function DeviceProxyPanel({ device, onChange }: { device: Device; onChange: SessionExpired }) {
  const { panel, error, retry } = useProxy(onChange, 15000);
  const [editing, setEditing] = useState<{ original?: DeviceProxy }>();
  const state = panel?.state;
  const saved = state?.devices.find(row => row.mac.toLowerCase() === device.mac);
  const target = saved && state && [...state.groups, ...state.subscriptions].find(item => item.id === saved.target);
  const empty = target && state && "members" in target && inventory(state).empty(target);
  const node = target && state?.service.running && !empty && currentNode(target, state.subscriptions);
  return (
    <section className="device-proxy wrap-anywhere">
      <div className="limit-row">
        <h3>设备代理</h3>
        {!panel && !error && <Spinner size="sm" />}
        {panel && (
          <>
            <span>{modes[saved?.mode ?? "direct"]}</span>
            {target && <bdi>{target.name}</bdi>}
            <Button size="sm" variant="secondary" className="ml-auto" isDisabled={panel.busy}
              onPress={() => { panel.clearError(); setEditing({ original: saved }); }}>{saved ? "修改代理" : "设置代理"}</Button>
          </>
        )}
      </div>
      {node && <p className="text-muted">当前节点 · <NodeLabel {...node} /></p>}
      <TrafficEntry source={device.mac} onChange={onChange} />
      {empty && <p className="text-danger">分组为空, 当前使用直连.</p>}
      {!state?.service.running && panel && (
        <p className="text-muted">代理服务{state?.service.installed ? "未运行" : "未安装"}. <a className="text-accent underline" href="#proxy">查看代理概览</a></p>
      )}
      {!editing && error && (
        <p className="text-danger">{error} <Button size="sm" variant="secondary" onPress={() => { panel?.clearError(); retry(); }}>重新加载</Button></p>
      )}
      {panel && editing && <DeviceEditor panel={panel} device={device} original={editing.original} close={() => setEditing(undefined)} />}
    </section>
  );
}
