import { useId, useState, type KeyboardEvent, type PointerEvent } from "react";
import type { DnsStats } from "../api/dnsStats";
import { firstTrafficDate } from "../api/traffic";
import { DayPicker } from "../components/DayPicker";
import { dateTicks } from "../devices/trafficChart";
import { format, scale, tick, type Metric } from "./metrics";

type Segment = { x: number; y: number }[];

// SVG 只负责线和填充, 坐标文字和单点用 CSS 保持正常宽高比. 断档两侧分别闭合填充区域.
function Line({ values, peak, active }: { values: (number | undefined)[]; peak: number; active: number }) {
  const id = useId();
  const x = (i: number) => 100 * i / (values.length - 1);
  const y = (n: number) => 100 - n / peak * 100;
  const segments: Segment[] = [];
  let current: Segment = [];
  values.forEach((v, i) => {
    if (v === undefined) { current = []; return; }
    if (!current.length) segments.push(current);
    current.push({ x: x(i), y: y(v) });
  });
  const value = values[active];
  return (
    <>
      <svg className="absolute inset-0 size-full overflow-visible" viewBox="0 0 100 100" preserveAspectRatio="none">
        <defs>
          <linearGradient id={id} x1="0" x2="0" y1="0" y2="1">
            <stop stopColor="currentColor" stopOpacity=".16" />
            <stop offset="1" stopColor="currentColor" stopOpacity=".01" />
          </linearGradient>
        </defs>
        {segments.map((group, i) => {
          const path = "M" + group.map(({ x, y }) => x + " " + y).join("L");
          return group.length === 1 ? null : (
            <g key={i}>
              <path d={path + "V100H" + group[0].x + "Z"} fill={"url(#" + id + ")"} />
              <path d={path} stroke="currentColor" strokeWidth="2" strokeLinejoin="round" strokeLinecap="round"
                fill="none" vectorEffect="non-scaling-stroke" />
            </g>
          );
        })}
      </svg>
      {segments.flatMap(s => values.length <= 14 || s.length === 1 ? s : []).map(p => (
        <i key={p.x} className="dns-dot" style={{ left: p.x + "%", top: p.y + "%" }} />
      ))}
      {value !== undefined && <i className="dns-dot dns-current" style={{ left: x(active) + "%", top: y(value) + "%" }} />}
    </>
  );
}

function Dates({ dates, count }: { dates: string[]; count: number }) {
  return (
    <div className="dns-dates" aria-hidden="true">
      {dateTicks(dates.length, count).map(i => (
        <span key={i} style={{ left: 100 * i / (dates.length - 1) + "%" }}>{dates[i].slice(5)}</span>
      ))}
    </div>
  );
}

export function Trend({ report: { points, start }, metrics }: { report: DnsStats; metrics: Metric[] }) {
  const [selected, setSelected] = useState<number>();
  const data = metrics.map(m => points.map(p => p[m.group] ? m.value(p) : undefined));
  const ticks = scale(Math.max(...data.flat().map(n => n ?? 0)), metrics[0].unit);
  const end = points.length - 1;
  const index = points.findIndex(p => p.at === selected);
  // 横轴沿用路由器的自然日, 在其它时区查看也显示同一个日期.
  const dates = points.map((_, i) => firstTrafficDate(start, points.length - i));
  const active = index >= 0 ? index : end;
  const label = dates[active];
  const values = metrics.map((m, i) => m.name + " " + format(data[i][active], m.unit));
  const color = (m: Metric) => m.secondary ? "text-danger" : "text-accent";

  function select(i: number) {
    setSelected(i >= end ? undefined : points[Math.max(0, i)].at);
  }
  function key(event: KeyboardEvent) {
    const keys: Record<string, number> = { ArrowLeft: active - 1, ArrowDown: active - 1, ArrowUp: active + 1,
      ArrowRight: active + 1, Home: 0, End: end, Escape: end };
    if (!Object.hasOwn(keys, event.key)) return;
    event.preventDefault();
    if (event.key === "Escape") setSelected(undefined);
    else select(keys[event.key]);
  }
  function pick(event: PointerEvent<HTMLDivElement>) {
    if (!event.isPrimary) return;
    const plot = event.currentTarget;
    if (event.type === "pointerdown") plot.setPointerCapture(event.pointerId);
    else if (event.pointerType !== "mouse" && !plot.hasPointerCapture(event.pointerId)) return;
    const box = plot.getBoundingClientRect();
    select(Math.round((event.clientX - box.left) / box.width * end));
  }

  return (
    <div className="dns-trend">
      <div className="dns-readout">
        <DayPicker date={label} index={active} last={end} select={select} />
        {metrics.map((m, i) => <span className={color(m)} key={m.name}>{values[i]}</span>)}
      </div>
      <div className="dns-chart">
        <div className="dns-axis" aria-hidden="true">
          {ticks.map((n, i) => <span key={n}>{tick(n)}{!i && " " + metrics[0].unit}</span>)}
        </div>
        <div className="dns-plot" role="slider" tabIndex={0} aria-label={metrics[0].name + "趋势"}
          aria-valuemin={1} aria-valuemax={points.length} aria-valuenow={active + 1} aria-valuetext={[label, ...values].join(", ")}
          onPointerDown={pick} onPointerMove={pick} onKeyDown={key}>
          <div aria-hidden="true">
            {ticks.map(n => <i key={n} className="dns-grid" style={{ bottom: 100 * n / ticks[0] + "%" }} />)}
            <i className="dns-marker" style={{ left: 100 * active / end + "%" }} />
            {metrics.map((m, i) => (
              <div key={m.name} className={color(m)}><Line values={data[i]} peak={ticks[0]} active={active} /></div>
            ))}
          </div>
        </div>
        <Dates dates={dates} count={7} />
        <Dates dates={dates} count={3} />
      </div>
      <p className="text-xs text-muted">
        {points.some(p => !p[metrics[0].group]) && "空白处缺少采样. "}点选或横向滑动图表查看单日明细
      </p>
    </div>
  );
}
