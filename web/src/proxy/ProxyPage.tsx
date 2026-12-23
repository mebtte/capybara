import { Button, Spinner } from "@heroui/react";
import { useState } from "react";
import type { ProxyPage as Page } from "../components/navigation";
import { Groups } from "./Groups";
import { KernelUpdateDialog } from "./KernelUpdateDialog";
import { isKernelTask } from "./KernelProgress";
import { ProxyOverview } from "./ProxyOverview";
import { Rules } from "./Rules";
import { Subscriptions } from "./Subscriptions";
import { useProxy, type SessionChange } from "./useProxy";

const views = {
  "proxy-subscriptions": Subscriptions,
  "proxy-groups": Groups,
  "proxy-rules": Rules,
};

export function ProxyPage({ page, onChange }: { page: Page; onChange: SessionChange }) {
  const { panel, error, retry } = useProxy(onChange, page === "proxy" ? 5000 : 30000);
  const [updateOpen, setUpdateOpen] = useState(false);
  const View = page === "proxy" ? null : views[page];
  const task = panel?.state.task;
  const kernelTask = task && isKernelTask(task);
  const actionPage = task?.action === "refresh-rules" ? "proxy-rules"
    : task?.action === "test" || task?.action === "refresh" ? "proxy-subscriptions" : "proxy";
  const alert = error && (
    <div role="alert" className="proxy-line text-danger">
      {error}
      <Button variant="secondary" size="sm" onPress={() => { panel?.clearError(); retry(); }}>重新加载</Button>
    </div>
  );
  return (
    <div className="system-stack proxy-page">
      {updateOpen && panel ? (
        <KernelUpdateDialog panel={panel} alert={alert} close={() => { panel.clearError(); setUpdateOpen(false); }} />
      ) : alert}
      {task?.state === "running" && !kernelTask && (
        <div role="status" className="proxy-line"><Spinner size="sm" />{task.progress || "正在处理, 完成后自动刷新"}</div>
      )}
      {task?.state === "failed" && !kernelTask && actionPage === page && (
        <p role="alert" className="text-danger">{task.reason || "代理任务失败, 请重试"}</p>
      )}
      {!panel && !error && <Spinner className="mx-auto my-10" />}
      {View ? panel && <View panel={panel} />
        : <ProxyOverview panel={panel} pending={!panel && !error} onChange={onChange}
            openUpdate={() => { panel?.clearError(); setUpdateOpen(true); }} />}
    </div>
  );
}
