import { Button, ButtonGroup, Chip, Spinner } from "@heroui/react";
import type { ProxyTraffic, ProxyUsage } from "../../api/proxyTraffic";
import { formatBytes } from "../../api/traffic";
import { Icon } from "../../components/Icon";
import { percentage, ranked, total, type Selection, type View } from "./selection";

const features = { dns: "globe", test: "speed", rules: "settings", update: "download" } as const;
const titles = { source: "设备", subscription: "订阅", feature: "功能" };
type Dimension = keyof typeof titles;

function rowIcon(kind: Dimension, id: string) {
  if (kind === "feature") return Object.hasOwn(features, id) ? features[id as keyof typeof features] : "router";
  if (kind === "subscription") return "globe";
  return id === "capybara" ? "router" : "devices";
}

interface ListProps {
  rows: ProxyUsage[];
  kind: Dimension;
  onPick?: (id: string) => void;
}

function RankingList({ rows, kind, onPick }: ListProps) {
  if (!rows.length) return <p className="text-center text-muted py-6">所选时段暂无代理流量</p>;
  const sum = rows.reduce((n, row) => n + total(row), 0);
  return (
    <ol aria-label={titles[kind] + "用量"} className="proxy-ranking">
      {rows.map((row, i) => {
        const { id, name, deleted, download, upload } = row;
        const share = percentage(total(row) / sum * 100);
        const unit = kind === "source" && id !== "capybara";
        const content = (
          <>
            <span aria-hidden="true" className="usage-position">{i + 1}</span>
            <span className="usage-label">
              <Icon name={rowIcon(kind, id)} />
              <span>
                <bdi>{name || id}</bdi>
                {deleted && <Chip size="sm" variant="secondary" className="ml-1">{unit ? "已忘记" : "已删除"}</Chip>}
                {unit && name && name.toLowerCase() !== id && <small>{id.toUpperCase()}</small>}
              </span>
            </span>
            <span className="usage-portion">
              <span className="usage-bar" aria-hidden="true">
                <span style={{ width: download / sum * 100 + "%" }} />
                <span style={{ width: upload / sum * 100 + "%" }} />
              </span>
              <span className="usage-split">
                <span><Icon name="arrow" /><span className="sr-only">下载 </span>{formatBytes(download)}</span>
                <span><Icon name="arrow" /><span className="sr-only">上传 </span>{formatBytes(upload)}</span>
              </span>
            </span>
            <span className="usage-share">{share}</span>
            <strong><span className="sr-only">合计 </span>{formatBytes(total(row))}</strong>
            {onPick && <Icon name="chevron" />}
          </>
        );
        return (
          <li key={id}>{onPick
            ? <button type="button" onClick={() => onPick(id)}>{content}</button>
            : <div>{content}</div>}
          </li>
        );
      })}
    </ol>
  );
}

interface Props {
  data: ProxyTraffic;
  selection: Selection;
  ready: boolean;
  available: boolean;
  onChange: (key: View, id?: string) => void;
}

export function UsageRanking({ selection, data, ready, available, onChange }: Props) {
  const { source, subscription, view, date } = selection;
  const focused = !!(source && subscription);
  const rows = view === "source" ? data.devices : data.subscriptions;
  const showFeatures = source === "capybara" && data.features.some(row => total(row) > 0);
  const listing = ready && available;
  return (
    <section className="flex flex-col gap-3 border-t border-separator pt-4" aria-label="流量明细">
      <div className="proxy-line justify-between">
        <h3 className="font-semibold">{date && date.slice(5) + " "}{focused ? "用量明细" : "用量排行"}</h3>
        <ButtonGroup size="sm" aria-label="按来源查看">
          {(["source", "subscription"] as const).map(key => (
            <Button key={key} variant={view === key ? "primary" : "secondary"} aria-pressed={view === key} aria-label={"按" + titles[key] + "查看"}
              onPress={() => onChange(key)}>
              <Icon name={key === "source" ? "devices" : "globe"} />{titles[key]}
            </Button>
          ))}
        </ButtonGroup>
      </div>
      {!ready ? <Spinner size="sm" className="mx-auto my-5" />
        : !available ? <p className="py-5 text-center text-muted">所选时段缺少完整的用量明细</p>
        : !(focused && showFeatures) && <RankingList kind={view} rows={ranked(rows, selection[view])}
          onPick={focused ? undefined : id => onChange(view, id)} />}
      {listing && showFeatures && (
        <>
          <h3 className="font-semibold">卡皮巴拉功能用量</h3>
          <RankingList kind="feature" rows={ranked(data.features)} />
          <p className="text-xs text-muted">设备出口首次同步前, 经原分组传输的流量计入 "节点测速及未归属流量".</p>
        </>
      )}
    </section>
  );
}
