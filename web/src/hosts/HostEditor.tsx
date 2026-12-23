import { Input, Label, TextField } from "@heroui/react";
import { useState } from "react";
import { actions, matches, normalizeRule, ruleError, type DnsRule } from "../api/dnsConfig";
import { EditDialog, type EditorActions } from "./EditDialog";
import { Choice, Toggle } from "./RuleControls";

export interface RuleEdit { original?: DnsRule; deleting?: boolean }
interface Props extends EditorActions, RuleEdit {
  rules: DnsRule[];
  onSave: (rules: DnsRule[]) => Promise<void>;
}

const empty: DnsRule = { name: "", match: "exact", action: "map", ipv4: "", ipv6: "", remark: "", enabled: true };
const inputProps = { autoComplete: "off", autoCapitalize: "none", spellCheck: false };

function equal(a: DnsRule, b: DnsRule) {
  return Object.keys(empty).every(key => a[key as keyof DnsRule] === b[key as keyof DnsRule]);
}

export function HostEditor({ rules, original, deleting = false, onSave, ...props }: Props) {
  const [draft, setDraft] = useState(original ?? empty);
  const change = (patch: Partial<DnsRule>) => setDraft({ ...draft, ...patch });
  // 重新加载可能改变列表顺序. 按打开时的完整原值定位, 保护其它客户端对同名规则的修改.
  const index = original ? rules.findIndex(r => equal(r, original)) : rules.length;
  const rule = normalizeRule(draft);
  const invalid = ruleError(draft, rules.filter((_, i) => i !== index));
  const showError = draft.name && (draft.action !== "map" || draft.ipv4 || draft.ipv6 || !rule.name || !!draft.remark);
  const title = deleting ? "删除规则" : original ? "编辑规则" : "添加规则";
  const save = () => {
    const next = rules.slice();
    if (deleting) next.splice(index, 1);
    else next[index] = rule;
    return onSave(next);
  };
  return (
    <EditDialog {...props} title={title} deleting={deleting} onSave={save} changed={index < 0}
      disabled={!deleting && (!!invalid || (!!original && equal(rule, original)))}>
      {locked => deleting ? (
        <p>确认删除 <bdi className="font-semibold">{draft.name}</bdi> 的{actions[draft.action]}规则 ({matches[draft.match]})?</p>
      ) : <>
        <TextField fullWidth autoFocus value={draft.name} isReadOnly={locked} onChange={name => change({ name })}>
          <Label>域名</Label>
          <Input {...inputProps} placeholder="nas.lan" />
        </TextField>
        <Choice label="匹配方式" options={matches} value={draft.match} disabled={locked} onChange={match => change({ match })} />
        <Choice label="处理方式" options={actions} value={draft.action} disabled={locked} onChange={action => change({ action })} />
        {draft.action === "map" ? <>
          <div className="grid gap-3 sm:grid-cols-2">
            <TextField fullWidth value={draft.ipv4} isReadOnly={locked} onChange={ipv4 => change({ ipv4 })}>
              <Label>IPv4 地址</Label><Input {...inputProps} placeholder="192.168.1.10" />
            </TextField>
            <TextField fullWidth value={draft.ipv6} isReadOnly={locked} onChange={ipv6 => change({ ipv6 })}>
              <Label>IPv6 地址</Label><Input {...inputProps} placeholder="fd00::10" />
            </TextField>
          </div>
          <p className="text-muted">至少填写一个 IP 地址.</p>
        </> : <p className="text-muted">{draft.action === "block" ? "匹配时返回域名不存在 (NXDOMAIN)." : "匹配时使用正常的 DNS 解析路径."}</p>}
        <TextField fullWidth value={draft.remark} isReadOnly={locked} onChange={remark => change({ remark })}>
          <Label>备注</Label><Input autoComplete="off" placeholder="选填, 最多 128 个字符" />
        </TextField>
        <Toggle enabled={draft.enabled} disabled={locked} onChange={enabled => change({ enabled })} />
        {showError && invalid && <p role="alert" className="text-danger">{invalid}</p>}
      </>}
    </EditDialog>
  );
}
