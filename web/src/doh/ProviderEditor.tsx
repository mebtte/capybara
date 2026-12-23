import { Button, Form, Input, Label, ListBox, Modal, Select, Spinner, TextField } from "@heroui/react";
import { useState, type FormEvent } from "react";
import { failures } from "../api/doh";
import { bootstrapError, filtering, presets, providerError, type DohProvider } from "../api/dohProviders";
import { ProviderOutlet, type DohOutlets } from "./ProviderOutlet";
import type { SessionChange } from "./useDoh";
import { useProbe } from "./useProbe";

export type Edit = { index: number; remove?: boolean };

interface Props {
  edit: Edit;
  rows: DohProvider[];
  proxy?: DohOutlets;
  onChange: SessionChange;
  close: () => void;
  update: (rows: DohProvider[]) => void;
}

function fields(provider?: DohProvider) {
  return { name: provider?.name ?? "", url: provider?.url ?? "", bootstrap: provider?.bootstrap.join(", ") ?? "" };
}

export function ProviderEditor({ edit: { index, remove }, rows, proxy, onChange, close, update }: Props) {
  const original = rows[index];
  const [draft, setDraft] = useState(() => fields(original));
  // 更换预设时保留已选择的出口. 选回直连时恢复引导地址草稿.
  const [target, setTarget] = useState(proxy ? original?.target ?? "" : "");
  const [preset, setPreset] = useState(() => presets.find(p => p.url === original?.url)?.name ?? "custom");
  const probe = useProbe(onChange);
  const result = probe.results?.[0];
  const bootstrap = draft.bootstrap.trim().split(/[\s,]+/);
  const row = { name: draft.name.trim(), url: draft.url.trim(),
    bootstrap: target && bootstrapError(bootstrap) ? [] : bootstrap, target: target || undefined };
  const others = rows.filter((_, i) => i !== index);
  // 首次配置已包含全部预设. 删除后可重新添加, 编辑时保留当前服务商.
  const available = presets.filter(p => !others.some(other => other.url === p.url));
  const invalid = providerError(row, others);
  const blocked = !!invalid || !!(target && proxy?.problem(target));
  const disabled = blocked || (row.name === original?.name && row.url === original.url
    && row.bootstrap.join() === original.bootstrap.join() && target === (original.target ?? ""));
  const title = remove ? "删除服务商" : original ? "编辑服务商" : "添加服务商";

  function change(patch: Partial<typeof draft>) {
    probe.clear();
    setDraft({ ...draft, ...patch });
    setPreset("custom");
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (probe.busy || (remove ? rows.length === 1 : disabled)) return;
    const next = rows.slice();
    if (remove) next.splice(index, 1);
    else next[index] = row;
    update(next);
    close();
  }

  return (
    <Modal.Backdrop isOpen onOpenChange={open => { if (!open) close(); }}>
      <Modal.Container placement="center" size="md">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>{title}</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3">
              {remove ? <p className="wrap-anywhere">确认从列表中删除 <bdi>{original.name}</bdi>?</p> : (
                <>
                  {available.length ? <Select fullWidth value={preset} isDisabled={probe.busy} onChange={id => {
                    if (typeof id !== "string" || id === preset) return;
                    probe.clear();
                    setPreset(id);
                    setDraft(fields(available.find(p => p.name === id)));
                  }}>
                    <Label>服务商</Label>
                    <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
                    <Select.Popover><ListBox>
                      <ListBox.Item id="custom" textValue="自定义">自定义</ListBox.Item>
                      {available.map(p => <ListBox.Item id={p.name} key={p.name} textValue={p.name}>{p.name}</ListBox.Item>)}
                    </ListBox></Select.Popover>
                  </Select> : <p className="text-sm text-muted">已添加全部预设, 可填写自定义服务商.</p>}
                  {filtering(draft.url) && <p className="text-sm text-muted">此服务商会{filtering(draft.url)}.</p>}
                  <TextField fullWidth value={draft.name} isReadOnly={probe.busy} onChange={name => change({ name })}>
                    <Label>名称</Label>
                    <Input autoComplete="off" placeholder="最多 40 个字符" />
                  </TextField>
                  <TextField fullWidth value={draft.url} isReadOnly={probe.busy} onChange={url => change({ url })}>
                    <Label>DoH 地址</Label>
                    <Input inputMode="url" autoCapitalize="none" spellCheck="false" autoComplete="off"
                      placeholder="https://dns.example.com/..." />
                  </TextField>
                  {proxy && <ProviderOutlet proxy={proxy} target={target} busy={probe.busy}
                    onChange={id => { probe.clear(); setTarget(id); }} />}
                  {!target && <>
                    <TextField fullWidth value={draft.bootstrap} isReadOnly={probe.busy} onChange={bootstrap => change({ bootstrap })}>
                      <Label>引导 DNS (Bootstrap)</Label>
                      <Input autoCapitalize="none" autoComplete="off" spellCheck="false" placeholder="1.1.1.1, 1.0.0.1" />
                    </TextField>
                    <p className="text-sm text-muted">用于解析服务商域名, 引导查询使用明文 DNS. 输入 1 到 4 个公网 IP 地址, 用逗号分隔.</p>
                  </>}
                  <div className="text-sm empty:hidden" aria-live="polite">
                    {invalid && draft.name && draft.url && (target || draft.bootstrap) && <span className="text-danger">{invalid}</span>}
                    {probe.error && <span className="text-danger">{probe.error}</span>}
                    {result && (result.reason ? <span className="text-danger">{failures[result.reason]}</span>
                      : <span>连接成功 · {result.latencyMs} ms</span>)}
                  </div>
                </>
              )}
            </Modal.Body>
            <Modal.Footer>
              {!remove && (
                <Button className="mr-auto" size="sm" variant="secondary" type="button" isDisabled={blocked} isPending={probe.busy}
                  onPress={() => probe.test({ providers: [row] })}>
                  {probe.busy && <Spinner size="sm" color="current" />}测试连接
                </Button>
              )}
              <Button type="button" variant="secondary" onPress={close}>取消</Button>
              <Button type="submit" variant={remove ? "danger" : "primary"} isDisabled={probe.busy || (!remove && disabled)}>
                {remove ? "确认删除" : "确定"}
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
