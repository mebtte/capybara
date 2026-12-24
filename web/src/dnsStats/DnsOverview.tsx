import { Button, Card, Chip, Spinner } from "@heroui/react";
import { loadDnsRules } from "../api/dnsRules";
import { dohStatus } from "../doh/status";
import { useDoh, type SessionChange } from "../doh/useDoh";
import { useSetting } from "../hooks/useSetting";
import { RuleRanking } from "./Ranking";
import { StatsPanel } from "./StatsPanel";
import { useDnsStats } from "./useDnsStats";

function DohSummary({ onChange }: { onChange: SessionChange }) {
  const doh = useDoh(onChange);
  const error = doh.readError || doh.error;
  const status = !doh.busy && !error && doh.saved ? dohStatus(doh.saved) : undefined;
  const note = status?.color === "success" ? (doh.saved?.statsUpdate && "统计组件有更新.") : status?.detail;
  return (
    <Card className="dns-card">
      <StatsPanel doh>
        {doh.busy && <Chip size="sm" variant="soft">正在设置</Chip>}
        {status && <Chip size="sm" variant="soft" color={status.color}>{status.label}</Chip>}
        {!doh.busy && !error && !status && <Spinner size="sm" aria-label="正在读取 DoH 状态" />}
      </StatsPanel>
      {error && <div role="alert" className="host-line text-danger">{error}
        <Button size="sm" variant="secondary" onPress={() => { doh.clear(); doh.retry(); }}>重新检查</Button>
      </div>}
      {note && <p className="text-muted">{note} <a className="text-accent underline" href="#dns-doh">查看加密 DNS</a></p>}
    </Card>
  );
}

export function DnsOverview({ onChange }: { onChange: SessionChange }) {
  const { report, error, retry } = useDnsStats();
  // 订阅名称只用于还原拦截来源. 规则配置读取失败时仍可查看统计和服务状态.
  const rules = useSetting(loadDnsRules, onChange);
  return (
    <div className="dns-overview flex flex-col gap-4">
      {error && <div role="alert" className="host-line text-danger">{error}
        <Button size="sm" variant="secondary" onPress={retry}>重新加载统计</Button>
      </div>}
      {report?.warning && <p className="text-muted" role="status">{report.warning}</p>}
      <Card className="dns-card">
        <StatsPanel>
          {report && <Chip size="sm" variant="soft" color={report.live ? "success" : "default"}>
            {report.live ? "规则服务运行中" : "规则服务已停用"}
          </Chip>}
        </StatsPanel>
      </Card>
      <DohSummary onChange={onChange} />
      {report && <Card className="dns-card">
        <RuleRanking subscriptions={rules.saved?.subscriptions} error={rules.error} retry={rules.retry} />
      </Card>}
    </div>
  );
}
