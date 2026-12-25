import { Card, Meter } from "@heroui/react";
import type { Session } from "../api/session";
import { Icon } from "../components/Icon";
import { capacity, clockDuration } from "../format";

function DiskUsage({ disk }: { disk: Session["system"]["disk"] }) {
  if (!disk || !Number.isFinite(disk.total) || !Number.isFinite(disk.used)
    || disk.total <= 0 || disk.used < 0 || disk.used > disk.total) {
    return <div className="resource-heading"><span>硬盘使用率</span><span>暂不可用</span></div>;
  }
  return (
    <Meter value={disk.used} maxValue={disk.total} aria-label="硬盘使用率"
      color={disk.used / disk.total >= 0.9 ? "danger" : "accent"}>
      <div className="resource-heading">
        <span>硬盘使用率 <Meter.Output /></span>
        <span>{capacity(disk.used)} / {capacity(disk.total)}</span>
      </div>
      <Meter.Track><Meter.Fill /></Meter.Track>
    </Meter>
  );
}

export function SystemCard({ system }: { system: Session["system"] }) {
  return (
    <Card className="status-card">
      <Card.Title><Icon name="router" />系统信息</Card.Title>
      <dl className="details">
        <div><dt>设备名</dt><dd>{system.hostname}</dd></div>
        <div><dt>运行时间</dt><dd>{clockDuration(system.uptime)}</dd></div>
        <div><dt>设备型号</dt><dd>{system.model || "未知"}</dd></div>
        <div><dt>固件版本</dt><dd>OpenWrt {system.version}</dd></div>
        <div><dt>内核版本</dt><dd>{system.kernel || "未知"}</dd></div>
        <div><dt>目标平台</dt><dd>{system.target || "未知"}</dd></div>
      </dl>
      <div className="status-footer"><DiskUsage disk={system.disk} /></div>
    </Card>
  );
}
