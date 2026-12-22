import type { Group, ProxyNode, ProxyState, Subscription } from "../api/proxy.ts";
import { inventory, memberKey } from "./model.ts";

export interface NodeRow {
  key: string;
  name: string;
  source?: string;
  groups?: string[];
  current: boolean;
  status: ProxyNode | "pending" | "removed";
}

export function subscriptionRows(state: ProxyState, selected?: Subscription): NodeRow[] {
  const subscriptions = selected ? [selected] : state.subscriptions;
  return subscriptions.flatMap(sub => sub.nodes.map((node): NodeRow => ({
    key: memberKey({ subscription: sub.id, node: node.name }),
    name: node.name,
    source: selected ? undefined : sub.name,
    current: state.service.running && sub.current === node.name,
    status: state.service.running ? node : "pending",
  })));
}

export function groupRows(state: ProxyState, selected?: Group): NodeRow[] {
  const { nodes, names, unknown } = inventory(state);
  const rows = new Map<string, NodeRow>();
  // 按成员顺序生成列表. 全部视图合并同一来源的重复成员, 保留各自所属的分组.
  for (const group of selected ? [selected] : state.groups) {
    for (const member of group.members) {
      const key = memberKey(member);
      const other = rows.get(key);
      if (other) {
        other.groups?.push(group.name);
        continue;
      }
      rows.set(key, {
        key, name: member.node, source: names.get(member.subscription),
        groups: selected ? undefined : [group.name],
        current: state.service.running && selected?.currentSubscription === member.subscription && selected.current === member.node,
        status: unknown.has(member.subscription) ? "pending" : nodes.get(key) ?? "removed",
      });
    }
  }
  return [...rows.values()];
}
