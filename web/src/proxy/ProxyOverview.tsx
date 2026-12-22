import { Card, Chip, Label, Switch } from "@heroui/react";
import { useState } from "react";
import type { ProxyChange } from "../api/proxy";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { capacity } from "../format";
import { Editor } from "./Editor";
import { KernelCard } from "./KernelCard";
import { isKernelInstall } from "./KernelProgress";
import { inventory } from "./model";
import type { ProxyPanel } from "./useProxy";

export function ProxyOverview({ panel }: { panel: ProxyPanel }) {
  const { state, busy, save, clearError } = panel;
  const { service, task, subscriptions, groups, devices } = state;
  const { revision, installed, running, enabled, recommended, version } = service;
  const [dialog, setDialog] = useState<{ command: ProxyChange; title: string; message: string }>();
  function ask(command: ProxyChange, title: string, message: string) {
    clearError();
    setDialog({ command, title, message });
  }
  const installing = task.state === "running" && isKernelInstall(task);
  const serviceStatus = running ? "运行中" : !installed ? "未安装" : enabled ? "启动异常" : "已停用";
  const installStatus = task.action === "update" || (installed && version !== recommended) ? "更新中" : "安装中";
  const empty = groups.filter(inventory(state).empty);
  const errors = subscriptions.filter(sub => sub.error);

  return (
    <>
      <Card className="proxy-card">
        <div className="proxy-line justify-between">
          <Card.Title><Icon name="exchange" />代理服务
            <Chip size="sm" variant="soft" color={installing ? "accent" : running ? "success" : "default"}>
              {installing ? installStatus : serviceStatus}
            </Chip>
          </Card.Title>
          {installed && (
            <Switch isSelected={enabled} isDisabled={busy}
              onChange={value => value ? void save({ action: "start", revision }) :
                ask({ action: "stop", revision }, "停用代理", "停用后, 已设置代理的设备将使用直连.")}>
              <Switch.Content><Label>启用代理</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
            </Switch>
          )}
        </div>
        <dl className="proxy-stats">
          <div><dt>配置设备</dt><dd>{devices.length} 台</dd></div>
          <div><dt>下载速率</dt><dd>{running ? capacity(service.download) + "/s" : "—"}</dd></div>
          <div><dt>上传速率</dt><dd>{running ? capacity(service.upload) + "/s" : "—"}</dd></div>
        </dl>
        {!installing && service.reason && <p className="text-danger">{service.reason}</p>}
        {!installing && installed && (service.reason || (enabled && !running)) && (
          <ServiceSetupButton variant="secondary" size="sm" action="修复并启动" busy={busy && task.action === "repair"}
            isDisabled={busy} onPress={() => save({ action: "repair", revision })} />
        )}
        {!!empty.length && <p className="text-danger">以下分组为空, 关联设备使用直连. <a href="#proxy-groups">
          {empty.map(group => group.name).join(", ")}</a></p>}
        {!!errors.length && <a href="#proxy-subscriptions">{errors.length} 个订阅更新异常, 查看订阅</a>}
        {!!state.rules.error && <a href="#proxy-rules">分流规则更新异常, 查看分流规则</a>}
        <p className="text-muted">默认直连. 在<a href="#devices">设备管理</a>中点击设备, 在详情中选择代理模式和出口.</p>
      </Card>
      <KernelCard panel={panel} confirm={ask} />
      {dialog && (
        <Editor panel={panel} command={dialog.command} close={() => setDialog(undefined)}
          title={dialog.title} action="确认" danger={dialog.command.action === "uninstall"}>
          {dialog.command.action === "upload" && <p>{dialog.command.file.name} · {capacity(dialog.command.file.size)}</p>}
          <p>{dialog.message}</p>
        </Editor>
      )}
    </>
  );
}
