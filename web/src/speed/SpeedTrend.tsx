import { useId } from "react";
import type { BandwidthSample } from "../api/speed";
import { displayValue } from "./dial";
import { speedTrend } from "./trend";

const labels = { download: "下载", upload: "上传" };

export function SpeedTrend({ samples }: { samples: BandwidthSample[] }) {
  const id = useId();
  const { lines, ticks, times, duration } = speedTrend(samples);
  return (
    <figure className="speed-trend">
      <figcaption>
        <h3>平均带宽趋势</h3>
        <span>Mbps</span>
        <div className="speed-legend">
          {lines.map(({ direction, min, max }) => (
            <span key={direction} data-direction={direction}>
              {labels[direction]}
              <span className="sr-only">{displayValue(min)}{max > min && " 至 " + displayValue(max)} Mbps</span>
            </span>
          ))}
        </div>
      </figcaption>
      <div className="speed-chart" aria-hidden="true">
        <div className="speed-trend-scale">
          {ticks.map(tick => <span key={tick}>{tick}</span>)}
        </div>
        <svg>
          {lines.map(({ direction, points }) => {
            const fill = id + direction;
            const path = "M" + points.map(({ x, y }) => x + " " + y).join("L");
            const last = points.at(-1)!;
            return (
              <g data-direction={direction} key={direction}>
                {points.length > 1 && (
                  <svg viewBox="0 0 100 100" preserveAspectRatio="none">
                    <linearGradient id={fill} x2="0" y2="1">
                      <stop stopColor="currentColor" stopOpacity=".16" />
                      <stop offset="1" stopColor="currentColor" stopOpacity=".01" />
                    </linearGradient>
                    <path d={path + "V100H" + points[0].x + "Z"} fill={`url(#${fill})`} />
                    <path data-speed-line={direction} d={path} fill="none" stroke="currentColor" strokeWidth="2"
                      strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
                  </svg>
                )}
                <circle cx={last.x + "%"} cy={last.y + "%"} r="4" fill="currentColor" stroke="var(--surface)" strokeWidth="1.5" />
              </g>
            );
          })}
        </svg>
        <div className="speed-times">
          {times.map(time => <span key={time} style={{ left: time * 1000 / duration * 100 + "%" }}>{time} 秒</span>)}
        </div>
      </div>
    </figure>
  );
}
