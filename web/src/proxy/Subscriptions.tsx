import { Button } from "@heroui/react";
import { useState } from "react";
import type { Subscription } from "../api/proxy";
import { Icon } from "../components/Icon";
import { capacity, date } from "../format";
import { NodeList } from "./NodeList";
import { subscriptionRows } from "./nodeRows";
import { DeleteOutlet, OutletHeader } from "./Outlets";
import { OutletTabs } from "./OutletTabs";
import { updateLabel } from "../components/UpdateFrequency";
import { SubscriptionEditor } from "./SubscriptionEditor";
import { TrafficEntry } from "./traffic/TrafficEntry";
import { useOutletOrder } from "./useOutletOrder";
import type { ProxyPanel } from "./useProxy";

type Dialog = { edit?: Subscription } | { remove: Subscription };

function SubscriptionFacts({ sub }: { sub: Subscription }) {
  const { total, used } = sub;
  return (
    <dl className="proxy-facts">
      <div><dt>上次更新</dt><dd>{date(sub.updatedAt)}</dd></div>
      {sub.autoUpdate && <div><dt>下次更新</dt><dd>{sub.nextAt ? date(sub.nextAt) : "待安排"}</dd></div>}
      {!!sub.expiresAt && <div><dt>到期时间</dt><dd>{date(sub.expiresAt)}</dd></div>}
      {!!total && <div><dt>套餐剩余流量</dt><dd>{capacity(Math.max(0, total - (used ?? 0)))} / {capacity(total)}</dd></div>}
      {!total && !!used && <div><dt>套餐已用流量</dt><dd>{capacity(used)}</dd></div>}
    </dl>
  );
}

export function Subscriptions({ panel }: { panel: ProxyPanel }) {
  const { state, busy, save } = panel;
  const available = state.service.running;
  const { outlets: subscriptions, order } = useOutletOrder(panel, state.subscriptions, "subscription-order");
  const counts = new Map(subscriptions.map(sub => [sub.id, sub.nodes.length]));
  counts.set("all", subscriptions.reduce((n, sub) => n + sub.nodes.length, 0));
  const [dialog, setDialog] = useState<Dialog>();
  function open(next: Dialog) { panel.clearError(); setDialog(next); }
  const close = () => setDialog(undefined);
  return (
    <>
      <OutletHeader name="订阅" count={state.subscriptions.length} busy={busy} add={() => open({})}>
        订阅可直接作为设备出口, 自动选择延迟较低的可用节点.{" "}
        {!state.service.running && <>保存后请到<a href="#proxy">代理概览</a>启动服务, 以更新和测试节点.</>}
      </OutletHeader>
      <OutletTabs name="订阅" outlets={subscriptions} counts={counts} order={order}>
        {sub => (
          <NodeList rows={subscriptionRows({ ...state, subscriptions }, sub)} badge={sub && updateLabel(sub.updateHours)} actions={sub && (
            <div className="proxy-line subscription-actions">
              <Button size="sm" variant="ghost" isDisabled={busy} onPress={() => open({ edit: sub })}>编辑</Button>
              <Button size="sm" variant="ghost" className="text-danger" isDisabled={busy} onPress={() => open({ remove: sub })}>删除</Button>
              <Button size="sm" variant="secondary" isDisabled={busy || !available || !sub.nodes.length}
                onPress={() => save({ action: "test", id: sub.id, revision: sub.revision })}>测速</Button>
              <Button size="sm" variant="secondary" isDisabled={busy || !available}
                onPress={() => save({ action: "refresh", id: sub.id, revision: sub.revision })}><Icon name="refresh" />立即更新</Button>
            </div>
          )}>
            {sub && <SubscriptionFacts sub={sub} />}
            {sub && <TrafficEntry subscription={sub.id} onChange={panel.onChange} />}
            {(sub ? [sub] : subscriptions).map(item => item.error && (
              <p key={item.id} className="text-danger">{!sub && <><bdi>{item.name}</bdi> · </>}{item.error}</p>
            ))}
          </NodeList>
        )}
      </OutletTabs>
      {dialog && ("remove" in dialog
        ? <DeleteOutlet original={dialog.remove} panel={panel} close={close} />
        : <SubscriptionEditor original={dialog.edit} panel={panel} close={close} />)}
    </>
  );
}
