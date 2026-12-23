import { Button } from "@heroui/react";
import { useState, type KeyboardEvent, type PointerEvent } from "react";
import { confirmedTraffic, formatBytes, type DailyTraffic } from "../api/traffic";
import { Icon } from "../components/Icon";
import { chartDays, chartScale, dateTicks, totalTrend, type ChartDay } from "./trafficChart";

const status = { loading: "读取中", incomplete: "数据不完整", unavailable: "缺少每日明细", missing: "暂无记录" };

function ChartDates({ days, limit }: { days: ChartDay[]; limit: number }) {
  return (
    <div className="traffic-dates" aria-hidden="true">
      {dateTicks(days.length, limit).map(index => (
        <span key={index} style={{ left: `clamp(20px, ${(index + 0.5) / days.length * 100}%, 100% - 20px)` }}>
          {days[index].date.slice(5)}
        </span>
      ))}
    </div>
  );
}

function TrafficBars({ days, ceiling, current }: { days: ChartDay[]; ceiling: number; current: number }) {
  return (
    <>
      {days.map((day, i) => (
        <div key={day.date} className="traffic-bar" data-date={day.date} data-selected={i === current} aria-hidden="true">
          {day.state === "ready" ? (
            <>
              <div className="traffic-stack">
                <span data-series="download" style={{ height: day.download / ceiling * 100 + "%" }} />
                <span data-series="upload" style={{ height: day.upload / ceiling * 100 + "%" }} />
              </div>
              {(days.length <= 14 || current === i ||
                (days[i - 1]?.state !== "ready" && days[i + 1]?.state !== "ready")) && (
                <span className="traffic-point" style={{ bottom: (day.download + day.upload) / ceiling * 100 + "%" }} />
              )}
            </>
          ) : <span className="traffic-gap" />}
        </div>
      ))}
      <svg className="traffic-trend" viewBox={`0 0 ${days.length} 1`} preserveAspectRatio="none" aria-hidden="true">
        <path d={totalTrend(days, ceiling)} fill="none" stroke="currentColor" strokeWidth="2"
          strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
      </svg>
    </>
  );
}

interface Props {
  rows: DailyTraffic[];
  legacyUntil?: string;
  // 代理页在图表上方统一展示所选日期与用量, 选日同时控制下方排行.
  selection?: { date?: string; onChange: (date: string) => void };
}

export function TrafficDaily({ rows, legacyUntil, selection }: Props) {
  const days = chartDays(rows);
  const { ceiling, ticks, peak } = chartScale(days);
  // 采样刷新时按日期找回选中的历史记录. 默认跟随当天, 重置后回到最新记录.
  const [localDate, setSelected] = useState<string>();
  const selected = selection ? selection.date : localDate;
  const last = days.length - 1;
  const index = selected ? days.findIndex(day => day.date === selected) : last;
  const current = index < 0 ? last : index;
  const day = days[current];
  const legacy = legacyUntil && day.date <= legacyUntil;
  // 数据不完整的日期在图上保留缺口, 选中后可查看已确认的用量.
  const bytes = confirmedTraffic(day.state, "upload" in day ? day : null);
  const values = bytes ? [
    { series: "download", name: "下载", value: formatBytes(bytes.download) },
    { series: "upload", name: "上传", value: formatBytes(bytes.upload) },
    { series: "total", name: "合计", value: formatBytes(bytes.download + bytes.upload) },
  ] : [];
  const partial = bytes && day.state === "incomplete";
  const label = [day.state === "ready" ? "" : status[day.state], ...values.map(item => item.name + " " + item.value)]
    .filter(Boolean).join(", ");

  function select(i: number) {
    if (selection) return selection.onChange(days[Math.min(last, Math.max(0, i))].date);
    setSelected(i >= last ? undefined : days[Math.max(0, i)].date);
  }
  function onKeyDown(event: KeyboardEvent) {
    const keys: Record<string, number> = {
      ArrowLeft: current - 1, ArrowDown: current - 1, ArrowRight: current + 1, ArrowUp: current + 1,
      Home: 0, End: last,
    };
    if (keys[event.key] === undefined) return;
    event.preventDefault();
    select(keys[event.key]);
  }
  // 整个绘图区都能选日, 小屏查看 90 天时可横向拖动, 再用前后按钮微调.
  function pick(event: PointerEvent<HTMLDivElement>) {
    if (!event.isPrimary) return;
    if (selection) {
      if (event.type === "pointerdown") event.currentTarget.setPointerCapture(event.pointerId);
      else if (!event.currentTarget.hasPointerCapture(event.pointerId)) return;
    }
    const { left, width } = event.currentTarget.getBoundingClientRect();
    select(Math.floor((event.clientX - left) / width * days.length));
  }

  return (
    <section className="traffic-daily">
      {!selection && <div className="traffic-day-heading">
        <h3 className="font-semibold">{legacy ? "旧周期流量" : "每日流量"}</h3>
        {partial && <span className="text-xs text-muted">已确认部分</span>}
        <div className="traffic-day-picker">
          <Button size="sm" variant="ghost" isIconOnly aria-label="前一天" isDisabled={current === 0}
            onPress={() => select(current - 1)}><Icon name="chevron" /></Button>
          <time dateTime={day.date}>{day.date}</time>
          <Button size="sm" variant="ghost" isIconOnly aria-label="后一天" isDisabled={current === last}
            onPress={() => select(current + 1)}><Icon name="chevron" /></Button>
        </div>
        <dl className="traffic-legend" aria-live="polite" aria-atomic="true">
          {values.map(({ name, series, value }) => (
            <div key={series}>
              <dt data-series={series}>{series !== "total" && <Icon name="arrow" />}{name}</dt>
              <dd>{value}</dd>
            </div>
          ))}
          {!bytes && <div><dt className="traffic-gap"><span className="sr-only">状态</span></dt><dd>{label}</dd></div>}
        </dl>
      </div>}
      <div className="traffic-chart">
        <div className="traffic-scale" aria-hidden="true">
          {ticks.map((tick, i) => <span key={i}>{tick}</span>)}
        </div>
        <div className="traffic-plot" role="slider" tabIndex={0} aria-label="每日流量"
          aria-valuemin={1} aria-valuemax={days.length} aria-valuenow={current + 1}
          aria-valuetext={selection && !selected ? "整个时段, 按方向键选日" : day.date + (legacy ? ", 旧周期, " : ", ") + label}
          onKeyDown={onKeyDown}
          onPointerDown={pick} onPointerMove={pick}>
          <TrafficBars days={days} ceiling={ceiling} current={selection && (!selected || index < 0) ? -1 : current} />
          {!peak && days.every(item => item.state === "ready") && <span className="traffic-zero">暂无流量</span>}
        </div>
        <ChartDates days={days} limit={7} />
        <ChartDates days={days} limit={4} />
      </div>
    </section>
  );
}
