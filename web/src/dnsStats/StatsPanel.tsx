import { Button, ButtonGroup, Spinner } from "@heroui/react";
import { useEffect, useState } from "react";
import { periods, type Period } from "../api/dnsStats";
import { Icon } from "../components/Icon";
import { date } from "../format";
import { Trend } from "./Trend";
import { dohMetrics, format, ruleMetrics } from "./metrics";
import { useDnsStats } from "./useDnsStats";

export function StatsPanel({ doh = false }: { doh?: boolean }) {
  const [selected, setSelected] = useState<number>();
  const [open, setOpen] = useState<boolean>();
  const { period, report, error, retry, select, busy, coverage, total } = useDnsStats();
  const metrics = doh ? dohMetrics : ruleMetrics;
  const title = doh ? "DoH 统计" : "域名统计";
  useEffect(() => {
    if (doh && open === undefined && (coverage.doh || coverage.upstream)) setOpen(true);
  }, [doh, open, coverage.doh, coverage.upstream]);
  const visible = !doh || open;
  // 缺少上游计数时仍可查看探测数据. 选择指标后在不同统计周期之间保留选择.
  const active = selected ?? (doh && !coverage.upstream && coverage.doh ? 2 : 0);
  const metric = metrics[active];
  const available = !!coverage[metric.group];
  const empty = !doh ? report?.live ? "正在采集域名查询, 请稍后查看." : "启用需要域名规则服务的规则或订阅后开始统计."
    : metric.group === "upstream" ? "当前时段暂无上游查询计数." : "当前时段暂无 DoH 探测记录.";

  return (
    <section className="dns-summary" aria-label={title}>
      <div className="host-line">
        {doh ? <Button variant="ghost" size="sm" aria-expanded={visible} className="-ms-2 px-2 font-semibold"
          onPress={() => setOpen(!visible)}>
          <Icon name="activity" />{title}<span className={visible ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
        </Button> : <h3 className="dns-heading"><Icon name="activity" />{title}</h3>}
        {visible && <ButtonGroup aria-label={title + "范围"} size="sm" className="dns-range">
          {(Object.keys(periods) as Period[]).map(value => (
            <Button key={value} isDisabled={busy} variant={period === value ? "primary" : "secondary"}
              aria-pressed={period === value} onPress={() => select(value)}>{periods[value].name}</Button>
          ))}
        </ButtonGroup>}
      </div>
      {visible && <>
        {error && <div role="alert" className="host-line text-danger">{error}
          <Button size="sm" variant="secondary" onPress={retry}>重新加载统计</Button></div>}
        {!report && !error && <Spinner aria-label="正在读取统计" className="mx-auto my-6" />}
        {report && <>
          {report.warning && <p className="text-muted" role="status">{report.warning}</p>}
          <div className="dns-metrics" data-doh={doh} role="group" aria-label={title + "指标"}>
            {metrics.map((m, i) => (
              <Button key={m.name} size="sm" className="dns-metric" variant={i === active ? "secondary" : "ghost"}
                aria-pressed={i === active} onPress={() => setSelected(i)}>
                <span><Icon name={m.icon} />{m.name}</span>
                <strong>{format(coverage[m.group] ? m.value(total) : undefined, m.unit)}</strong>
              </Button>
            ))}
          </div>
          {available && metric.value(total) !== undefined
            ? <Trend key={period + metric.name} report={report} metrics={active === 0 ? metrics.slice(0, 2) : [metric]} />
            : <p className="dns-no-data">{!available ? empty : "当前时段暂无可计算该指标的样本."}</p>}
          <div className="host-line text-xs text-muted">
            {doh ? <p>可用率按健康检查结果统计, 平均延迟仅计成功探测.</p>
              : <p>{report.live ? "规则服务运行中" : "规则服务已停用"} · 仅统计经过规则服务的查询.</p>}
            {!!report.sampledAt && <span>最近采集 {date(report.sampledAt)}</span>}
          </div>
        </>}
      </>}
    </section>
  );
}
