import { Button, Link } from "@heroui/react";
import { actions, formats, maxSubscriptions, subscriptionConfig, type DnsSubscription } from "../api/dnsConfig";
import type { SubscriptionStatus } from "../api/dnsRules";
import { periods } from "../api/trafficPeriods";
import { useDnsStats } from "../dnsStats/useDnsStats";
import { Icon } from "../components/Icon";
import { ProviderRoute, type DohOutlets } from "../doh/ProviderOutlet";
import { date } from "../format";
import { updateLabel } from "../components/UpdateFrequency";
import { SyncPanel } from "../webdav/SyncPanel";
import type { SyncProps } from "../webdav/useSync";
import { RowAction, Toggle } from "./RuleControls";
import { OrderHandle } from "./OrderHandle";
import type { SubscriptionEdit } from "./SubscriptionEditor";

interface Props extends Omit<SyncProps, "resource"> {
  rows: SubscriptionStatus[];
  running: boolean;
  proxy: DohOutlets;
  edit: (draft: SubscriptionEdit) => void;
  save: (value: DnsSubscription) => void;
  update: (id: string) => void;
  reorder: (preset: boolean, ids: string[]) => void;
}

// 标题始终链接预置项目主页, 订阅文件地址仅用于下载.
const projects: Record<string, { description: string; project: string }> = {
  "anti-ad": { description: "中文网站广告和隐私跟踪", project: "privacy-protection-tools/anti-AD" },
  adrules: { description: "国内广告和跟踪器", project: "Cats-Team/AdRules" },
  "hagezi-light": { description: "轻量广告和跟踪器过滤", project: "hagezi/dns-blocklists" },
  "adguard-dns": { description: "综合广告和隐私保护", project: "AdguardTeam/AdGuardSDNSFilter" },
  "adblock-dns-lite": { description: "侧重国内域名的精简名单", project: "217heidai/adblockfilters" },
  "oisd-small": { description: "网页和移动应用广告过滤", project: "sjhgvr/oisd" },
  "hagezi-pro": { description: "加强广告和跟踪器过滤", project: "hagezi/dns-blocklists" },
};

function SubscriptionName({ row }: { row: SubscriptionStatus }) {
  const info = row.preset && Object.hasOwn(projects, row.id) ? projects[row.id] : undefined;
  return (
    <div className="min-w-0 self-start">
      {info ? (
        <Link href={"https://github.com/" + info.project} target="_blank" rel="noopener noreferrer" className="max-w-full text-accent">
          {row.name}<Link.Icon aria-hidden="true" className="pb-0" />
        </Link>
      ) : <strong className="font-medium">{row.name}</strong>}
      <p className="text-muted">{info?.description ?? formats[row.format] + " · " + actions[row.action]}</p>
    </div>
  );
}

export function Subscriptions({ rows, running, proxy, edit, save, update, reorder, ...sync }: Props) {
  const { period, coverage, report } = useDnsStats();
  const { busy } = sync;
  const presets = rows.filter(row => row.preset);
  const custom = rows.filter(row => !row.preset);

  function list(items: SubscriptionStatus[], label: string) {
    const ids = items.map(row => row.id);
    return (
      <ol className="divide-y divide-separator border-t border-separator" aria-label={label}>
        {items.map((row, index) => (
          <li className="host-row" key={row.id}>
            {ids.length > 1 && <OrderHandle ids={ids} index={index} name={row.name} busy={busy} save={next => reorder(row.preset, next)} />}
            <SubscriptionName row={row} />
            <div className="host-result space-y-1">
              <div className="flex flex-wrap items-center gap-x-2 text-[13px]">
                <ProviderRoute proxy={proxy} target={row.target} />
                <span className="text-muted">{updateLabel(row.updateHours)}</span>
              </div>
              {(row.updating || row.pending) && <p role="status">{row.updating ? "正在更新" : "等待更新"}</p>}
              {!!coverage.rules && report && <p className="text-xs text-muted">
                {periods[period].name}命中 {(report.subscriptionHits[row.id] ?? 0).toLocaleString("zh-CN")} 次
                {row.action === "block" && " · 拦截 " + (report.sources[row.id] ?? 0).toLocaleString("zh-CN") + " 次"}
              </p>}
              {!!row.updatedAt && (
                <p className="text-xs text-muted">
                  {(row.count ?? 0).toLocaleString()} 条规则{!!row.ignored && " · 已跳过 " + row.ignored + " 行"} · {date(row.updatedAt)}
                </p>
              )}
              {row.error && <p className="text-danger" role="alert">{row.error}</p>}
            </div>
            <div className="host-actions">
              <Toggle name={row.name} enabled={row.enabled} disabled={busy}
                onChange={enabled => save({ ...subscriptionConfig(row), enabled })} />
              <RowAction name={row.name} action="更新" disabled={busy || running || !row.enabled} pending={row.updating} onPress={() => update(row.id)} />
              <RowAction name={row.name} action="编辑" disabled={busy} onPress={() => edit({ original: row })} />
              {!row.preset && <RowAction name={row.name} action="删除" disabled={busy} onPress={() => edit({ original: row, deleting: true })} />}
            </div>
          </li>
        ))}
      </ol>
    );
  }

  return (
    <>
      <p className="text-muted">从上到下使用首个命中的订阅, 同一订阅内放行优先. 拖动或点击手柄调整组内顺序.</p>
      <div className="host-line">
        <h3 className="font-semibold">自定义订阅</h3>
        <Button size="sm" isDisabled={busy || custom.length >= maxSubscriptions} onPress={() => edit({})}>
          <Icon name="plus" />添加订阅
        </Button>
      </div>
      <SyncPanel resource="subscriptions" {...sync} />
      {custom.length ? list(custom, "自定义订阅") : <p className="py-5 text-center text-muted">暂无自定义订阅</p>}
      {custom.length >= maxSubscriptions && <p className="text-muted">最多添加 {maxSubscriptions} 个自定义订阅.</p>}
      <h3 className="font-semibold">预置订阅</h3>
      {list(presets, "预置订阅")}
    </>
  );
}
