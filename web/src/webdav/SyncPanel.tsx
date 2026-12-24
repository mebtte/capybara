import { Link, Spinner } from "@heroui/react";
import type { ReactNode } from "react";
import { Icon } from "../components/Icon";
import { syncTime } from "./plan";
import { RunButton } from "./SyncActions";
import { SyncIssues } from "./SyncIssues";
import { useSync, type Sync, type SyncProps } from "./useSync";

export function SyncPanel(props: SyncProps) {
  const sync = useSync(props);
  return <SyncShortcut sync={sync} />;
}

// 业务页面保留立即执行与异常处理. 任务列表额外提供远程预览和恢复.
export function SyncShortcut({ sync, children }: { sync: Sync; children?: ReactNode }) {
  const { status, resource, label, loadError } = sync;
  return (
    <section className="flex flex-col gap-2 border-t border-separator pt-3 text-sm wrap-anywhere"
      aria-label={resource === "tasks" ? "WebDAV 自动备份" : "WebDAV 同步"}>
      {status ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="flex items-center gap-2 text-muted"><Icon name="cloud" />{resource === "outlets" && "订阅与分组 · "}上次{label}</span>
            {syncTime(status.lastAt, status.timezone)}
          </div>
          <div className="sync-actions">
            {status.configured ? (
              <>
                <RunButton sync={sync} />
                {children}
                <Link href={"#sync?task=" + resource}>更多配置<Icon name="chevron" /></Link>
              </>
            ) : <Link href="#sync?task=webdav">配置 WebDAV<Icon name="chevron" /></Link>}
          </div>
        </div>
      ) : !loadError && <Spinner size="sm" aria-label={"正在读取 WebDAV " + label + "状态"} />}
      <SyncIssues sync={sync} compact />
    </section>
  );
}
