import { Button, Card, Chip, Tooltip } from "@heroui/react";
import { useState } from "react";
import type { RuleEntry } from "../api/proxy";
import { Icon } from "../components/Icon";
import { SyncPanel } from "../webdav/SyncPanel";
import { Editor } from "./Editor";
import { RuleEditor } from "./RuleEditor";
import { RuleFilters } from "./RuleFilters";
import { labels, modeIcons, type RuleTab } from "./ruleRows";
import type { ProxyPanel } from "./useProxy";

type Draft = { revision: string } & ({ original?: RuleEntry } | { remove: RuleEntry });

export function CustomRules({ panel }: { panel: ProxyPanel }) {
  const { busy, state: { rules } } = panel;
  const count = rules.direct.length + rules.proxy.length;
  const [tab, setTab] = useState<RuleTab>("all");
  const [draft, setDraft] = useState<Draft>();
  function open(entry?: RuleEntry, remove = false) {
    panel.clearError();
    // 弹窗保留点击时的原值和版本, 后续轮询只刷新列表.
    setDraft({ revision: rules.revision, ...(entry && remove ? { remove: entry } : { original: entry }) });
  }
  const close = () => setDraft(undefined);
  return (
    <Card className="proxy-card">
      <div className="proxy-line justify-between">
        <Card.Title><Icon name="settings" />自定义规则</Card.Title>
        <Button size="sm" isDisabled={busy || count >= 512} onPress={() => open()}><Icon name="plus" />添加规则</Button>
      </div>
      <p className="text-muted">所有使用智能分流的设备共用这些规则. 自定义规则优先于内置规则.</p>
      {count >= 512 && <p className="text-muted">直连和代理规则合计最多 512 条.</p>}
      <SyncPanel resource="rules" revision={rules.revision} busy={busy} reload={panel.reload} onChange={panel.onChange} />
      <RuleFilters rules={rules} tab={tab} setTab={setTab}>{rows => (
        <ul aria-label="自定义规则" className="divide-y divide-separator border-t border-separator">
          {rows.map(entry => (
            <li key={entry.value} className="flex items-center gap-2 py-2">
              <div className="flex min-w-0 flex-1 items-start gap-2">
                {tab === "all" && (
                  <Chip variant="soft" className="rule-mode font-semibold" data-mode={entry.mode}>
                    <Icon name={modeIcons[entry.mode]} /><Chip.Label>{labels[entry.mode]}</Chip.Label>
                  </Chip>
                )}
                <div className="min-w-0">
                  <bdi className="block leading-6">{entry.value}</bdi>
                  {entry.remark && <span dir="auto" className="block text-xs text-muted">{entry.remark}</span>}
                </div>
              </div>
              <div className="flex shrink-0">
                <Tooltip delay={400}>
                  <Button size="sm" isIconOnly variant="ghost" className="min-w-10" aria-label={"编辑 " + entry.value}
                    isDisabled={busy} onPress={() => open(entry)}><Icon name="edit" /></Button>
                  <Tooltip.Content>编辑</Tooltip.Content>
                </Tooltip>
                <Tooltip delay={400}>
                  <Button size="sm" isIconOnly variant="ghost" className="min-w-10 text-danger" aria-label={"删除 " + entry.value}
                    isDisabled={busy} onPress={() => open(entry, true)}><Icon name="trash" /></Button>
                  <Tooltip.Content>删除</Tooltip.Content>
                </Tooltip>
              </div>
            </li>
          ))}
        </ul>
      )}</RuleFilters>
      {draft && ("remove" in draft ? (
        <Editor panel={panel} close={close} title="删除规则" action="删除" danger
          command={{ action: "delete-rule", revision: draft.revision, original: draft.remove }}>
          <p>确认删除 <bdi className="font-semibold">{draft.remove.value}</bdi> 的{labels[draft.remove.mode]}规则?</p>
          {draft.remove.remark && <p className="text-muted">{draft.remove.remark}</p>}
        </Editor>
      ) : <RuleEditor {...draft} defaultMode={tab === "proxy" ? "proxy" : "direct"} panel={panel} close={close} />)}
    </Card>
  );
}
