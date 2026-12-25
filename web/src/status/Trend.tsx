import { memo, type KeyboardEvent, type PointerEvent } from "react";
import { historySeconds, type Point } from "./history";
import { chartHeight, chartWidth, seriesLines, xPosition, yPosition, type Series } from "./plot";

const clock = new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });

interface Props {
  points: readonly Point[];
  end: number;
  series: readonly Series[];
  label: string;
  bottom?: number;
  top?: number;
  maxGap?: number;
  axis?: (value: number) => string;
  selected?: Point;
  onSelect?: (point?: Point) => void;
}

export const Trend = memo(function Trend({
  points, end, series, label, bottom = 0, top = 100, maxGap = 90,
  axis = value => value + "%", selected, onSelect,
}: Props) {
  const ticks = [top, (top + bottom) / 2, bottom];
  const lines = series.map(item => seriesLines(points, item, end, bottom, top, maxGap));
  const selection = selected && xPosition(selected.time, end);
  const hasSelection = selection !== undefined && selection >= 0 && selection <= chartWidth;
  const empty = lines.every(line => !line.length);
  const drawing = (
    <svg className="status-trend" viewBox={`0 0 ${chartWidth} ${chartHeight}`} preserveAspectRatio="none" aria-hidden="true">
      {ticks.map(value => {
        const y = yPosition(value, bottom, top);
        return <path key={value} d={`M0 ${y}H${chartWidth}`} stroke="var(--separator)" strokeDasharray="3 4"
          vectorEffect="non-scaling-stroke" />;
      })}
      {hasSelection && <line x1={selection} x2={selection} y1={1} y2={chartHeight - 1}
        stroke="var(--muted)" strokeDasharray="3 3" vectorEffect="non-scaling-stroke" />}
      {series.map((item, index) => (
        <g key={item.key} data-series={item.key} style={{ color: item.color }}>
          {lines[index].map((line, i) => (
            <g key={i}>
              <path d={line.path} stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round"
                strokeDasharray={item.dash} vectorEffect="non-scaling-stroke" fill="none" />
              {line.count === 1 && <circle cx={line.x} cy={line.y} r="1" fill="currentColor"
                stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />}
            </g>
          ))}
          {hasSelection && selected && item.value(selected) !== undefined && (
            <circle cx={selection} cy={yPosition(item.value(selected)!, bottom, top)} r="2"
              fill="currentColor" />
          )}
        </g>
      ))}
    </svg>
  );

  function locate(event: PointerEvent<HTMLButtonElement>) {
    if (!onSelect || !points.length) return;
    const rect = event.currentTarget.getBoundingClientRect();
    const time = end - historySeconds * (1 - (event.clientX - rect.left) / rect.width);
    const closest = points.reduce((best, point) => Math.abs(point.time - time) < Math.abs(best.time - time) ? point : best);
    onSelect(Math.abs(closest.time - time) <= maxGap ? closest : undefined);
  }

  function navigate(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.key === "Escape") onSelect?.();
    if (!onSelect || !points.length || (event.key !== "ArrowRight" && event.key !== "ArrowLeft")) return;
    event.preventDefault();
    const index = selected ? points.indexOf(selected) : points.length - 1;
    const next = event.key === "ArrowRight" ? index + 1 : index - 1;
    onSelect(points[Math.min(points.length - 1, Math.max(next, 0))]);
  }

  return (
    <div className="status-chart" role={onSelect ? undefined : "img"} aria-label={onSelect ? undefined : label}>
      <div className="status-chart-axis" aria-hidden="true">{ticks.map(tick => <span key={tick}>{axis(tick)}</span>)}</div>
      {onSelect && !empty ? (
        <button className="status-chart-plot" type="button" aria-label={label}
          onPointerMove={event => { if (event.pointerType === "mouse") locate(event); }}
          onPointerDown={locate} onPointerLeave={event => { if (event.pointerType === "mouse") onSelect(); }}
          onKeyDown={navigate} onBlur={() => onSelect()}>
          {drawing}
        </button>
      ) : <div className="status-chart-plot">{drawing}{empty && (
        <span className="status-chart-empty">{series.length ? "暂无历史数据" : "点击传感器显示曲线"}</span>
      )}</div>}
      {end > 0 && <div className="status-chart-time" aria-hidden="true">
        <span>{clock.format((end - historySeconds) * 1000)}</span>
        <span>{clock.format((end - historySeconds / 2) * 1000)}</span>
        <span>{clock.format(end * 1000)}</span>
      </div>}
    </div>
  );
});
