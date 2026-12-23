import { Card, Chip, Label, Switch } from "@heroui/react";
import { useState } from "react";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { capacity } from "../format";
import { Editor } from "./Editor";
import { KernelCard } from "./KernelCard";
import { isKernelInstall } from "./KernelProgress";
import { inventory } from "./model";
import { NodeDNSCard } from "./NodeDNSCard";
import { ProxyTrafficSection } from "./traffic/ProxyTrafficSection";
import type { ProxyPanel, SessionChange } from "./useProxy";

function ProxyService({ panel, stop }: { panel: ProxyPanel; stop: () => void }) {
  const { state, busy, save } = panel;
  const { service, task, subscriptions, groups, devices } = state;
  const { revision, installed, running, enabled } = service;
  const installing = task.state === "running" && isKernelInstall(task);
  const serviceStatus = running ? "运行中" : !installed ? "未安装" : enabled ? "启动异常" : "已停用";
  const empty = groups.filter(inventory(state).empty);
  const errors = subscriptions.filter(sub => sub.error);

  return (
    <Card className="proxy-card">
      <div className="proxy-line justify-between">
        <Card.Title><Icon name="exchange" />代理服务
          <Chip size="sm" variant="soft" color={running ? "success" : "default"}>
            {serviceStatus}
          </Chip>
        </Card.Title>
        {installed && (
          <Switch isSelected={enabled} isDisabled={busy}
            onChange={value => value ? void save({ action: "start", revision }) : stop()}>
            <Switch.Content><Label>启用代理</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
          </Switch>
        )}
      </div>
      <dl className="proxy-stats">
        <div><dt>配置设备</dt><dd>{devices.length} 台</dd></div>
        <div><dt>内核下载速率</dt><dd>{running ? capacity(service.download) + "/s" : "—"}</dd></div>
        <div><dt>内核上传速率</dt><dd>{running ? capacity(service.upload) + "/s" : "—"}</dd></div>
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
      <p className="text-muted text-balance">{running && "内核速率包含智能分流的直连流量. "}设备默认直连, 可在
        <a href="#devices" className="whitespace-nowrap">设备管理</a>中选择代理模式和出口.</p>
    </Card>
  );
}

interface Props {
  panel?: ProxyPanel;
  pending: boolean;
  onChange: SessionChange;
  openUpdate: () => void;
}

export function ProxyOverview({ panel, pending, onChange, openUpdate }: Props) {
  const [stopRevision, setStopRevision] = useState<string>();
  const kernel = panel && <KernelCard panel={panel} openUpdate={openUpdate} />;
  const installed = panel?.state.service.installed;
  return (
    <>
      {panel && <ProxyService panel={panel} stop={() => {
        panel.clearError();
        setStopRevision(panel.state.service.revision);
      }} />}
      {!installed && kernel}
      {panel?.state.nodeDNS && <NodeDNSCard panel={panel} saved={panel.state.nodeDNS} />}
      <ProxyTrafficSection onChange={onChange} pendingService={pending} />
      {installed && kernel}
      {panel && stopRevision && (
        <Editor panel={panel} command={{ action: "stop", revision: stopRevision }} close={() => setStopRevision(undefined)}
          title="停用代理" action="确认">
          <p>停用后, 已设置代理的设备将使用直连.</p>
        </Editor>
      )}
    </>
  );
}
