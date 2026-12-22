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

export function groupRows(state: ProxyState, selected?: Group, source = inventory(state)): NodeRow[] {
  const { nodes, byID, unknown } = source;
  const rows = new Map<string, NodeRow>();
  // 全部视图合并同一来源的重复成员, 保留各自所属的分组.
  function add(group: Group, subscription: string, name: string) {
    const key = memberKey({ subscription, node: name });
    const other = rows.get(key);
    if (other) {
      other.groups?.push(group.name);
      return;
    }
    rows.set(key, {
      key, name, source: byID.get(subscription)?.name,
      groups: selected ? undefined : [group.name],
      current: state.service.running && selected?.currentSubscription === subscription && selected.current === name,
      status: unknown.has(subscription) ? "pending" : nodes.get(key) ?? "removed",
    });
  }
  // 整个订阅在成员原位置按订阅顺序展开, 和内核的故障转移顺序一致.
  for (const group of selected ? [selected] : state.groups) {
    for (const member of group.members) {
      if (member.all) {
        for (const node of byID.get(member.subscription)?.nodes ?? []) add(group, member.subscription, node.name);
      } else add(group, member.subscription, member.node);
    }
  }
  return [...rows.values()];
}

export function groupList(state: ProxyState) {
  const source = inventory(state);
  const all = groupRows(state, undefined, source);
  const counts = new Map([["all", all.length]]);
  for (const group of state.groups) {
    // 每个来源可选整个订阅或单独节点. 仅 "全部" 需要跨组去重.
    const count = group.members.reduce((n, m) => n + (m.all ? source.byID.get(m.subscription)?.nodes.length ?? 0 : 1), 0);
    counts.set(group.id, count);
  }
  return { ...source, counts, rows: (group?: Group) => group ? groupRows(state, group, source) : all };
}
