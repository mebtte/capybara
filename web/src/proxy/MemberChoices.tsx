import { Checkbox, InputGroup, Label, TextField } from "@heroui/react";
import { useState, type ReactNode } from "react";
import type { Member, Subscription } from "../api/proxy";
import { Icon } from "../components/Icon";
import { memberKey, nodeStatus } from "./model";
import { NodeLabel } from "./NodeLabel";

interface Props {
  subscriptions: Subscription[];
  unknown: Set<string>;
  members: Member[];
  onChange: (next: Member[]) => void;
  busy: boolean;
}

export function MemberLabel({ member, source, detail }: { member: Member; source: string; detail?: ReactNode }) {
  if (!member.all) return <NodeLabel name={member.node} source={source} detail={detail} />;
  return (
    <span className="inline-flex min-w-0 max-w-full items-start gap-2 align-top">
      <span className="flex h-[1lh] shrink-0 items-center text-muted"><Icon name="download" /></span>
      <span className="min-w-0">
        <bdi>{source}{detail === undefined && " · 全部节点"}</bdi>
        {detail !== undefined && <span className="mt-1 block text-xs text-muted">全部节点 ({detail})</span>}
      </span>
    </span>
  );
}

export function MemberChoices({ subscriptions, unknown, members, onChange, busy }: Props) {
  const [query, setQuery] = useState("");
  const search = query.trim().toLowerCase();
  const selected = new Set(members.map(memberKey));
  const sources = new Set(members.map(member => member.subscription));
  const full = new Set(members.filter(member => member.all).map(member => member.subscription));
  // 整个订阅只占一个成员, 服务停用时仍可按订阅 ID 选取.
  const choices: { member: Member; source: string; status: string }[] = [];
  for (const sub of subscriptions) {
    if (sub.name.toLowerCase().includes(search)) {
      choices.push({ member: { subscription: sub.id, all: true }, source: sub.name,
        status: unknown.has(sub.id) ? "待核对" : sub.nodes.length + " 个节点" });
    }
  }
  for (const sub of subscriptions) {
    for (const node of sub.nodes) {
      if ((sub.name + " " + node.name).toLowerCase().includes(search)) {
        choices.push({ member: { subscription: sub.id, node: node.name }, source: sub.name, status: nodeStatus(node) });
      }
    }
  }

  function toggle(member: Member, add: boolean) {
    if (!add) {
      const key = memberKey(member);
      return onChange(members.filter(m => memberKey(m) !== key));
    }
    if (!member.all || !sources.has(member.subscription)) return onChange([...members, member]);
    // 用整订阅替换该来源的首个已选节点, 其余来源的故障转移顺序保持不变.
    const first = members.findIndex(m => m.subscription === member.subscription);
    const next = members.filter(m => m.subscription !== member.subscription);
    next.splice(first, 0, member);
    onChange(next);
  }

  if (!subscriptions.length) return <p className="text-muted">添加订阅后可选择分组成员.</p>;
  return (
    <>
      <p className="text-muted">选择整个订阅会合并其中已选的节点. 订阅更新后, 新节点自动加入分组.</p>
      <TextField fullWidth value={query} onChange={setQuery} isReadOnly={busy} aria-label="搜索订阅或节点">
        <InputGroup fullWidth>
          <InputGroup.Prefix><Icon name="search" /></InputGroup.Prefix>
          <InputGroup.Input type="search" placeholder="订阅名称或节点名称" autoComplete="off" />
        </InputGroup>
      </TextField>
      {choices.length ? (
        <ul className="proxy-nodes shrink-0">
          {choices.map(({ member, source, status }) => {
            const key = memberKey(member);
            const covered = !member.all && full.has(member.subscription);
            const checked = covered || selected.has(key);
            const limit = members.length >= 256 && !checked && !(member.all && sources.has(member.subscription));
            return (
              <li key={key}>
                <Checkbox aria-label={member.all ? source + " · 全部节点" : undefined} isSelected={checked}
                  isDisabled={busy || covered || limit} onChange={add => toggle(member, add)}>
                  <Checkbox.Content className="w-full min-h-11">
                    <Checkbox.Control><Checkbox.Indicator /></Checkbox.Control>
                    <Label className="min-w-0 flex-1"><MemberLabel member={member} source={source} /></Label>
                    <span className="shrink-0 text-muted text-xs">{status}</span>
                  </Checkbox.Content>
                </Checkbox>
              </li>
            );
          })}
        </ul>
      ) : <p className="text-muted">没有匹配的订阅或节点</p>}
    </>
  );
}
