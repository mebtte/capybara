import type { Member, ProxyNode, ProxyState, Subscription, Group } from "../api/proxy.ts";

export type Outlet = Group | Subscription;

export function currentNode(outlet: Outlet, subscriptions: Subscription[]) {
  if (!outlet.current) return;
  const source = "members" in outlet ? subscriptions.find(sub => sub.id === outlet.currentSubscription)?.name : undefined;
  return { name: outlet.current, source };
}

export function nodeStatus(node: ProxyNode) {
  if (node.delay > 0 && node.alive) return node.delay + " ms";
  return node.alive ? "待测速" : "暂不可用";
}

// 节点名只在同一个订阅内唯一. 用二元组保留名称里的标点和空格.
export function memberKey(member: Member) {
  return JSON.stringify([member.subscription, member.node]);
}

export function inventory({ subscriptions, service }: ProxyState) {
  const nodes = new Map<string, ProxyNode>();
  const unknown = new Set<string>();
  const byID = new Map(subscriptions.map(sub => [sub.id, sub]));
  for (const sub of subscriptions) {
    if (!service.running || (sub.error && !sub.nodes.length)) unknown.add(sub.id);
    for (const node of sub.nodes) nodes.set(memberKey({ subscription: sub.id, node: node.name }), node);
  }
  // 服务停用或订阅读取失败时保留原成员, 批量清理只操作明确移除的节点.
  function missing(m: Member) {
    return m.all ? !byID.has(m.subscription) : !unknown.has(m.subscription) && !nodes.has(memberKey(m));
  }
  function empty(group: Pick<Group, "members">) {
    return group.members.every(m => m.all
      ? !unknown.has(m.subscription) && !byID.get(m.subscription)?.nodes.length
      : missing(m));
  }
  return { nodes, byID, unknown, missing, empty };
}
