import { Button, Card, Spinner } from "@heroui/react";
import { useRef, useState } from "react";
import type { ProxyChange, ProxyService } from "../api/proxy";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { capacity } from "../format";
import { Editor } from "./Editor";
import { isKernelInstall, isKernelTask, isKernelUpdate, KernelDownload, KernelProgress, updateImpact } from "./KernelProgress";
import type { ProxyPanel } from "./useProxy";

interface Confirmation {
  command: ProxyChange;
  title: string;
  message: string;
}

export function KernelCard({ panel, openUpdate }: { panel: ProxyPanel; openUpdate: () => void }) {
  const { state: { service, task }, busy, save } = panel;
  const { installed, revision, version, recommended } = service;
  const [dialog, setDialog] = useState<Confirmation>();
  const file = useRef<HTMLInputElement>(null);
  const selection = useRef<ProxyService>(null);
  const available = installed && version !== recommended;
  const updating = isKernelUpdate(task) && task.state === "running";
  const updateFailed = isKernelUpdate(task) && task.state === "failed";
  const installing = task.state === "running" && isKernelInstall(task) && !updating;
  const failed = task.state === "failed" && isKernelTask(task) && !updateFailed;
  const installAction = failed && task.action === "install" ? "重试安装" : installed ? "重新安装并启用" : "安装并启用";

  function showUpdate() {
    openUpdate();
    // 重开时接续已有任务和检查结果. 只有主动检查时才访问发布服务.
    if (!updating && !updateFailed && !available) void save({ action: "check-update", revision });
  }

  function confirm(command: ProxyChange, title: string, message: string) {
    panel.clearError();
    setDialog({ command, title, message });
  }

  // 选择文件时仍会轮询, 上传说明和版本凭据沿用打开文件选择器时的状态.
  function upload(original: ProxyService, selected: File) {
    const revision = original.packageRevision ?? original.revision;
    const message = original.installed && original.version !== original.recommended
      ? `将 Mihomo 从 ${original.version} 更新至 ${original.recommended} (${capacity(original.size)}). ${updateImpact(original)}`
      : `上传并校验安装包后, 将安装并启用 Mihomo ${original.recommended}.`;
    confirm({ action: "upload", revision, file: selected }, "安装本地文件", message);
  }

  return (
    <Card className="proxy-card">
      <Card.Title><Icon name="router" />Mihomo 内核</Card.Title>
      {installing && <KernelProgress task={task} service={service} />}
      {task.state === "running" && (task.action === "rollback" || task.action === "uninstall") && (
        <div role="status" className="proxy-line"><Spinner size="sm" />{task.progress || "正在处理"}</div>
      )}
      {failed && <p role="alert" className="rounded-xl bg-danger-soft p-3 text-danger">{task.reason || "内核操作失败, 请重试"}</p>}
      <div className="proxy-line justify-between">
        <p role="status">{installed ? `当前版本 ${version}` : `推荐版本 ${recommended}`}
          {!installed && !installing && service.size > 0 && " · " + capacity(service.size)}</p>
        <div className="proxy-line kernel-actions" role="group" aria-label="内核操作">
          {(!installed || (service.reason && !available)) && (
            <ServiceSetupButton size="sm" action={installAction} isDisabled={busy} busy={installing}
              onPress={() => save({ action: "install", revision })} />
          )}
          {installed && (
            <Button size="sm" variant={available ? "primary" : "secondary"} isDisabled={busy && !updating}
              aria-haspopup="dialog" onPress={showUpdate}>
              <Icon name="refresh" />{updating ? "查看进度" : updateFailed ? "查看详情" : available ? "更新内核" : "检查更新"}
            </Button>
          )}
          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => {
            selection.current = service;
            file.current?.click();
          }}>
            <Icon name="upload" />手动上传
          </Button>
          {installed && service.rollback && (
            <Button size="sm" variant="secondary" isDisabled={busy} onPress={() =>
              confirm({ action: "rollback", revision }, "回退内核", "切换到保留的上一版本, 期间代理连接可能短暂中断.")}>
              <Icon name="back" />回退内核
            </Button>
          )}
          {installed && (
            <Button size="sm" variant="danger-soft" isDisabled={busy} onPress={() =>
              confirm({ action: "uninstall", revision }, "卸载内核", "卸载 Mihomo 并停用代理, 已设置代理的设备将使用直连."
                + (panel.state.programUpdateTarget ? " 卡皮巴拉更新出口将恢复为直连." : ""))}>
              <Icon name="trash" />卸载内核
            </Button>
          )}
        </div>
      </div>
      {!installed && !installing && <KernelDownload service={service} />}
      <input type="file" ref={file} hidden accept=".gz" aria-label="Mihomo 安装包" onChange={event => {
        const selected = event.target.files?.[0];
        event.target.value = "";
        if (selected) upload(selection.current ?? service, selected);
        selection.current = null;
      }} />
      {dialog && (
        <Editor panel={panel} command={dialog.command} close={() => setDialog(undefined)}
          title={dialog.title} action="确认" danger={dialog.command.action === "uninstall"}>
          {dialog.command.action === "upload" && <p>{dialog.command.file.name} · {capacity(dialog.command.file.size)}</p>}
          <p>{dialog.message}</p>
        </Editor>
      )}
    </Card>
  );
}
