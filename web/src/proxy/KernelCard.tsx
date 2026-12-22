import { Button, Card, Spinner } from "@heroui/react";
import { useRef } from "react";
import type { ProxyChange, ProxyService } from "../api/proxy";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { capacity } from "../format";
import { isKernelInstall, KernelProgress } from "./KernelProgress";
import type { ProxyPanel } from "./useProxy";

interface Props {
  panel: ProxyPanel;
  confirm: (command: ProxyChange, title: string, message: string) => void;
}

function updateMessage({ version, recommended, enabled, size }: ProxyService) {
  const change = enabled ? "更新时会重启代理服务, 连接可能短暂中断." : "更新后代理保持停用.";
  return `将 Mihomo 从 ${version} 更新至 ${recommended} (${capacity(size)}). ${change} 更新后可回退到 ${version}.`;
}

export function KernelCard({ panel, confirm }: Props) {
  const { state: { service, task }, busy, save } = panel;
  const { installed, revision, version, recommended, latest, downloadUrl } = service;
  const file = useRef<HTMLInputElement>(null);
  const selection = useRef<ProxyService>(null);
  const available = installed && version !== recommended;
  const checking = task.state === "running" && task.action === "check-update";
  const installing = task.state === "running" && isKernelInstall(task);
  const failed = task.state === "failed" && (isKernelInstall(task) || task.action === "check-update");
  const updated = task.state === "success" && task.action === "update";
  const installAction = failed && task.action === "install" ? "重试安装" : installed ? "重新安装并启用" : "安装并启用";

  // 文件选择和确认期间仍会轮询. 版本说明和提交凭据均取自打开时的同一份状态.
  function ask(original: ProxyService, selected?: File) {
    const revision = original.packageRevision ?? original.revision;
    if (selected) {
      const message = original.installed && original.version !== original.recommended ? updateMessage(original)
        : `上传并校验安装包后, 将安装并启用 Mihomo ${original.recommended}.`;
      confirm({ action: "upload", revision, file: selected }, "安装本地文件", message);
    } else {
      confirm({ action: "update", revision }, "更新 Mihomo 内核", updateMessage(original));
    }
  }

  return (
    <Card className="proxy-card">
      <Card.Title><Icon name="router" />Mihomo 内核</Card.Title>
      {installing && <KernelProgress task={task} service={service} />}
      {failed && <p role="alert" className="rounded-xl bg-danger-soft p-3 text-danger">{task.reason || "内核操作失败, 请重试"}</p>}
      <div className="proxy-line justify-between">
        <div role="status" className="flex flex-col gap-1">
          {installed && <p>当前版本 {version}</p>}
          {available || !installed ? (
            <p className="proxy-line">
              <span>{available ? "可更新至" : "推荐版本"} {recommended}{!installing && service.size > 0 && " · " + capacity(service.size)}</span>
              {available && <a href={`https://github.com/MetaCubeX/mihomo/releases/tag/${recommended}`} target="_blank" rel="noreferrer">发布说明</a>}
            </p>
          ) : !checking && !installing && !failed && (updated || latest) && (
            <p className="proxy-line text-muted">
              <Icon name="check" />{updated ? "更新成功" : latest === version ? "已是最新版本" : `最新稳定版 ${latest}`}
            </p>
          )}
        </div>
        <div className="proxy-line kernel-actions" role="group" aria-label="内核操作">
          {available ? (
            <ServiceSetupButton size="sm" action={failed && task.action === "update" ? "重试更新" : "更新内核"}
              isDisabled={busy} busy={installing && task.action === "update"} onPress={() => ask(service)} />
          ) : (!installed || service.reason) && (
            <ServiceSetupButton size="sm" action={installAction} isDisabled={busy} busy={installing}
              onPress={() => save({ action: "install", revision })} />
          )}
          {installed && (
            <Button size="sm" variant="secondary" isDisabled={busy} isPending={checking}
              onPress={() => save({ action: "check-update", revision })}>
              {checking ? <><Spinner size="sm" color="current" />正在检查</>
                : <><Icon name="refresh" />{failed && task.action === "check-update" ? "重新检查" : "检查更新"}</>}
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
              confirm({ action: "uninstall", revision }, "卸载内核", "卸载 Mihomo 并停用代理, 已设置代理的设备将使用直连.")}>
              <Icon name="trash" />卸载内核
            </Button>
          )}
        </div>
      </div>
      {!installing && downloadUrl && <p className="text-muted">可从 GitHub 下载原始压缩包后手动上传.{" "}
        <a className="inline-block max-w-full" href={downloadUrl} target="_blank" rel="noreferrer">下载 {downloadUrl.split("/").at(-1)}</a></p>}
      <input type="file" ref={file} hidden accept=".gz" aria-label="Mihomo 安装包" onChange={event => {
        const selected = event.target.files?.[0];
        event.target.value = "";
        if (selected) ask(selection.current ?? service, selected);
        selection.current = null;
      }} />
    </Card>
  );
}
