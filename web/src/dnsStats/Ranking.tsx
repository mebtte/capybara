import { Button, Label, Spinner, Switch, Tabs } from "@heroui/react";
import { useState } from "react";
import type { SubscriptionStatus } from "../api/dnsRules";
import type { Count } from "../api/dnsStats";
import { Icon } from "../components/Icon";
import { date } from "../format";
import { useDnsStats } from "./useDnsStats";

function Ranking({ rows, approximate = false }: { rows: Count[]; approximate?: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const list = rows.filter(s => s.count > 0).sort((a, b) => b.count - a.count);
  if (!list.length) return <p className="dns-no-data">暂无拦截记录</p>;
  return (
    <>
      <ol className="dns-rank">
        {list.slice(0, expanded ? list.length : 5).map((row, index) => (
          <li key={index}>
            <span className="text-muted">{index + 1}</span>
            <bdi>{row.name}</bdi>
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

function Enhanced() {
  const { report, busy, configure, saveError, error } = useDnsStats();
  const [tab, setTab] = useState<"domains" | "devices">("domains");
  if (!report) return null;
  return (
    <section className="dns-ranking" aria-label="增强统计">
      <div className="host-line">
        <Switch isSelected={report.enhanced} isDisabled={busy || !!error} onChange={configure}>
          <Switch.Content><Label>增强统计</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
        </Switch>
        {busy && <Spinner size="sm" aria-label="正在保存增强统计" />}
      </div>
      <p className="text-muted">开启后在本机内存中统计被拦截的域名和设备 IP. 关闭时清空排行.</p>
      {saveError && <p role="alert" className="text-danger">{saveError}</p>}
      {report.enhanced && !busy && !error && <>
        <Tabs selectedKey={tab} onSelectionChange={key => {
          if (key === "domains" || key === "devices") setTab(key);
        }}>
          <Tabs.ListContainer>
            <Tabs.List aria-label="增强排行">
              <Tabs.Tab id="domains" className="h-10 w-auto gap-1 px-3"><Icon name="globe" />拦截域名<Tabs.Indicator /></Tabs.Tab>
              <Tabs.Tab id="devices" className="h-10 w-auto gap-1 px-3"><Icon name="devices" />设备 IP<Tabs.Indicator /></Tabs.Tab>
            </Tabs.List>
          </Tabs.ListContainer>
        </Tabs>
        <p className="text-xs text-muted">{report.since ? date(report.since) + " 以来" : "本次启用以来"}的前 20 项, 次数为估算值.</p>
        <Ranking key={tab} rows={report[tab]} approximate />
      </>}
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
  if (!report) return null;
  const sources = subscriptions && Object.entries(report.sources).map(([id, count]) => ({
    name: id === "manual" ? "自定义规则" : subscriptions.find(s => s.id === id)?.name ?? "已删除的订阅",
    count,
  }));
  return (
    <div className="dns-rankings">
      <section className="dns-ranking" aria-label="拦截来源">
        <h3 className="dns-heading"><Icon name="sortDescending" />拦截来源</h3>
        {error ? <div role="alert" className="host-line text-danger">{error}
          <Button size="sm" variant="secondary" onPress={retry}>重新加载来源</Button>
        </div> : sources ? <Ranking key={period} rows={sources} /> : <Spinner size="sm" aria-label="正在读取拦截来源" />}
      </section>
      <Enhanced />
    </div>
  );
}
