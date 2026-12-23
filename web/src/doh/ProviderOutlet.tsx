import { Button } from "@heroui/react";
import { loadProxy } from "../api/proxy";
import { Icon } from "../components/Icon";
import { useSetting } from "../hooks/useSetting";
import { inventory } from "../proxy/model";
import { outletName, OutletSelect } from "../proxy/Outlets";
import type { SessionChange } from "./useDoh";

// 直连列表独立于 Mihomo. 编辑或展示代理出口时才加载订阅和分组, 始终按 ID 匹配.
export function useDohOutlets(onChange: SessionChange, active: boolean) {
  const { saved, error, retry } = useSetting(loadProxy, onChange, active ? 15000 : null);
  const outlets = saved ? [...saved.groups, ...saved.subscriptions] : [];
  const nodes = saved && inventory(saved);
  const needsSubscription = saved?.service.running && !saved.service.reason && !saved.subscriptions.length;
  const find = (id: string) => outlets.find(o => o.id === id);
  function problem(id: string) {
    if (error) return "读取代理出口失败";
    if (!saved) return "正在读取代理出口";
    if (!saved.service.installed) return "Mihomo 未安装";
    if (saved.service.reason) return saved.service.reason;
    if (!saved.service.running) return "Mihomo 未运行";
    if (needsSubscription) return "暂无代理订阅";
    if (!id) return "";
    const selected = find(id);
    if (!selected) return "所选代理出口已移除";
    if ("members" in selected) return nodes?.empty(selected) ? "分组为空" : "";
    return selected.nodes.length ? "" : "订阅暂无节点";
  }
  return { outlets, find, problem, needsSubscription, retry, error, loading: !saved && !error, nodeDNS: saved?.nodeDNS?.enabled };
}

export type DohOutlets = ReturnType<typeof useDohOutlets>;

export function ProviderRoute({ proxy, target }: { proxy: DohOutlets; target?: string }) {
  if (!target) return <span className="doh-route text-muted"><Icon name="arrow" />直连</span>;
  const selected = proxy.find(target);
  const issue = proxy.problem(target);
  return (
    <span className={"doh-route " + (issue && !proxy.loading ? "text-danger" : "text-accent")}>
      <Icon name="globe" />
      <span dir="auto">{selected ? outletName(selected) : "代理"}{issue && " · " + issue}</span>
    </span>
  );
}

interface Props {
  proxy: DohOutlets;
  target: string;
  busy: boolean;
  onChange: (target: string) => void;
}

export function ProviderOutlet({ proxy, target, busy, onChange }: Props) {
  const issue = proxy.problem(target);
  const add = proxy.needsSubscription;
  return (
    <>
      <OutletSelect label="请求出口" outlets={proxy.outlets} allowDirect busy={busy}
        value={target && !proxy.find(target) ? null : target} onChange={onChange} />
      {issue ? (
        <p className={"text-sm wrap-anywhere " + (target && !proxy.loading ? "text-danger" : "text-muted")}>
          {issue}
          {proxy.error ? <Button type="button" size="sm" variant="ghost" isDisabled={busy} onPress={proxy.retry}>重试</Button> : !proxy.loading && (
            <a className="ml-2 text-accent underline" href={add ? "#proxy-subscriptions" : "#proxy"} target="_blank" rel="noopener">
              {add ? "添加订阅" : "查看代理概览"}
            </a>
          )}
        </p>
      ) : target && <p className="text-sm text-muted">通过所选代理解析服务商域名并发送 DoH 请求. 代理不可用时, 此服务商查询失败.</p>}
    </>
  );
}
