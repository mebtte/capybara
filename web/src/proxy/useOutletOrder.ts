import { useState } from "react";
import type { OrderAction } from "../api/proxy";
import type { Outlet } from "./model";
import type { ProxyPanel } from "./useProxy";

// 订阅和分组独立保存. 松手时立即更新标签和全部列表, 请求结束后以服务端确认为准.
export function useOutletOrder<T extends Outlet>(panel: ProxyPanel, items: T[], action: OrderAction) {
  const [pending, setPending] = useState<T[]>();
  const revision = action === "subscription-order" ? panel.state.subscriptionOrderRevision : panel.state.groupOrderRevision;

  async function save(ids: string[]) {
    const byID = new Map(items.map(item => [item.id, item]));
    setPending(ids.map(id => byID.get(id)!));
    try {
      await panel.save({ action, revision, ids });
    } finally {
      setPending(undefined);
    }
  }

  return { outlets: pending ?? items, order: panel.busy ? undefined : { revision, save } };
}
