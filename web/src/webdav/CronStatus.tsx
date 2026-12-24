import { Button } from "@heroui/react";
import { ServiceSetupButton } from "../components/ServiceSetup";
import type { Sync } from "./useSync";

export function CronStatus({ sync, compact }: { sync: Sync; compact: boolean }) {
  const { status, submit, sending, locked, label } = sync;
  if (!status?.cron || (!status.enabled && (!status.configured || compact && !sync.waiting))) return null;
  const { cron, enabled } = status;
  const messages = {
    missing: "请检查 OpenWrt 的 cron 服务和卡皮巴拉程序是否已安装.",
    stopped: "cron 未运行或已关闭开机自启.",
    conflict: <>计划已被修改, 请核对 /etc/crontabs/root 中的 WebDAV {label}任务.</>,
    pending: <>{label}计划待恢复, 可在<a href="#settings" className="text-accent underline underline-offset-2">设置</a>中查看进度.</>,
  };
  return (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p className="text-muted">{messages[cron]}{cron === "stopped" && !enabled && <> 开启自动{label}时会启动 cron 并设置开机自启.</>}</p>
      {!compact && cron === "stopped" && enabled && <ServiceSetupButton size="sm" variant="secondary" busy={sending === "repair"}
        isDisabled={locked} action="启动并启用 cron" onPress={() => submit("repair", status)} />}
      {!compact && (cron === "missing" || cron === "conflict") &&
        <Button size="sm" variant="secondary" isDisabled={locked} onPress={sync.retry}>重新检查</Button>}
    </div>
  );
}
