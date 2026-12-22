import { Button, Spinner } from "@heroui/react";
import type { ProxyPage as Page } from "../components/navigation";
import { Groups } from "./Groups";
import { isKernelInstall } from "./KernelProgress";
import { ProxyOverview } from "./ProxyOverview";
import { Rules } from "./Rules";
import { Subscriptions } from "./Subscriptions";
import { useProxy, type SessionChange } from "./useProxy";

const views = {
  proxy: ProxyOverview,
  "proxy-subscriptions": Subscriptions,
  "proxy-groups": Groups,
  "proxy-rules": Rules,
};

export function ProxyPage({ page, onChange }: { page: Page; onChange: SessionChange }) {
  const { panel, error, retry } = useProxy(onChange, page === "proxy" ? 5000 : 30000);
  const View = views[page];
  const task = panel?.state.task;
  const showInKernelCard = task && page === "proxy" && (isKernelInstall(task) || task.action === "check-update");
  const actionPage = task?.action === "refresh-rules" ? "proxy-rules"
    : task?.action === "test" || task?.action === "refresh" ? "proxy-subscriptions" : "proxy";
  return (
    <div className="system-stack proxy-page">
      {error && (
        <div role="alert" className="proxy-line text-danger">
          {error}
          <Button variant="secondary" size="sm" onPress={() => { panel?.clearError(); retry(); }}>重新加载</Button>
        </div>
      )}
      {task?.state === "running" && !showInKernelCard && (
        <div role="status" className="proxy-line"><Spinner size="sm" />{task.progress || "正在处理, 完成后自动刷新"}</div>
      )}
      {task?.state === "failed" && !showInKernelCard && actionPage === page && (
        <p role="alert" className="text-danger">{task.reason || "代理任务失败, 请重试"}</p>
      )}
      {panel ? <View panel={panel} /> : !error && <Spinner className="mx-auto my-10" />}
    </div>
  );
}
