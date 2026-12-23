import { Button } from "@heroui/react";
import { useState } from "react";
import type { ProxyState } from "../api/proxy";
import { Editor } from "./Editor";
import { inventory, type Outlet } from "./model";
import { outletName, OutletSelect } from "./Outlets";
import type { ProxyPanel } from "./useProxy";

function OutletWarning({ state, outlet, program }: { state: ProxyState; outlet?: Outlet; program: boolean }) {
  if (!outlet) return null;
  if (program && !state.service.running) {
    return <p className="text-danger">Mihomo {state.service.installed ? "未运行" : "未安装"}, 请先
      <a href="#proxy" className="text-accent underline">查看代理概览</a>或切换为直连.</p>;
  }
  if ("members" in outlet && inventory(state).empty(outlet)) {
    return <p className="text-danger">分组为空, {program ? "" : "规则库将沿用上次保存的规则. "}请添加节点或更换出口.</p>;
  }
  if ("nodes" in outlet && state.service.running && !outlet.nodes.length) {
    return <p className="text-danger">订阅暂无节点, 请更新订阅或更换出口.</p>;
  }
  return null;
}

interface Props {
  panel: ProxyPanel;
  purpose: "rules" | "program";
  disabled?: boolean;
}

export function UpdateOutlet({ panel, purpose, disabled }: Props) {
  const { state, busy } = panel;
  const { rules, groups, subscriptions } = state;
  const program = purpose === "program";
  const target = (program ? state.programUpdateTarget : rules.updateTarget) ?? "";
  const revision = program ? state.programUpdateRevision : rules.updateRevision;
  const outlets = [...groups, ...subscriptions];
  const current = outlets.find(o => o.id === target);
  // 规则库和卡皮巴拉各用独立版本. 轮询期间保留打开弹窗时的原值和版本.
  const [draft, setDraft] = useState<{ original: string; revision: string; target: string }>();
  const selected = outlets.find(o => o.id === draft?.target);
  if (!revision) return null;
  return (
    <>
      <div className="proxy-line justify-between border-t border-separator pt-3">
        <div className="flex flex-1 flex-wrap items-baseline gap-x-2 gap-y-1">
          <span className="shrink-0 text-muted">更新出口</span>
          <bdi>{current ? outletName(current) : "直连"}</bdi>
        </div>
        {!!outlets.length && (
          <Button size="sm" variant="secondary" isDisabled={busy || disabled} onPress={() => {
            panel.clearError();
            setDraft({ original: target, revision, target });
          }}>更换出口</Button>
        )}
      </div>
      {!subscriptions.length && <p className="text-muted">{program ? "如需通过代理更新, 请先" : "需要通过代理更新规则库时, 请先"}
        <a href="#proxy-subscriptions" className="whitespace-nowrap text-accent underline">添加订阅</a>.</p>}
      <OutletWarning state={state} outlet={current} program={program} />
      {draft && (
        <Editor panel={panel} close={() => setDraft(undefined)} title={program ? "更换卡皮巴拉更新出口" : "更换规则库更新出口"}
          disabled={draft.target === draft.original || (!!draft.target && !selected)}
          command={{ action: program ? "program-update-target" : "rule-update-target", revision: draft.revision, target: draft.target }}>
          <OutletSelect outlets={outlets} allowDirect value={draft.target && !selected ? null : draft.target}
            onChange={target => setDraft({ ...draft, target })} busy={busy} />
          <p className="text-muted">{program ? "检查版本和下载更新包共用此出口. 可直连 GitHub 或使用 Mihomo 订阅或分组."
            : "规则库的每日自动更新和手动更新共用此出口. 如果直连 GitHub 失败, 可改用订阅或分组."}</p>
          <OutletWarning state={state} outlet={selected} program={program} />
        </Editor>
      )}
    </>
  );
}
