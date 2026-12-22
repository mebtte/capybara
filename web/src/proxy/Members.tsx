import { Button, Checkbox, InputGroup, Label, TextField } from "@heroui/react";
import { useState } from "react";
import type { Member, ProxyState } from "../api/proxy";
import { Icon } from "../components/Icon";
import { inventory, memberKey, nodeStatus } from "./model";
import { NodeLabel } from "./NodeLabel";

interface Props {
  state: ProxyState;
  members: Member[];
  onChange: (next: Member[]) => void;
  ordered: boolean;
  busy: boolean;
}

export function Members({ state, members, onChange, ordered, busy }: Props) {
  const [query, setQuery] = useState("");
  const [drag, setDrag] = useState<number>();
  const selected = new Set(members.map(memberKey));
  const { nodes, names, unknown, missing } = inventory(state);
  const existing = members.filter(member => !missing(member));
  const search = query.trim().toLowerCase();
  const results = state.subscriptions.flatMap(sub => sub.nodes
    .filter(node => (sub.name + " " + node.name).toLowerCase().includes(search))
    .map(node => ({ sub, node, member: { subscription: sub.id, node: node.name } })));

  function move(from: number, to: number) {
    if (from === to || busy) return;
    const next = members.slice();
    next.splice(to, 0, ...next.splice(from, 1));
    onChange(next);
  }

  return (
    <>
      <div className="proxy-line justify-between">
        <span className="font-semibold">已选节点 · {members.length} / 256</span>
        {existing.length < members.length && (
          <Button type="button" size="sm" variant="ghost" isDisabled={busy} onPress={() => onChange(existing)}>清理已移除节点</Button>
        )}
      </div>
      {!!members.length && (
        <ol className="proxy-nodes">
          {members.map((member, i) => {
            const key = memberKey(member);
            const name = names.get(member.subscription) + " · " + member.node;
            return (
              <li key={key} className="proxy-node" draggable={ordered && !busy}
                onDragStart={() => setDrag(i)} onDragEnd={() => setDrag(undefined)}
                onDragOver={event => { if (drag !== undefined) event.preventDefault(); }}
                onDrop={event => { event.preventDefault(); if (drag !== undefined) move(drag, i); }}>
                <span><NodeLabel name={member.node} source={names.get(member.subscription)} />
                  {unknown.has(member.subscription) && <span className="text-muted"> (待核对)</span>}
                  {missing(member) && <span className="text-danger"> (已从订阅移除)</span>}
                </span>
                <div className="flex shrink-0">
                  {ordered && ([-1, 1] as const).map(delta => (
                    <Button key={delta} type="button" isIconOnly size="sm" variant="ghost"
                      aria-label={(delta < 0 ? "上移 " : "下移 ") + name} isDisabled={busy || !members[i + delta]}
                      onPress={() => move(i, i + delta)}>
                      <span className={delta < 0 ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
                    </Button>
                  ))}
                  <Button type="button" isIconOnly size="sm" variant="ghost" aria-label={"移除 " + name} isDisabled={busy}
                    onPress={() => onChange(members.filter((_, j) => i !== j))}><Icon name="close" /></Button>
                </div>
              </li>
            );
          })}
        </ol>
      )}
      {!existing.length && <p className="text-danger">分组为空时, 关联设备将使用直连.</p>}
      <TextField fullWidth value={query} onChange={setQuery} isReadOnly={busy} aria-label="搜索节点">
        <InputGroup fullWidth>
          <InputGroup.Prefix><Icon name="search" /></InputGroup.Prefix>
          <InputGroup.Input type="search" placeholder="订阅名称或节点名称" autoComplete="off" />
        </InputGroup>
      </TextField>
      {results.length ? (
        <ul className="proxy-nodes">
          {results.map(({ sub, node, member }) => {
            const key = memberKey(member);
            const checked = selected.has(key);
            return (
              <li key={key}>
                <Checkbox isSelected={checked} isDisabled={busy || (!checked && members.length >= 256)}
                  onChange={add => onChange(add ? [...members, member] : members.filter(m => memberKey(m) !== key))}>
                  <Checkbox.Content className="w-full min-h-11">
                    <Checkbox.Control><Checkbox.Indicator /></Checkbox.Control>
                    <Label className="min-w-0 flex-1"><NodeLabel name={node.name} source={sub.name} /></Label>
                    <span className="shrink-0 text-muted text-xs">{nodeStatus(node)}</span>
                  </Checkbox.Content>
                </Checkbox>
              </li>
            );
          })}
        </ul>
      ) : <p className="text-muted">{!state.service.running ? "启动代理服务后可核对成员并添加节点." : nodes.size ? "没有匹配的节点" : "更新订阅后在这里选择节点."}</p>}
    </>
  );
}
