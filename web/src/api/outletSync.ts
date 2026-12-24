import { subscriptionHours, type Group, type Member, type Subscription } from "./proxy.ts";
import { isRevision } from "./revision.ts";

// 冲突比较使用订阅地址的版本, 凭据留在路由器和 WebDAV 文件中.
type SyncSubscription = Pick<Subscription, "id" | "name" | "autoUpdate" | "updateHours"> & { addressRevision: string };
type SyncGroup = Pick<Group, "id" | "name" | "strategy"> & { members: (Member & { subscriptionName: string })[] };
export type OutletEntry = { proxySubscription: SyncSubscription } | { proxyGroup: SyncGroup };

export function outletID(id: string, group: boolean) {
  return typeof id === "string" && (group ? /^g[0-9a-f]{16}$/ : /^s[0-9a-f]{16}$/).test(id);
}

function named(name: string) {
  return typeof name === "string" && !!name.trim();
}

export function validOutlet(entry: object): entry is OutletEntry {
  if (Object.keys(entry).length !== 1) return false;
  if ("proxySubscription" in entry) {
    const s = entry.proxySubscription as SyncSubscription;
    return outletID(s?.id, false) && named(s.name) && !("url" in s) && isRevision(s.addressRevision)
      && subscriptionHours.includes(s.updateHours) && s.autoUpdate === (s.updateHours > 0);
  }
  if (!("proxyGroup" in entry)) return false;
  const g = entry.proxyGroup as SyncGroup;
  return outletID(g?.id, true) && named(g.name) && ["url-test", "fallback"].includes(g.strategy)
    && Array.isArray(g.members) && g.members.length <= 256 && g.members.every(m =>
      outletID(m?.subscription, false) && named(m.subscriptionName)
      && (m.all === true ? m.node === undefined : m.all === undefined && named(m.node)));
}
