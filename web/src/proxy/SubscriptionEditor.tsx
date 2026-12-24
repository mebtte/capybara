import { Input, Label, TextField } from "@heroui/react";
import { useState } from "react";
import type { Subscription } from "../api/proxy";
import { UpdateFrequency } from "../components/UpdateFrequency";
import { Editor, type DialogProps } from "./Editor";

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
      <UpdateFrequency value={updateHours} disabled={busy} onChange={setHours} />
      <p className="text-muted">从订阅导入节点, 分流策略使用卡皮巴拉的本地配置.</p>
      <p className="text-muted">通过 WebDAV 同步时, 订阅地址中的账号, 密码和令牌也会共享.</p>
    </Editor>
  );
}
