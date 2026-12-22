import { useId, type ReactNode } from "react";
import type { BandwidthSample, SpeedProgress } from "../api/speed";
import { Icon } from "../components/Icon";
import { dialFraction, dialScale, displayValue } from "./dial";

const sweep = 250;
const radius = 158;
const arc = 2 * Math.PI * radius * sweep / 360;

function angle(fraction: number) {
  return sweep * (fraction - 0.5);
}

// 表盘以正上方为 0 度, 主刻度和圆弧共用角度, 数字保持水平.
function DialTicks({ ticks }: { ticks: number[] }) {
  const count = (ticks.length - 1) * 10;
  return (
    <g className="speed-ticks">
      {Array.from({ length: count + 1 }, (_, i) => (
        <path key={i} transform={`rotate(${angle(i / count)})`} d={i % 10 ? "M0 -143v5" : "M0 -143v11"} />
      ))}
      {ticks.map((value, i) => {
        const radians = angle(i / (ticks.length - 1)) * Math.PI / 180;
        return (
          <text key={value} x={Math.sin(radians) * 112} y={-Math.cos(radians) * 112}
            dominantBaseline="central" textAnchor="middle">
            {value >= 10000 ? value / 1000 + "k" : value}
          </text>
        );
      })}
    </g>
  );
}

interface Props {
  progress: SpeedProgress;
  samples: BandwidthSample[];
  children: ReactNode;
}

export function SpeedDial({ progress, samples, children }: Props) {
  const id = useId();
  const direction = progress.phase === "upload" ? "upload" : "download";
  const value = progress[direction];
  const ticks = dialScale(Math.max(0, ...samples.map(point => point.mbps)));
  const fraction = dialFraction(value ?? 0, ticks);
  const label = value === null ? "0" : displayValue(value);
  return (
    <div className="speed-dial" data-direction={direction}>
      <svg viewBox="-180 -178 360 292" aria-hidden="true">
        <defs>
          <linearGradient id={id} x2="0" y2="1">
            <stop stopColor="currentColor" stopOpacity=".28" />
            <stop offset="1" stopColor="currentColor" stopOpacity=".12" />
          </linearGradient>
        </defs>
        <g fill="none" strokeWidth="14" strokeLinecap="round" transform={`rotate(${angle(0) - 90})`}>
          <circle r={radius} stroke={`url(#${id})`} strokeDasharray={`${arc} 1000`} />
          <circle className="speed-arc" r={radius} stroke="currentColor" strokeDasharray={`${arc} 1000`}
            strokeDashoffset={arc * (1 - fraction)} />
        </g>
        <DialTicks ticks={ticks} />
        <g className="speed-pointer" style={{ transform: `rotate(${angle(fraction)}deg)` }}>
          <circle cy={-radius} r="16" fill="currentColor" fillOpacity=".16" />
          <circle cy={-radius} r="10" fill="currentColor" stroke="var(--surface)" strokeWidth="3" />
        </g>
        <text className="speed-reading" y="1" fontSize={Math.min(68, 280 / label.length)}
          dominantBaseline="central" textAnchor="middle">{label}</text>
        <text className="speed-unit" y="57" textAnchor="middle">Mbps</text>
      </svg>
      <div className="speed-direction" aria-hidden="true">
        {value === null ? <img src="/capybara.svg" alt="" width="36" height="36" /> : (
          <><Icon name={direction} />{direction === "upload" ? "上传" : "下载"}</>
        )}
      </div>
      {children}
    </div>
  );
}
