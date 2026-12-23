import { Button, Card, Chip, Label, Switch } from "@heroui/react";
import { useState } from "react";
import type { DohConfig } from "../api/doh";
import type { NodeDNS, NodeDNSState } from "../api/proxy";
import { Icon } from "../components/Icon";
import { ServiceSetupButton } from "../components/ServiceSetup";
import { DohSettings } from "../doh/DohSettings";
import type { Edit } from "../doh/ProviderEditor";
import type { ProxyPanel } from "./useProxy";

const result = {
  doh: ["success", "最近一次解析使用 DoH"],
  wan: ["warning", "最近一次解析已回退到 WAN DNS"],
  failed: ["danger", "最近一次解析失败"],
} as const;

export function NodeDNSCard({ panel, saved: state }: { panel: ProxyPanel; saved: NodeDNSState }) {
  // 最近一次解析结果随轮询更新, 只用配置字段生成草稿和保存命令.
  const { lastResult, ...saved } = state;
  const { busy, onChange, state: { service } } = panel;
  const [draft, setDraft] = useState<NodeDNS>();
  // 概览定期刷新, 弹窗和后续草稿沿用开始编辑时的服务商列表和独立版本.
  const [editor, setEditor] = useState<{ edit: Edit; snapshot: NodeDNS }>();
  const [saving, setSaving] = useState(false);
  const config = editor?.snapshot ?? draft ?? saved;
  const stale = config.revision !== saved.revision;

  function update(patch: Partial<DohConfig>) {
    panel.clearError();
    const next = { ...config, ...patch };
    setDraft(JSON.stringify(next) === JSON.stringify(saved) ? undefined : next);
  }

  async function save() {
    if (!draft || stale || busy || saving) return;
    setSaving(true);
    try {
      const { revision, enabled, fallback, strategy, providers } = draft;
      if (await panel.save({ action: "node-dns", revision, enabled, fallback, strategy, providers })) setDraft(undefined);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card className="proxy-card" aria-label="节点与订阅 DNS">
      <div className="proxy-line justify-between">
        <Card.Title><Icon name="lock" />节点与订阅 DNS</Card.Title>
        <Switch isSelected={config.enabled} isDisabled={busy || stale} onChange={enabled => update({ enabled })}>
          <Switch.Content><Label>启用独立 DoH</Label><Switch.Control><Switch.Thumb /></Switch.Control></Switch.Content>
        </Switch>
      </div>
      {lastResult && saved.enabled && service.running && !draft && <Chip size="sm" color={result[lastResult][0]} variant="soft">
        {result[lastResult][1]}
      </Chip>}
      <p className="text-muted">{config.enabled
        ? "代理节点和订阅地址使用下方的直连 DoH, 便于在建立代理前解析域名."
        : "代理节点和订阅地址跟随系统 DNS. 启用后可为它们单独配置直连 DoH."}
        {config.enabled && !service.running && " 当前代理服务" + (service.installed ? "未运行" : "未安装") + ", 可先保存配置, 在启动后生效."}
      </p>
      {config.enabled && <DohSettings config={config} disabled={busy || stale} onChange={onChange} update={update}
        edit={editor?.edit} setEdit={edit => setEditor(edit && { edit, snapshot: config })} />}
      {draft && <div className="doh-line border-t border-separator pt-4">
        {stale ? <p role="alert" className="text-danger">节点与订阅 DNS 已变化, 请核对最新配置后重新确认.</p>
          : <span className="text-muted">{service.running ? "保存后将重新加载代理配置." : "更改待确认"}</span>}
        <div className="flex gap-2">
          <Button variant="secondary" size="sm" isDisabled={busy} onPress={() => { panel.clearError(); setDraft(undefined); }}>
            {stale ? "查看最新配置" : "放弃更改"}
          </Button>
          {!stale && <ServiceSetupButton size="sm" action={service.running ? "保存并应用" : "保存配置"}
            busy={saving} isDisabled={busy} onPress={save} />}
        </div>
      </div>}
    </Card>
  );
}
