import { Input, Label, ListBox, Select, TextField } from "@heroui/react";
import { useState } from "react";
import { validRuleRemark, type RuleEntry } from "../api/proxy";
import { Editor, type DialogProps } from "./Editor";
import { ruleAddress } from "./ruleAddress";
import { labels, modes } from "./ruleRows";

interface Props extends DialogProps {
  original?: RuleEntry;
  revision: string;
  defaultMode: RuleEntry["mode"];
}

export function RuleEditor({ original, revision, defaultMode, ...props }: Props) {
  const { busy, state: { rules } } = props.panel;
  const [input, setInput] = useState(original?.value ?? "");
  const [mode, setMode] = useState<RuleEntry["mode"]>(original?.mode ?? defaultMode);
  const [note, setNote] = useState(original?.remark ?? "");
  const [multiple, setMultiple] = useState(false);
  const value = ruleAddress(input);
  const duplicate = value !== original?.value && modes.some(m => rules[m].includes(value));
  const remark = note.trim();
  const invalidNote = !validRuleRemark(remark);
  // 只提交改动过的备注, 清空时显式传空字符串.
  const changedNote = remark === (original?.remark ?? "") ? undefined : remark;
  const unchanged = original?.value === value && original.mode === mode && changedNote === undefined;
  const error = multiple ? "一次只能添加一个地址."
    : input.trim() && !value ? "请输入有效的域名, IP 或 CIDR 网段."
    : duplicate ? "该地址已有规则, 请编辑原规则." : "";

  return (
    <Editor {...props} title={original ? "编辑规则" : "添加规则"} disabled={!value || !!error || invalidNote || unchanged}
      command={{ action: "rule", revision, original, value, mode, remark: changedNote }}>
      <TextField fullWidth autoFocus value={input} isReadOnly={busy} isInvalid={!!error}
        onChange={next => { setInput(next); setMultiple(false); }}>
        <Label>匹配地址</Label>
        <Input placeholder="域名, IP 或 CIDR 网段" autoComplete="off" autoCapitalize="none" spellCheck={false}
          onPaste={event => {
            // 单行输入框会自动拼接多行粘贴内容, 先拦截以保留用户原来的地址.
            const multiple = /[\r\n]/.test(event.clipboardData.getData("text").trim());
            if (multiple) event.preventDefault();
            setMultiple(multiple);
          }} />
      </TextField>
      {error ? <p role="alert" className="text-danger">{error}</p>
        : <p className="text-muted">域名规则同时匹配其子域名.</p>}
      <Select fullWidth value={mode} isDisabled={busy} onChange={next => {
        if (next === "direct" || next === "proxy") setMode(next);
      }}>
        <Label>处理方式</Label>
        <Select.Trigger><Select.Value /><Select.Indicator /></Select.Trigger>
        <Select.Popover><ListBox>
          {modes.map(key => (
            <ListBox.Item key={key} id={key} textValue={labels[key]}>{labels[key]}</ListBox.Item>
          ))}
        </ListBox></Select.Popover>
      </Select>
      <TextField fullWidth value={note} onChange={setNote} isReadOnly={busy} isInvalid={invalidNote}>
        <Label>备注</Label>
        <Input placeholder="选填, 最多 128 个字符" autoComplete="off" />
      </TextField>
      {invalidNote && <p role="alert" className="text-danger">备注最多 128 个字符, 请使用单行文本.</p>}
    </Editor>
  );
}
