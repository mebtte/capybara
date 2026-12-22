import { Button, Input, Label, ListBox, Select, TextField } from "@heroui/react";
import { useMemo, useState } from "react";
import type { Group } from "../api/proxy";
import { Editor, type DialogProps } from "./Editor";
import { Members } from "./Members";
import { NodeList } from "./NodeList";
import { groupList } from "./nodeRows";
import { DeleteOutlet, OutletHeader } from "./Outlets";
import { OutletTabs } from "./OutletTabs";
import { useOutletOrder } from "./useOutletOrder";
import type { ProxyPanel } from "./useProxy";

type Dialog = { edit?: Group } | { remove: Group };
const labels = { "url-test": "自动选择", fallback: "故障转移" };

function GroupEditor({ original, ...props }: DialogProps & { original?: Group }) {
  const [name, setName] = useState(original?.name ?? "");
  const [strategy, setStrategy] = useState<Group["strategy"]>(original?.strategy ?? "url-test");
  const [members, setMembers] = useState(original?.members ?? []);
  const { busy, state } = props.panel;
  const unchanged = name.trim() === original?.name && strategy === original.strategy
    && JSON.stringify(members) === JSON.stringify(original.members);
  return (
    <Editor {...props} title={original ? "编辑分组" : "添加分组"} wide disabled={unchanged || !name.trim()}
      command={{ action: "group", id: original?.id, revision: original?.revision ?? "", name: name.trim(), strategy, members }}>
      <TextField fullWidth autoFocus value={name} onChange={setName} isReadOnly={busy}>
        <Label>分组名称</Label><Input autoComplete="off" placeholder="例如, 香港" />
      </TextField>
      <Select fullWidth isDisabled={busy} value={strategy} onChange={value => {
        if (value === "url-test" || value === "fallback") setStrategy(value);
      }}>
        <Label>选择策略</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover><ListBox>
          {Object.entries(labels).map(([id, label]) => <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>)}
        </ListBox></Select.Popover>
      </Select>
      <p className="text-muted">{strategy === "fallback"
        ? "按顺序使用第一个可用节点. 优先节点恢复后, 新连接会自动切回."
        : "定期检测, 优先使用延迟较低的可用节点."}</p>
      <Members members={members} state={state} onChange={setMembers} ordered={strategy === "fallback"} busy={busy} />
    </Editor>
  );
}

export function Groups({ panel }: { panel: ProxyPanel }) {
  const { state, busy } = panel;
  const [dialog, setDialog] = useState<Dialog>();
  const { outlets: groups, order } = useOutletOrder(panel, state.groups, "group-order");
  const list = useMemo(() => groupList({ ...state, groups }), [state, groups]);
  function open(next: Dialog) { panel.clearError(); setDialog(next); }
  const close = () => setDialog(undefined);
  return (
    <>
      <OutletHeader name="分组" count={state.groups.length} busy={busy} add={() => open({})}>
        可添加整个<a href="#proxy-subscriptions">订阅</a>或单个节点. 分组为空时, 关联设备自动直连.
      </OutletHeader>
      <OutletTabs name="分组" outlets={groups} counts={list.counts} order={order}>{group => {
        const rows = list.rows(group);
        const pending = rows.filter(row => row.status === "pending").length;
        const sources = group?.members.filter(m => m.all).map(m => {
          const name = list.byID.get(m.subscription)?.name;
          return list.unknown.has(m.subscription) ? name + " (待核对)" : name;
        });
        return (
          <NodeList rows={rows} badge={group && labels[group.strategy]} actions={group && (
            <div className="proxy-line">
              <span className="text-sm font-medium whitespace-nowrap text-muted">
                {state.devices.filter(d => d.target === group.id).length} 台设备
              </span>
              <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open({ edit: group })}>编辑</Button>
              <Button size="sm" variant="ghost" className="text-danger" isDisabled={busy} onPress={() => open({ remove: group })}>删除</Button>
            </div>
          )}>
            {!!sources?.length && <p className="text-muted">自动同步订阅 · <bdi>{sources.join(", ")}</bdi></p>}
            {group && list.empty(group) && <p className="text-danger">分组为空, 当前使用直连.</p>}
            {!!pending && <p className="text-muted">{state.service.running
              ? pending + " 个节点暂时无法核对, 分组为空时会使用直连." : "代理服务未运行, 启动后可核对成员状态."}</p>}
          </NodeList>
        );
      }}</OutletTabs>
      {dialog && ("remove" in dialog
        ? <DeleteOutlet original={dialog.remove} panel={panel} close={close} />
        : <GroupEditor original={dialog.edit} panel={panel} close={close} />)}
    </>
  );
}
