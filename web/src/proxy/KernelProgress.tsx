import { Label, ProgressBar } from "@heroui/react";
import type { ProxyService, ProxyState } from "../api/proxy";
import { Icon } from "../components/Icon";
import { capacity } from "../format";

export function isKernelInstall(task: ProxyState["task"]) {
  return task.action === "install" || task.action === "upload" || task.action === "update";
}

export function isKernelUpdate(task: ProxyState["task"]) {
  return task.action === "check-update" || task.action === "update";
}

export function isKernelTask(task: ProxyState["task"]) {
  return isKernelInstall(task) || isKernelUpdate(task) || task.action === "rollback" || task.action === "uninstall";
}

export function updateImpact({ enabled, version }: ProxyService) {
  const change = enabled ? "更新时会重启代理服务, 连接可能短暂中断." : "更新后代理保持停用.";
  return `${change} 更新后可回退到 ${version}.`;
}

export function KernelDownload({ service: { downloadUrl } }: { service: ProxyService }) {
  if (!downloadUrl) return null;
  return (
    <p className="text-muted">可从 GitHub 下载原始压缩包后手动上传.{" "}
      <a className="inline-block max-w-full" href={downloadUrl} target="_blank" rel="noreferrer">
        下载 {downloadUrl.split("/").at(-1)}
      </a>
    </p>
  );
}

export function KernelProgress({ task, service }: Pick<ProxyState, "task" | "service">) {
  const { downloaded } = task;
  // 百分比仅度量压缩包传输. 校验和启用阶段由服务端上报当前步骤.
  const percent = downloaded !== undefined && service.size > 0
    ? Math.floor(downloaded * 100 / service.size) : undefined;
  const label = percent === undefined ? task.progress || "正在安装 Mihomo" : "正在下载内核";
  return (
    <div className="flex flex-col gap-2 rounded-xl bg-accent-soft p-3 sm:p-4">
      <ProgressBar size="lg" className="items-center gap-2" value={percent} isIndeterminate={percent === undefined}>
        <Label className="flex items-start gap-2 text-base font-semibold text-accent-soft-foreground">
          <span className="flex h-lh shrink-0 items-center"><Icon name={percent === undefined ? "activity" : "download"} /></span>
          <span role="status">{label}</span>
        </Label>
        {percent !== undefined && <ProgressBar.Output className="text-2xl font-semibold text-accent-soft-foreground" />}
        <ProgressBar.Track className="bg-surface"><ProgressBar.Fill /></ProgressBar.Track>
      </ProgressBar>
      {downloaded !== undefined && (
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 text-sm">
          <span className="tabular-nums">{capacity(downloaded)} / {capacity(service.size)}</span>
          <span>下载完成后自动安装</span>
        </div>
      )}
    </div>
  );
}
