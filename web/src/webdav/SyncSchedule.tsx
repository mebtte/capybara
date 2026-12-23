import { Button } from "@heroui/react";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { date } from "../format";
import type { useSync } from "./useSync";

export function SyncSchedule({ sync, label }: { sync: ReturnType<typeof useSync>; label: "同步" | "备份" }) {
  const { status, submit, sending, locked } = sync;
  if (!status) return null;
  const { enabled, configured, lastAt, nextAt, cron } = status;
  const cronMessage = {
    missing: "请检查 OpenWrt 的 cron 服务和卡皮巴拉程序是否已安装.",
    stopped: "cron 未运行或已关闭开机自启.",
    conflict: <>计划已被修改, 请核对 /etc/crontabs/root 中的 WebDAV {label}任务.</>,
    pending: <>{label}计划待恢复, 可在<a href="#settings" className="text-accent underline underline-offset-2">设置</a>中查看进度.</>,
  };
  return (
    <>
      {enabled && (
        <dl className="flex flex-wrap gap-x-6 gap-y-1">
          <div className="flex gap-2"><dt className="text-muted">上次{label}</dt><dd>{date(lastAt)}</dd></div>
          <div className="flex gap-2"><dt className="text-muted">下次{label}</dt><dd>{date(nextAt)}</dd></div>
        </dl>
      )}
      {cron && (configured || enabled) && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-muted">{cronMessage[cron]}{cron === "stopped" && !enabled && <> 开启{label}时会启动 cron 并设置开机自启.</>}</p>
          {cron === "stopped" && enabled && <ServiceSetupButton size="sm" variant="secondary" busy={sending === "repair"}
            isDisabled={locked} action="启动并启用 cron" onPress={() => submit("repair", status)} />}
          {(cron === "missing" || cron === "conflict") &&
            <Button size="sm" variant="secondary" isDisabled={locked} onPress={sync.retry}>重新检查</Button>}
        </div>
      )}
    </>
  );
}
