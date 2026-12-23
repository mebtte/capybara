import { Button, Card, Chip, Label, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import type { DohCommand, DohConfig, DohState } from "../api/doh";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { StatsPanel } from "../dnsStats/StatsPanel";
import { DohSettings } from "./DohSettings";
import { DohToggleDialog } from "./DohToggleDialog";
import type { Edit } from "./ProviderEditor";
import { useDohOutlets } from "./ProviderOutlet";
import { useDoh, type SessionChange } from "./useDoh";

const status = {
  missing: ["未安装", "启用后, 独立的 DoH 服务随路由器启动."],
  disabled: ["已停用", "启用后, 使用路由器 DNS 的设备将通过 HTTPS 查询默认上游."],
  running: ["运行正常", "默认上游查询使用 HTTPS 加密. 路由器继续处理本地域名."],
  fallback: ["已回退", "加密 DNS 暂时不可用, 正在使用原系统 DNS. 每 30 秒复查, 上游恢复后将自动切回."],
  failed: ["解析异常", "加密 DNS 暂时不可用, 请测试上游连接."],
  stopped: ["服务停止", "DoH 服务已停止, 请重新启动."],
  conflict: ["配置冲突", "请先在 OpenWrt 核对现有 DNS 服务和上游配置."],
  pending: ["待处理", "请核对 OpenWrt 待应用的 DHCP 修改和设置页中的系统恢复进度."],
  mismatch: ["配置异常", "DoH 配置与运行状态有差异, 请核对后修复."],
} as const;

function stateColor(state: DohState["state"]) {
  if (state === "running") return "success";
  if (state === "disabled" || state === "missing") return "default";
  return state === "fallback" || state === "pending" ? "warning" : "danger";
}

function actionLabel(action: DohCommand["action"], state: DohState) {
  if (action === "install") return "安装并启用";
  if (action === "repair") return state.state === "stopped" ? "启动服务" : "修复配置";
  return state.config.enabled ? "保存并应用" : "保存配置";
}

function clock(seconds: number) {
  return new Date(seconds * 1000).toLocaleString("zh-CN", { hour12: false });
}

export default function DohCard({ onChange }: { onChange: SessionChange }) {
  const [draft, setDraft] = useState<DohConfig>();
  const [edit, setEdit] = useState<Edit>();
  const [toggle, setToggle] = useState<DohCommand>();
  const panel = useDoh(onChange, !!draft || !!edit || !!toggle, () => {
    setDraft(undefined);
    setToggle(undefined);
  });
  const { saved, busy, error, readError, send, retry } = panel;
  const proxy = useDohOutlets(onChange, !!(edit && !edit.remove) || !!(draft ?? saved?.config)?.providers.some(p => p.target));
  if (!saved) return (
    <Card className="doh-card">
      <Card.Title><Icon name="lock" />加密 DNS (DoH)</Card.Title>
      {readError ? <div className="doh-line"><p className="text-danger">{readError}</p>
        <Button size="sm" variant="secondary" onPress={retry}>重新检查</Button></div>
        : <div className="flex items-center gap-2"><Spinner size="sm" />{busy ? "正在设置加密 DNS" : "正在读取配置"}</div>}
    </Card>
  );

  const { state, revision } = saved;
  const config = draft ?? saved.config;
  const missing = state === "missing";
  const blocked = state === "conflict" || state === "pending";
  const disabled = busy || blocked || !!readError;
  const repair = state === "stopped" || state === "mismatch";
  const action = missing ? "install" : repair ? "repair" : "apply";
  const submit = missing || repair || !!draft;
  // 更新监测脚本只重用已保存的快照. 其他编辑和开关确认完成后再开放更新.
  const statsUpdate = state === "running" && saved.statsUpdate === true;
  const updatingStats = statsUpdate && busy && !draft && !toggle;
  const command = { revision, config: action === "install" ? { ...config, enabled: true } : config };
  // 绑定位于同一配置快照中的服务商和健康检查结果, 编辑或排序后暂停显示旧统计.
  const health = config.providers === saved.config.providers ? saved.health : undefined;
  const checking = state === "running" && saved.health?.results.every(row => row.reason);

  function update(patch: Partial<DohConfig>) {
    panel.clear();
    const next = { ...config, ...patch };
    setDraft(JSON.stringify(next) === JSON.stringify(saved?.config) ? undefined : next);
  }

  // 开关始终显示路由器回读的状态. 弹窗固定打开时的版本和草稿, 取消时保留其它编辑.
  function confirmToggle(enabled: boolean) {
    panel.clear();
    setToggle({ action: enabled ? "apply" : "disable", revision, config: { ...config, enabled } });
  }

  const failure = error && !toggle && <div className="doh-line">
    <p role="alert" className="text-danger">{error}</p>
    <Button size="sm" variant="secondary" onPress={() => { setDraft(undefined); panel.clear(); retry(); }}>
      {draft ? "放弃并重新加载" : "重新检查"}
    </Button>
  </div>;

  return (
    <Card className="doh-card">
      <div className="doh-line">
        <Card.Title><Icon name="lock" />加密 DNS (DoH)
          <Chip size="sm" variant="soft" color={checking ? "warning" : stateColor(state)}>{checking ? "正在复查" : status[state][0]}</Chip>
        </Card.Title>
        {(!missing || saved.config.enabled) && !blocked && (
          <Switch isSelected={saved.config.enabled} isDisabled={disabled} onChange={confirmToggle}>
            <Switch.Content><Label>启用 DoH</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
          </Switch>
        )}
      </div>
      <div className="flex flex-col gap-1 text-muted">
        <p role="status">{checking ? "所有服务商本次检查失败, 正在复查连接." : missing && saved.config.enabled
          ? "DoH 组件缺失, 请重新安装或停用以恢复原系统 DNS." : status[state][1]} {blocked && (
          <Button size="sm" variant="ghost" onPress={retry}>重新检查</Button>
        )}</p>
        {health && health.checkedAt > 0 && <div className="flex flex-wrap gap-x-4">
          <span>最近检查 {clock(health.checkedAt)}</span>
          {health.changedAt > 0 && <span>状态变更 {clock(health.changedAt)}</span>}
        </div>}
      </div>
      {readError && !toggle && <div className="doh-line"><span className="text-danger">{readError}</span>
        <Button size="sm" variant="secondary" onPress={retry}>重新检查</Button></div>}
      {!submit && failure}
      {statsUpdate && <div className="doh-line">
        <p className="text-muted">{updatingStats ? "正在更新统计组件并验证解析, 完成后自动刷新."
          : "更新监测脚本后可统计代理上游的查询和失败次数. 更新时将重启 DoH 服务."}</p>
        <ServiceSetupButton size="sm" variant="secondary" action="更新统计组件" busy={updatingStats}
          isDisabled={disabled || !!draft || !!edit || !!toggle}
          onPress={() => send({ action: "repair", revision: saved.revision, config: saved.config })} />
      </div>}
      <StatsPanel doh />
      {!blocked && <DohSettings config={config} health={health} disabled={disabled} proxy={proxy}
        edit={edit} setEdit={setEdit} onChange={onChange} update={update} />}
      {submit && failure}
      {!blocked && (submit || (busy && !toggle && !statsUpdate)) && (
        <div className="doh-line border-t border-separator pt-4">
          <span className="text-muted">{busy ? "正在设置服务并验证解析, 完成后自动刷新"
            : draft ? "更改待确认" : missing ? "请核对服务商和故障回退设置." : ""}</span>
          <div className="flex gap-2">
            {draft && <Button size="sm" variant="secondary" isDisabled={busy}
              onPress={() => { panel.clear(); setDraft(undefined); }}>放弃更改</Button>}
            <ServiceSetupButton size="sm" action={actionLabel(action, saved)} busy={busy} isDisabled={disabled}
              onPress={() => send({ action, ...command })} />
          </div>
        </div>
      )}
      {toggle && <DohToggleDialog enabled={toggle.config.enabled} edited={!!draft} busy={busy}
        error={readError || error} confirm={() => send(toggle)} close={() => { panel.clear(); setToggle(undefined); }} />}
    </Card>
  );
}
