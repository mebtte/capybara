import { Input, Label, ListBox, Select, TextField } from "@heroui/react";
import { useState } from "react";
import { subscriptionHours, type Subscription } from "../api/proxy";
import { Editor, type DialogProps } from "./Editor";

export function updateLabel(hours: Subscription["updateHours"]) {
  return hours ? `每 ${hours} 小时` : "不自动更新";
}

export function SubscriptionEditor({ original, ...props }: DialogProps & { original?: Subscription }) {
  const [name, setName] = useState(original?.name ?? "");
  const [url, setUrl] = useState("");
  const [updateHours, setHours] = useState<Subscription["updateHours"]>(original?.updateHours ?? 24);
  const { busy } = props.panel;
  const unchanged = name.trim() === original?.name && updateHours === original.updateHours && !url.trim();
  return (
    <Editor {...props} title={original ? "编辑订阅" : "添加订阅"}
      disabled={unchanged || !name.trim() || (!original && !url.trim())}
      command={{ action: "subscription", id: original?.id, name: name.trim(), revision: original?.revision ?? "",
        updateHours, url: url.trim() || undefined }}>
      <TextField fullWidth autoFocus value={name} onChange={setName} isReadOnly={busy}>
        <Label>订阅名称</Label><Input autoComplete="off" placeholder="例如, 日常" />
      </TextField>
      <TextField fullWidth value={url} onChange={setUrl} isReadOnly={busy}>
        <Label>订阅地址</Label>
        <Input type="url" autoComplete="off" autoCapitalize="none" spellCheck={false}
          placeholder={original ? "留空沿用原地址" : "https://"} />
      </TextField>
      <Select fullWidth isDisabled={busy} value={String(updateHours)} onChange={value => {
        const hours = subscriptionHours.find(n => String(n) === value);
        if (hours !== undefined) setHours(hours);
      }}>
        <Label>更新周期</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover><ListBox>
          {subscriptionHours.map(hours => (
            <ListBox.Item key={hours} id={String(hours)} textValue={updateLabel(hours)}>{updateLabel(hours)}</ListBox.Item>
          ))}
        </ListBox></Select.Popover>
      </Select>
      <p className="text-muted">从订阅导入节点, 分流策略使用卡皮巴拉的本地配置.</p>
    </Editor>
  );
}
