import { Button, Card, Spinner, Tabs } from "@heroui/react";
import { useState } from "react";
import type { SubscriptionStatus } from "../api/dnsRules";
import type { Count } from "../api/dnsStats";
import { periods } from "../api/trafficPeriods";
import { Icon } from "../components/Icon";
import { useDnsStats } from "./useDnsStats";

interface RankingRow extends Count { title?: string }

function Ranking({ rows, approximate = false }: { rows: RankingRow[]; approximate?: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const list = rows.filter(s => s.count > 0).sort((a, b) => b.count - a.count);
  if (!list.length) return <p className="dns-no-data">暂无拦截记录</p>;
  return (
    <>
      <ol className="dns-rank">
        {list.slice(0, expanded ? list.length : 5).map((row, index) => (
          <li key={index}>
            <span className="text-muted">{index + 1}</span>
            <bdi title={row.title}>{row.name}</bdi>
            <span>{approximate && "约 "}{row.count.toLocaleString("zh-CN")} 次</span>
            <div aria-hidden="true"><i style={{ width: 100 * row.count / list[0].count + "%" }} /></div>
          </li>
        ))}
      </ol>
      {list.length > 5 && <Button variant="ghost" size="sm" aria-expanded={expanded} onPress={() => setExpanded(!expanded)}>
        {expanded ? "收起" : "查看全部 " + list.length + " 项"}<span className={expanded ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
      </Button>}
    </>
  );
}

type RankingTab = "domains" | "devices";

function BlockedRanking({ tab, setTab }: { tab: RankingTab; setTab: (tab: RankingTab) => void }) {
  const { report, period } = useDnsStats();
  if (!report) return null;
  // 已识别的设备显示名称, 悬停可查看地址.
  const rows = tab === "devices" ? report.devices.map(({ name, deviceName, count }) => ({
    name: deviceName || name, title: deviceName ? name : undefined, count,
  })) : report.domains;
  return (
    <section className="dns-ranking" aria-label="拦截排行">
      <h3 className="dns-heading"><Icon name="sortDescending" />拦截排行</h3>
      <Tabs selectedKey={tab} onSelectionChange={key => {
        if (key === "domains" || key === "devices") setTab(key);
      }}>
        <Tabs.ListContainer>
          <Tabs.List aria-label="排行维度">
            <Tabs.Tab id="domains" className="h-10 w-auto gap-1 px-3"><Icon name="globe" />拦截域名<Tabs.Indicator /></Tabs.Tab>
            <Tabs.Tab id="devices" className="h-10 w-auto gap-1 px-3"><Icon name="devices" />设备<Tabs.Indicator /></Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>
      </Tabs>
      <p className="text-xs text-muted">{periods[period].name}的前 20 项, 次数为估算值.</p>
      <Ranking key={tab} rows={rows} approximate />
      <p className="text-xs text-muted">拦截域名和来源设备的汇总计数最多保留 90 天.</p>
    </section>
  );
}

interface RankingProps {
  subscriptions?: SubscriptionStatus[];
  error: string;
  retry: () => void;
}

export function RuleRanking({ subscriptions, error, retry }: RankingProps) {
  const { report, period } = useDnsStats();
  // 切换时段读取新报告时保留排行维度.
  const [tab, setTab] = useState<RankingTab>("domains");
  if (!report) return null;
  const sources = subscriptions && Object.entries(report.sources).map(([id, count]) => ({
    name: id === "manual" ? "自定义规则" : subscriptions.find(s => s.id === id)?.name ?? "已删除的订阅",
    count,
  }));
  return (
    <Card className="dns-card">
      <div className="dns-rankings">
        <section className="dns-ranking" aria-label="拦截来源">
          <h3 className="dns-heading"><Icon name="sortDescending" />拦截来源</h3>
          {error ? <div role="alert" className="host-line text-danger">{error}
            <Button size="sm" variant="secondary" onPress={retry}>重新加载来源</Button>
          </div> : sources ? <Ranking key={period} rows={sources} /> : <Spinner size="sm" aria-label="正在读取拦截来源" />}
        </section>
        <BlockedRanking tab={tab} setTab={setTab} />
      </div>
    </Card>
  );
}
