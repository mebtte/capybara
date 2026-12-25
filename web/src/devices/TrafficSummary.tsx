import { Button, ButtonGroup, Chip, Spinner } from "@heroui/react";
import type { ReactNode } from "react";
import { confirmedTraffic, formatBytes, type TrafficHistory } from "../api/traffic";
import { SingleChoiceMenu } from "../components/SingleChoiceMenu";
import { useMobileLayout } from "../hooks/useMobileLayout";
import { TrafficDaily } from "./TrafficDaily";
import { periods, trafficCaption, trafficPeriod } from "./trafficPeriods";

interface Props {
  data: TrafficHistory;
  title: ReactNode;
  selected: number;
  onSelect: (index: number) => void;
  action?: ReactNode;
  includePartial?: boolean;
}

export function TrafficRange({ selected, onSelect, options = periods, disabled = false }: Pick<Props, "selected" | "onSelect"> & {
  options?: readonly { name: string }[];
  disabled?: boolean;
}) {
  const mobile = useMobileLayout();
  if (mobile) return (
    <SingleChoiceMenu label="统计范围" options={options.map(({ name }, value) => ({ value, name }))}
      value={selected} onChange={onSelect} disabled={disabled} className="traffic-range-menu-button" />
  );
  return (
    <ButtonGroup size="sm" aria-label="统计范围" className="traffic-range">
      {options.map(({ name }, i) => (
        <Button key={name} isDisabled={disabled} variant={i === selected ? "primary" : "secondary"}
          aria-pressed={i === selected} onPress={() => onSelect(i)}>{name}</Button>
      ))}
    </ButtonGroup>
  );
}

// WAN, 设备和 WiFi 使用相同的时间范围和图表. 旧周期日值仅供查阅, 汇总以服务端返回的统计口径为准.
export function TrafficSummary({ data, title, selected, onSelect, action, includePartial = false }: Props) {
  const { options, index, daily, legacyUntil } = trafficPeriod(data, selected);
  const state = data.states[index];
  const value = confirmedTraffic(state, data.totals[index], includePartial);
  function incompleteReason() {
    if (value) return "仅展示已确认的用量";
    if (daily.some(day => day.state === "unavailable")) return "部分日期缺少旧版每日明细";
    return data.start.slice(11, 19) === "00:00:00" ? "缺少零点快照或部分时段的记录" : "将自动重试";
  }
  return (
    <>
      <div className="traffic-section traffic-totals">
        <div className="traffic-heading">
          {title}
          <TrafficRange options={options} selected={index} onSelect={onSelect} />
        </div>
        <dl className="traffic-values">
          <div><dt>下载</dt><dd>{value ? formatBytes(value.download) : "—"}</dd></div>
          <div><dt>上传</dt><dd>{value ? formatBytes(value.upload) : "—"}</dd></div>
          <div><dt>合计</dt><dd>{value ? formatBytes(value.upload + value.download) : "—"}</dd></div>
        </dl>
        <div className="traffic-footer">
          <div className="traffic-caption">
            {state === "loading" && <><Spinner size="sm" />正在读取历史流量</>}
            {state === "incomplete" && <>
              <Chip color="warning" size="sm" variant="soft">数据不完整</Chip>
              {incompleteReason()}
            </>}
            {state === "ready" && trafficCaption(data, index)}
          </div>
          {action}
        </div>
        {legacyUntil && <p className="col-span-full mt-1 text-xs text-muted">
          截至 {legacyUntil} 的旧周期记录仅供逐日查看.
        </p>}
      </div>
      {index > 0 && daily.length > 0 && <TrafficDaily key={index} rows={daily} legacyUntil={legacyUntil} />}
    </>
  );
}
