import { Input, Label, TextField } from "@heroui/react";
import { useState } from "react";
import { actions, formats, subscriptionConfig, subscriptionError, type DnsSubscription } from "../api/dnsConfig";
import { UpdateFrequency } from "../components/UpdateFrequency";
import type { DohOutlets } from "../doh/ProviderOutlet";
import { OutletSelect } from "../proxy/Outlets";
import { EditDialog, type EditorActions } from "./EditDialog";
import { Choice, Toggle } from "./RuleControls";

export interface SubscriptionEdit { original?: DnsSubscription; deleting?: boolean }
interface Props extends EditorActions, SubscriptionEdit {
  subscriptions: DnsSubscription[];
  proxy: DohOutlets;
  save: (value: DnsSubscription) => Promise<void>;
  remove: (id: string) => Promise<void>;
}

const empty: DnsSubscription = {
  id: "", name: "", url: "", format: "auto", action: "block", enabled: true, preset: false, target: "", updateHours: 24,
};

export function SubscriptionEditor({ subscriptions, proxy, original, deleting = false, save, remove, ...props }: Props) {
  const [draft, setDraft] = useState(() => subscriptionConfig(original ?? empty));
  const change = (patch: Partial<DnsSubscription>) => setDraft({ ...draft, ...patch });
  const config = subscriptionConfig(draft);
  const initial = original && JSON.stringify(subscriptionConfig(original));
  const current = subscriptions.find(s => s.id === original?.id);
  const changed = !!original && (!current || initial !== JSON.stringify(subscriptionConfig(current)));
  const target = config.target;
  const problem = proxy.problem(target);
  const invalid = subscriptionError(draft);
  const duplicate = subscriptions.some(s => s.id !== config.id && s.name === config.name);
  const title = deleting ? "删除订阅" : original ? "编辑订阅" : "添加订阅";

  return (
    <EditDialog {...props} title={title} deleting={deleting} changed={changed}
      onSave={() => deleting ? remove(config.id) : save(config)}
      disabled={!deleting && (!!invalid || initial === JSON.stringify(config))}>
      {locked => deleting ? (
        <p>确认删除 <bdi className="font-semibold">{draft.name}</bdi> 及其规则?</p>
      ) : <>
        {draft.preset ? (
          <div className="space-y-1">
            <strong>{draft.name}</strong>
            <p className="text-muted">{formats[draft.format]} · {actions[draft.action]}</p>
            <p className="text-muted">{draft.url}</p>
          </div>
        ) : <>
          <TextField fullWidth autoFocus value={draft.name} isReadOnly={locked} onChange={name => change({ name })}>
            <Label>订阅名称</Label><Input placeholder="最多 64 个字符" autoComplete="off" />
          </TextField>
          <TextField fullWidth value={draft.url} isReadOnly={locked} onChange={url => change({ url })}>
            <Label>订阅地址</Label>
            <Input type="url" placeholder="https://" spellCheck={false} autoCapitalize="none" autoComplete="off" />
          </TextField>
          <p className="text-muted">开启 WebDAV 同步后, 订阅地址中的访问令牌也会共享.</p>
          <Choice label="规则格式" value={draft.format} options={formats} disabled={locked} onChange={format => change({ format })} />
          <Choice label="处理方式" value={draft.action} options={actions} disabled={locked} onChange={action => change({ action })} />
          {draft.action === "map" && <p className="text-danger">订阅提供者可以指定域名的目标 IP, 请确认来源可信.</p>}
          {duplicate && <p className="text-muted">已有同名订阅, 建议用不同名称区分来源.</p>}
          {draft.name && draft.url && invalid && <p role="alert" className="text-danger">{invalid}</p>}
        </>}
        <OutletSelect label="请求出口" outlets={proxy.outlets} allowDirect busy={locked}
          value={target && !proxy.find(target) ? null : target} onChange={target => change({ target })} />
        {problem && <p className={target && !proxy.loading ? "text-danger" : "text-muted"}>
          {problem}{!proxy.loading && <a className="ml-2 text-accent underline" href="#proxy" target="_blank" rel="noopener">查看代理</a>}
        </p>}
        <UpdateFrequency value={draft.updateHours} disabled={locked} onChange={updateHours => change({ updateHours })} />
        <Toggle enabled={draft.enabled} disabled={locked} onChange={enabled => change({ enabled })} />
      </>}
    </EditDialog>
  );
}
