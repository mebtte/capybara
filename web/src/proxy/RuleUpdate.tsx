import { Button } from "@heroui/react";
import { useState } from "react";
import type { ProxyRules, ProxyState } from "../api/proxy";
import { Editor } from "./Editor";
import { inventory, type Outlet } from "./model";
import { outletName, OutletSelect } from "./Outlets";
import type { ProxyPanel } from "./useProxy";

function OutletWarning({ state, outlet }: { state: ProxyState; outlet?: Outlet }) {
  if (!outlet) return null;
  if ("members" in outlet && inventory(state).empty(outlet)) {
    return <p className="text-danger">分组为空, 规则库将沿用上次保存的规则. 请添加节点或更换出口.</p>;
  }
  if ("nodes" in outlet && state.service.running && !outlet.nodes.length) {
    return <p className="text-danger">订阅暂无节点, 请更新订阅或更换出口.</p>;
  }
  return null;
}

export function RuleUpdate({ panel }: { panel: ProxyPanel }) {
  const { state, busy } = panel;
  const { rules, groups, subscriptions } = state;
  const outlets = [...groups, ...subscriptions];
  const current = outlets.find(o => o.id === rules.updateTarget);
  // 轮询期间仍按打开弹窗时的出口和版本提交, 由服务端核对变更.
  const [draft, setDraft] = useState<{ original: ProxyRules; target: string }>();
  const selected = outlets.find(o => o.id === draft?.target);
  return (
    <>
      <div className="proxy-line justify-between border-t border-separator pt-3">
        <div className="flex flex-1 flex-wrap items-baseline gap-x-2 gap-y-1">
          <span className="shrink-0 text-muted">更新出口</span>
          <bdi>{current ? outletName(current) : "直连"}</bdi>
        </div>
        {!!outlets.length && (
          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => {
            panel.clearError();
            setDraft({ original: rules, target: rules.updateTarget ?? "" });
          }}>更换出口</Button>
        )}
      </div>
      {!subscriptions.length && <p className="text-muted">需要通过代理更新规则库时, 请先<a href="#proxy-subscriptions">添加订阅</a>.</p>}
      <OutletWarning state={state} outlet={current} />
      {draft && (
        <Editor panel={panel} close={() => setDraft(undefined)} title="更换规则库更新出口"
          disabled={draft.target === (draft.original.updateTarget ?? "") || (!!draft.target && !selected)}
          command={{ action: "rule-update-target", revision: draft.original.updateRevision, target: draft.target }}>
          <OutletSelect outlets={outlets} allowDirect value={draft.target && !selected ? null : draft.target}
            onChange={target => setDraft({ ...draft, target })} busy={busy} />
          <p className="text-muted">规则库的每日自动更新和手动更新共用此出口. 如果直连 GitHub 失败, 可改用订阅或分组.</p>
          <OutletWarning state={state} outlet={selected} />
        </Editor>
      )}
    </>
  );
}
