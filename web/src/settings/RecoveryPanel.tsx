import { Button, Card } from "@heroui/react";
import type { RecoveryTask } from "../api/recovery";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { migrationHint } from "./migrationHint";
import { useRecovery } from "./useRecovery";

const names = {
  wifi: "WiFi", timezone: "系统时区",
  "device-hostname": "连接设备主机名",
  "device-ip": "设备固定 IP",
  "device-cleanup": "设备清理",
  limits: "设备限速", reboot: "重启计划迁移", archive: "流量归档", update: "更新清理",
  installation: "安装目录迁移",
  tasks: "定时任务",
  proxy: "代理服务",
  "rules-sync": "WebDAV 同步与备份",
  doh: "加密 DNS",
  "dns-rules": "域名规则",
  "status-history": "状态历史采样",
};

function description({ id, state, reason, path }: RecoveryTask) {
  if (id === "device-cleanup") {
    if (state === "blocked") return "设备清理已暂停, 请核对设备状态, DHCP 和限速配置后重新检查.";
    return state === "running" ? "正在核对设备状态并清理连接记录和配置." : "设备连接记录和配置仍待清理.";
  }
  if (id === "installation") {
    if (state === "blocked") return `已暂停迁移. ${migrationHint(reason, path)}`;
    return state === "running" ? "正在将卡皮巴拉文件迁移到 /opt/capybara." : "卡皮巴拉文件仍待迁移到 /opt/capybara.";
  }
  if (id === "reboot" && state === "blocked") return "重启计划迁移已暂停, 请核对 cron 中的卡皮巴拉重启任务后重新检查.";
  if (id === "tasks" && state === "blocked") return "请核对任务文件和 cron 中的卡皮巴拉任务, 再重新检查.";
  if (id === "status-history" && state === "blocked") return "请核对 cron 服务和卡皮巴拉的状态采样任务, 再重新检查.";
  if (id === "rules-sync" && state === "blocked") return "请核对 WebDAV 配置和 cron 中的同步与备份计划, 再重新检查.";
  if (id === "device-ip" && state === "blocked") return "请核对 OpenWrt 的 DHCP 静态租约和固定 IP 恢复记录, 再重新检查.";
  if (id === "device-hostname" && state === "blocked") return "请核对 OpenWrt 中待应用的 DHCP 配置和主机名恢复记录, 再重新检查.";
  if (id === "update" && state === "blocked") return "更新文件或恢复记录已变化, 已暂停清理. 请核对数据库快照和临时文件后重新检查.";
  if (state === "blocked") return "配置可能经过手动修改, 或恢复记录已损坏. 请查看日志并核对配置后重新检查.";
  if (id === "update") return state === "running" ? "正在清理更新后的数据库快照和临时文件." : "更新后的数据库快照和临时文件仍待清理.";
  if (state === "running") return "正在核对并恢复配置.";
  switch (id) {
    case "wifi": return "无线网络配置尚未完成, 请查看 WiFi 日志.";
    case "dns-rules": return "域名规则与 DNS 服务状态仍待核对.";
    case "doh": return "正在核对 DNS 上游和加密 DNS 服务配置.";
    case "proxy": return "代理配置仍待核对, 可在代理概览查看服务状态.";
    case "rules-sync": return "WebDAV 配置, 同步计划和备份计划仍待恢复.";
    case "timezone": return "时区或定时任务服务仍待恢复.";
    case "limits": return "限速规则尚未确认生效.";
    case "device-hostname": return "正在等待确认 DHCP 主机名配置和 DNS 服务状态.";
    case "device-ip": return "正在等待确认固定 IP 绑定和 DHCP 服务状态.";
    case "reboot": return "旧重启计划仍待迁移到定时任务, 请检查 cron 服务和 ubus 命令.";
    case "tasks": return "任务文件和运行计划仍待恢复.";
    case "archive": return "每日流量归档计划暂时无法启用, 可在设备详情查看原因.";
    case "status-history": return "状态历史采样计划仍待恢复.";
  }
}

export function RecoveryPanel({ onChange }: { onChange: (session: null) => void }) {
  const { tasks, loadError, reload, sending, retry, failure } = useRecovery(onChange);
  if (!tasks.length && !loadError) return null;
  return (
    <Card className="system-settings">
      <div className="flex flex-col gap-1 pt-4 pb-2">
        <Card.Title><Icon name="activity" />系统恢复</Card.Title>
        {tasks.some(task => task.state === "waiting") && (
          <p className="text-sm text-muted">系统会自动重试, 间隔从 5 秒逐步增加至 60 秒.</p>
        )}
      </div>
      {loadError && (
        <div className="flex flex-wrap items-center justify-between gap-3 py-3">
          <p className="text-sm text-danger" role="alert">{loadError}</p>
          <Button size="sm" variant="secondary" onPress={reload}>重新加载</Button>
        </div>
      )}
      {tasks.map(task => (
        <div key={task.id} className="system-row">
          <strong className="text-sm font-medium">{names[task.id]}</strong>
          <p className="flex flex-col gap-1 text-sm text-muted">
            {description(task)}
            {failure?.id === task.id && <span role="alert" className="text-danger">{failure.text}</span>}
          </p>
          <ServiceSetupButton size="sm" variant="secondary" isDisabled={!!sending || !!loadError}
            busy={task.state === "running" || sending === task.id} onPress={() => retry(task)}
            action={task.state === "blocked" ? "重新检查" : "立即重试"} />
        </div>
      ))}
    </Card>
  );
}
