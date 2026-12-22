import { Button, Chip, InputGroup, ListBox, Select, Tabs, TextField } from "@heroui/react";
import { useState, type ReactNode } from "react";
import type { ProxyRules, RuleEntry } from "../api/proxy";
import { Icon } from "../components/Icon";
import { labels, modeIcons, modes, types, visibleRules, type RuleTab, type RuleType } from "./ruleRows";

interface Props {
  rules: ProxyRules;
  tab: RuleTab;
  setTab: (tab: RuleTab) => void;
  children: (rows: RuleEntry[]) => ReactNode;
}

export function RuleFilters({ rules, tab, setTab, children }: Props) {
  const [query, setQuery] = useState("");
  const [type, setType] = useState<RuleType>("all");
  const matches = visibleRules(rules, type, query);
  const rows = matches[tab];
  const filtering = !!query.trim() || type !== "all";
  return (
    <Tabs selectedKey={tab} className="min-w-0 gap-3" onSelectionChange={key => {
      if (key === "all" || key === "direct" || key === "proxy") setTab(key);
    }}>
      <div className="rule-filters flex flex-wrap items-center justify-between gap-3">
        <Tabs.ListContainer className="min-w-0">
          <Tabs.List aria-label="规则处理方式">
            {(["all", ...modes] as const).map(key => (
              <Tabs.Tab key={key} id={key} data-mode={key} aria-label={labels[key] + " " + matches[key].length + " 条"}
                className="rule-mode h-10 gap-1 whitespace-nowrap px-3">
                {key !== "all" && <Icon name={modeIcons[key]} />}
                {labels[key]}
                <Chip size="sm" className="rule-count tabular-nums">{matches[key].length}</Chip>
                <Tabs.Indicator />
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </Tabs.ListContainer>
        <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_7rem] items-center gap-2">
          <TextField fullWidth aria-label="筛选规则" value={query} onChange={setQuery} className="min-w-0">
            <InputGroup fullWidth className="min-h-10">
              <InputGroup.Prefix className="text-muted"><Icon name="search" /></InputGroup.Prefix>
              <InputGroup.Input type="search" placeholder="地址或备注" autoComplete="off" spellCheck={false} />
            </InputGroup>
          </TextField>
          <Select aria-label="规则类型" value={type} onChange={key => {
            if (typeof key === "string" && Object.hasOwn(types, key)) setType(key as RuleType);
          }}>
            <Select.Trigger className="min-h-10 items-center"><Select.Value /><Select.Indicator /></Select.Trigger>
            <Select.Popover className="min-w-36"><ListBox>
              {Object.entries(types).map(([id, label]) => (
                <ListBox.Item key={id} id={id} textValue={label}>{label}</ListBox.Item>
              ))}
            </ListBox></Select.Popover>
          </Select>
        </div>
      </div>
      <Tabs.Panel id={tab} className="p-0">
        {rows.length ? children(rows) : filtering ? (
          <div className="flex flex-col items-center gap-2 py-4">
            <p className="text-muted" role="status">没有匹配的规则</p>
            <Button size="sm" variant="secondary" onPress={() => { setQuery(""); setType("all"); }}>清空筛选</Button>
          </div>
        ) : <p className="py-6 text-center text-muted">暂无{tab === "all" ? "自定义" : labels[tab]}规则</p>}
      </Tabs.Panel>
    </Tabs>
  );
}
