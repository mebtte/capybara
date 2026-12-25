import { Card, ToggleButton } from "@heroui/react";
import { useMemo, useState, type CSSProperties } from "react";
import { Icon } from "../components/Icon";
import type { Point, StatusHistory, Temperature } from "./history";
import type { Series } from "./plot";
import { TemperaturePicker } from "./TemperaturePicker";
import { Trend } from "./Trend";

const visibilityKey = "capybara.status.temperature.hidden";
const colors = [
  "var(--danger)",
  "var(--success-soft-foreground)",
  "var(--status-temperature-blue)",
  "var(--status-temperature-purple)",
  "var(--status-temperature-amber)",
];

function readHidden(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(visibilityKey) ?? "[]");
    return Array.isArray(saved) ? saved.filter((id): id is string => typeof id === "string") : [];
  } catch {
    return [];
  }
}

const timestamp = new Intl.DateTimeFormat("zh-CN", {
  month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
});
const degrees = (value: number) => value + "°";

export function TemperatureCard({ history, sensors, mobile }: {
  history: StatusHistory;
  sensors: Temperature[];
  mobile: boolean;
}) {
  const [hidden, setHidden] = useState(readHidden);
  const [selected, setSelected] = useState<Point>();
  const samples = useMemo(() => history.points.filter(point => point.temperatures), [history.points]);
  const cursor = selected && samples.includes(selected) ? selected : undefined;
  const items = sensors.map((sensor, index) => {
    const color = colors[index % colors.length];
    return {
      sensor, enabled: !hidden.includes(sensor.id),
      series: { key: sensor.id, color, value: point => point.temperatures?.[sensor.id] } satisfies Series,
    };
  });
  const visible = items.filter(item => item.enabled).map(item => item.series);
  let low = Math.min(...sensors.map(sensor => sensor.celsius));
  let high = Math.max(...sensors.map(sensor => sensor.celsius));
  // 曲线共用温度轴, 切换单条曲线时保持刻度稳定.
  for (const sample of samples) {
    for (const { series } of items) {
      const value = series.value(sample);
      if (value === undefined) continue;
      low = Math.min(low, value);
      high = Math.max(high, value);
    }
  }
  const bottom = Math.floor((low - 1) / 10) * 10;
  const top = Math.ceil((high + 1) / 10) * 10;

  function saveHidden(next: string[]) {
    setHidden(next);
    // 仅存储稳定的传感器标识, 在浏览器禁用存储时仍可切换当前页面.
    try { localStorage.setItem(visibilityKey, JSON.stringify(next)); } catch { /* 保留当前选择 */ }
  }

  const choices = items.map(({ sensor, enabled, series }) => {
    const value = cursor && enabled ? series.value(cursor) : sensor.celsius;
    return { id: sensor.id, name: sensor.name, enabled, color: series.color,
      reading: value === undefined ? "—" : `${Number(value.toFixed(1))}°C` };
  });

  return (
    <Card className="status-card temperature-card" role="region" aria-label="硬件温度">
      <Card.Title>
        <Icon name="thermometer" />硬件温度
        {cursor && <time className="status-note" dateTime={new Date(cursor.time * 1000).toISOString()}>
          {timestamp.format(cursor.time * 1000)}
        </time>}
        {mobile && <TemperaturePicker choices={choices} onChange={visibleIDs => {
          const absent = hidden.filter(id => !sensors.some(sensor => sensor.id === id));
          saveHidden([...absent, ...sensors.filter(sensor => !visibleIDs.has(sensor.id)).map(sensor => sensor.id)]);
        }} />}
      </Card.Title>
      {!mobile && <div className="temperature-sensors" role="group" aria-label="显示温度曲线">
        {choices.map(({ id, name, enabled, color, reading }) => (
          <ToggleButton key={id} size="sm" className="temperature-sensor"
            isSelected={enabled} onChange={next => saveHidden(next ? hidden.filter(item => item !== id) : [...hidden, id])}
            aria-label={name + "温度曲线"}
            style={{ "--sensor-color": color } as CSSProperties}>
            <span className="temperature-label">{name}</span><strong>{reading}</strong>
          </ToggleButton>
        ))}
      </div>}
      <Trend points={samples} end={history.time} series={visible} label="硬件温度趋势"
        bottom={bottom} top={top} maxGap={450} axis={degrees} selected={cursor} onSelect={setSelected} />
    </Card>
  );
}
