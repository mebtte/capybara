import { Button, Card, Chip, Spinner } from "@heroui/react";
import { useEffect, useRef, useState } from "react";
import type { ProxyTraffic } from "../../api/proxyTraffic";
import { Icon } from "../../components/Icon";
import { TrafficDaily } from "../../devices/TrafficDaily";
import { periods, trafficCaption } from "../../devices/trafficPeriods";
import { TrafficRange } from "../../devices/TrafficSummary";
import type { SessionChange } from "../useProxy";
import { drill, readSelection, selectedUsage, trafficLink, type Selection, type View } from "./selection";
import { UsageRanking } from "./UsageRanking";
import { UsageTotals } from "./UsageTotals";
import { useProxyTraffic } from "./useProxyTraffic";

interface ScopeProps {
  selection: Selection;
  data?: ProxyTraffic;
  clear: (key: View) => void;
}

function Scope({ selection, data, clear }: ScopeProps) {
  if (!selection.source && !selection.subscription) return null;
  return (
    <div className="proxy-line usage-scope" aria-label="当前选择">
      {(["source", "subscription"] as const).map(key => {
        const id = selection[key];
        if (!id) return null;
        const rows = key === "source" ? data?.devices : data?.subscriptions;
        const row = rows?.find(item => item.id === id);
        const name = row?.name || id;
        return (
          <Button key={key} size="sm" variant="secondary" aria-label={"移除" + name} onPress={() => clear(key)}>
            <Icon name={key === "subscription" ? "globe" : id === "capybara" ? "router" : "devices"} />
            <bdi>{name}</bdi>
            {row?.deleted && (key === "source" ? "已忘记" : "已删除")}
            <Icon name="close" />
          </Button>
        );
      })}
    </div>
  );
}

interface Props {
  onChange: SessionChange;
  pendingService: boolean;
}

export function ProxyTrafficSection({ onChange, pendingService }: Props) {
  const section = useRef<HTMLElement>(null);
  const scroll = useRef(location.hash !== "#proxy");
  const [selection, setSelection] = useState(() => readSelection(location.hash));
  const { date, period } = selection;
  const { data, ready, error, retry } = useProxyTraffic(selection, onChange);
  const usage = data && selectedUsage(data.history, selection);
  const start = usage?.daily.at(-1)?.date;
  const end = data?.history.start.slice(0, 10);
  const range = start && end && (start === end ? end : start + " 至 " + end);
  const outside = date && start && end && (date < start || date > end);
  useEffect(() => {
    function restore() {
      scroll.current = location.hash !== "#proxy";
      setSelection(readSelection(location.hash));
    }
    window.addEventListener("hashchange", restore);
    return () => window.removeEventListener("hashchange", restore);
  }, []);
  // 等待服务卡片和图表确定高度后定位一次. 刷新或在概览内切换时段时保持滚动位置.
  useEffect(() => {
    if (pendingService || (!ready && !error) || !scroll.current) return;
    section.current?.scrollIntoView({ block: "start" });
    scroll.current = false;
  }, [pendingService, ready, error, selection]);

  // 进入来源明细时保留返回路径. 切换时段与拖动日期共用当前页面的历史记录.
  function change(key: View, id?: string) {
    const next = drill(selection, key, id);
    if (id) location.hash = trafficLink(next);
    else replace(next);
  }
  function replace(next: Selection) {
    if (location.hash !== trafficLink(next)) history.replaceState(history.state, "", trafficLink(next));
    setSelection(next);
  }
  function pick(day?: string) {
    if (day !== date) replace({ ...selection, date: day });
  }

  return (
    <section className="proxy-usage" ref={section} aria-label="代理流量">
      <Card className="proxy-card" aria-label="代理流量统计">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="activity" />代理流量</Card.Title>
          {(date || range) && <div className="usage-dates">
            <Icon name="calendar" />{date || range}
            {date && <Button size="sm" variant="ghost" onPress={() => pick()}>
              查看{periods[period].name}<Icon name="close" /></Button>}
          </div>}
          <TrafficRange selected={period} onSelect={index => replace({ ...selection, period: index, date: undefined })} />
        </div>
        <Scope selection={selection} data={data} clear={key => change(key)} />
        {error && <div role="alert" className="proxy-line text-danger">
          {error}<Button size="sm" variant="secondary" onPress={retry}>重新加载流量</Button>
        </div>}
        {ready && data?.reason && <p role="status" className="text-muted">{data.reason}</p>}
        {!data && !error && <Spinner className="mx-auto my-8" />}
        {usage && data && (
          <>
            <UsageTotals value={usage.value} />
            <div className="proxy-line text-xs text-muted">
              {usage.state === "loading" ? "暂无统计记录"
                : usage.state === "ready" ? trafficCaption(data.history, period)
                : <Chip size="sm" color="warning" variant="soft">{outside ? "所选日期超出当前时段" : "数据不完整"}</Chip>}
              {usage.state === "incomplete" && usage.value && <span>仅展示已确认的用量</span>}
              {period > 0 && usage.daily.length > 1 && <span>点选或横向滑动图表查看单日明细</span>}
            </div>
            {period > 0 && usage.state !== "loading" && !!usage.daily.length
              && <TrafficDaily rows={usage.daily} selection={{ date, onChange: pick }} />}
          </>
        )}
        {data && usage?.state !== "loading" && (!error || ready) && <UsageRanking data={data} selection={selection} ready={ready}
          available={!!usage?.value} onChange={change} />}
        <p className="text-xs text-muted text-balance">按实际使用的代理节点统计网络流量, 包含握手, 重传和协议开销. 套餐用量以服务商计费为准.</p>
      </Card>
    </section>
  );
}
