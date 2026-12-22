import { Button, Card, Chip, Label, ListBox, Select, Spinner, Switch } from "@heroui/react";
import { useState } from "react";
import { strategies, type DohCommand, type DohConfig, type DohState } from "../api/doh";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { ProviderEditor, type Edit } from "./ProviderEditor";
import { Providers } from "./Providers";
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

const strategyHelp = {
  auto: "由 dnsmasq 优先选择可用的服务商.",
  ordered: "按列表顺序依次尝试. 拖动服务商或使用箭头调整顺序.",
  parallel: "同时向所有服务商查询, 使用最先返回的结果.",
};

function actionLabel(action: DohCommand["action"], state: DohState, config: DohConfig) {
  if (action === "install") return "安装并启用";
  if (action === "repair") return state.state === "stopped" ? "启动服务" : "修复配置";
  if (action === "disable") return "确认停用";
  if (config.enabled && !state.config.enabled) return "确认启用";
  return config.enabled ? "保存并应用" : "保存配置";
}

function clock(seconds: number) {
  return new Date(seconds * 1000).toLocaleString("zh-CN", { hour12: false });
}

export default function DohCard({ onChange }: { onChange: SessionChange }) {
  const [draft, setDraft] = useState<DohConfig>();
  const [edit, setEdit] = useState<Edit>();
  const panel = useDoh(onChange, !!draft || !!edit, () => setDraft(undefined));
  const { saved, busy, error, readError, send, retry } = panel;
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
  const stopping = !config.enabled && saved.config.enabled;
  const action = stopping ? "disable" : missing ? "install" : repair && config.enabled ? "repair" : "apply";
  const submit = missing || repair || !!draft;
  const command = { revision, config: action === "install" ? { ...config, enabled: true } : config };
  // 绑定位于同一配置快照中的服务商和健康检查结果, 编辑或排序后暂停显示旧统计.
  const health = config.providers === saved.config.providers ? saved.health : undefined;
  const checking = state === "running" && saved.health?.results.every(row => row.reason);

  function update(patch: Partial<DohConfig>) {
    panel.clear();
    const next = { ...config, ...patch };
    setDraft(JSON.stringify(next) === JSON.stringify(saved?.config) ? undefined : next);
  }

  return (
    <Card className="doh-card">
      <div className="doh-line">
        <Card.Title><Icon name="lock" />加密 DNS (DoH)
          <Chip size="sm" variant="soft" color={checking ? "warning" : stateColor(state)}>{checking ? "正在复查" : status[state][0]}</Chip>
        </Card.Title>
        {(!missing || saved.config.enabled) && !blocked && (
          <Switch isSelected={config.enabled} isDisabled={disabled} onChange={enabled => update({ enabled })}>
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
      {!blocked && (
        <>
          <div className="doh-settings">
            <div>
              <Select fullWidth isDisabled={disabled} value={config.strategy} onChange={key => {
                if (key === "auto" || key === "ordered" || key === "parallel") update({ strategy: key });
              }}>
                <Label>选择策略</Label>
                <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
                <Select.Popover><ListBox>
                  {Object.entries(strategies).map(([id, label]) => (
                    <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>
                  ))}
                </ListBox></Select.Popover>
              </Select>
              <p className="text-muted">{strategyHelp[config.strategy]}</p>
            </div>
            <div>
              <Switch isSelected={config.fallback} isDisabled={disabled} onChange={fallback => update({ fallback })}>
                <Switch.Content><Label>故障回退</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
              </Switch>
              <p className="text-muted">{config.fallback
                ? "所有服务商连续 3 次检查失败时, 临时使用原系统 DNS, 查询可能以明文传输. 任一家连续 2 次检查成功后自动切回."
                : "严格加密. 所有服务商不可用时, 默认上游解析暂停, 直到加密服务恢复."}</p>
            </div>
          </div>
          <Providers key={JSON.stringify(config.providers)} config={config} health={health} disabled={disabled}
            onChange={onChange} edit={setEdit} update={update} />
          {edit && <ProviderEditor edit={edit} rows={config.providers} onChange={onChange}
            close={() => setEdit(undefined)} update={providers => update({ providers })} />}
        </>
      )}
      {readError && <div className="doh-line"><span className="text-danger">{readError}</span>
        <Button size="sm" variant="secondary" onPress={retry}>重新检查</Button></div>}
      {error && <div className="doh-line">
        <p role="alert" className="text-danger">{error}</p>
        <Button size="sm" variant="secondary" onPress={() => { setDraft(undefined); panel.clear(); retry(); }}>
          {draft ? "放弃并重新加载" : "重新检查"}
        </Button>
      </div>}
      {!blocked && (submit || busy) && (
        <div className="doh-line border-t border-separator pt-4">
          <span className="text-muted">{busy ? "正在设置服务并验证解析, 完成后自动刷新" : stopping
            ? "停用后恢复启用前的系统 DNS." : draft ? "更改待确认" : missing ? "请核对服务商和故障回退设置." : ""}</span>
          <div className="flex gap-2">
            {draft && <Button size="sm" variant="secondary" isDisabled={busy}
              onPress={() => { panel.clear(); setDraft(undefined); }}>放弃更改</Button>}
            <ServiceSetupButton size="sm" action={actionLabel(action, saved, config)} busy={busy} isDisabled={disabled}
              onPress={() => send({ action, ...command })} />
          </div>
        </div>
      )}
    </Card>
  );
}
