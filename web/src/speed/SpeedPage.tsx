import { Button, Card, Chip, Meter, Spinner } from "@heroui/react";
import type { SpeedProgress } from "../api/speed";
import { Icon } from "../components/Icon";
import { displayValue } from "./dial";
import { SpeedDial } from "./SpeedDial";
import { SpeedRoute } from "./SpeedRoute";
import { SpeedTrend } from "./SpeedTrend";
import { useSpeedTest } from "./useSpeedTest";

const metrics = [
  { id: "download", title: "下载带宽", icon: "download", unit: "Mbps" },
  { id: "upload", title: "上传带宽", icon: "upload", unit: "Mbps" },
  { id: "latency", title: "往返延迟", icon: "clock", unit: "ms" },
  { id: "jitter", title: "延迟波动", icon: "activity", unit: "ms" },
] as const;

const status = {
  idle: "准备就绪", latency: "正在测量延迟和波动", download: "正在测试下载", upload: "正在测试上传",
  done: "测速完成", stopped: "测速已停止", failed: "测速失败",
};

function SpeedMetrics({ progress }: { progress: SpeedProgress }) {
  return (
    <dl className="speed-metrics" aria-label="测速结果">
      {metrics.map(({ id, title, icon, unit }) => (
        <div key={id} data-metric={id}>
          <dt><Icon name={icon} />{title}</dt>
          <dd data-empty={progress[id] === null}>
            <strong>{displayValue(progress[id])}</strong>
            <span>{unit}</span>
          </dd>
        </div>
      ))}
    </dl>
  );
}

export function SpeedPage({ hostname, onChange }: { hostname: string; onChange: (session: null) => void }) {
  const { state, current, samples, seconds, error, start, stop } = useSpeedTest(onChange);
  const running = state === "running";
  const phase = running ? current.phase : state;
  const percent = Math.round(current.progress * 100);
  const color = state === "failed" ? "danger" : state === "done" ? "success" : running ? "accent" : "default";
  const hint = state === "done" ? `本次测速用时 ${seconds.toFixed(1)} 秒`
    : state === "stopped" && current.latency !== null ? "已保留停止前的测量值" : "测试期间会短暂占用局域网带宽";

  return (
    <div className="speed-page" data-phase={phase}>
      <Card className="speed-card">
        <Card.Header>
          <Card.Title><Icon name="lan" />局域网测速</Card.Title>
          <div role="status">
            <Chip color={color} variant="secondary">
              {running ? <Spinner size="sm" aria-hidden /> : state === "done" ? <Icon name="check" />
                : <span className="size-1.5 rounded-full bg-current" />}
              <Chip.Label>{status[phase]}</Chip.Label>
            </Chip>
          </div>
        </Card.Header>
        <div className="speed-stage">
          <SpeedRoute hostname={hostname} />
          <SpeedDial progress={current} samples={samples}>
            <Button size="lg" variant={running ? "danger-soft" : "primary"} onPress={running ? stop : start}>
              <Icon name={running ? "stop" : state === "idle" ? "play" : "refresh"} />
              {running ? "停止测速" : state === "idle" ? "开始测速" : "重新测速"}
            </Button>
          </SpeedDial>
        </div>
        <Card.Footer>
          {running ? (
            <Meter value={percent} maxValue={100} aria-label="测速进度" size="sm">
              <Meter.Track><Meter.Fill /></Meter.Track>
              <Meter.Output>{percent}%</Meter.Output>
            </Meter>
          ) : error ? <p role="alert" className="text-danger">{error}</p> : <p>{hint}</p>}
        </Card.Footer>
      </Card>
      <Card className="speed-results">
        <SpeedMetrics progress={current} />
        {samples.length > 0 && <SpeedTrend samples={samples} />}
      </Card>
    </div>
  );
}
