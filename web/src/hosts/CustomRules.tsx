import { Button, Chip, TextField } from "@heroui/react";
import { useState } from "react";
import { actions, matches, type DnsRule } from "../api/dnsConfig";
import { Icon } from "../components/Icon";
import { SearchInput } from "../components/SearchInput";
import { periods } from "../api/trafficPeriods";
import { useDnsStats } from "../dnsStats/useDnsStats";
import type { RuleEdit } from "./HostEditor";
import { Choice, RowAction, Toggle } from "./RuleControls";

interface Props {
  rules: DnsRule[];
  busy: boolean;
  edit: (edit: RuleEdit) => void;
  save: (rules: DnsRule[]) => void;
}

const filters = { all: "全部类型", ...actions };
const icons = { map: "arrow", block: "block", allow: "check" } as const;
const colors = { map: "accent", block: "danger", allow: "success" } as const;

export function CustomRules({ rules, busy, edit, save }: Props) {
  const { period, coverage, report } = useDnsStats();
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<keyof typeof filters>("all");
  const search = query.trim().toLowerCase();
  const rows = rules.filter(r => (filter === "all" || filter === r.action)
    && (!search || r.name.toLowerCase().includes(search) || r.remark.toLowerCase().includes(search)));

  if (!rules.length) return <p className="host-empty"><Icon name="hosts" />暂无自定义规则</p>;
  return (
    <>
      <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_7rem] gap-2">
        <TextField fullWidth aria-label="搜索域名或备注" value={query} onChange={setQuery} className="min-w-0">
          <SearchInput placeholder="域名或备注" />
        </TextField>
        <Choice compact label="筛选处理方式" options={filters} value={filter} onChange={setFilter} />
      </div>
      {rows.length ? (
        <ul className="divide-y divide-separator border-t border-separator" aria-label="自定义规则">
          {rows.map(r => {
            const name = r.name + " " + matches[r.match];
            return (
              <li key={r.match + ":" + r.name} className="host-row host-rule">
                <div className="flex min-w-0 items-start gap-2">
                  <Chip variant="soft" color={colors[r.action]} className="shrink-0">
                    <Icon name={icons[r.action]} /><Chip.Label>{actions[r.action]}</Chip.Label>
                  </Chip>
                  <div className="min-w-0">
                    <strong className="block leading-6 font-medium">{r.name}</strong>
                    <p className="text-xs text-muted">{matches[r.match]}</p>
                    {!!coverage.rules && report && <p className="text-xs text-muted">
                      {periods[period].name}命中 {(report.hits[r.match + ":" + r.name] ?? 0).toLocaleString("zh-CN")} 次
                    </p>}
                    {r.remark && <p dir="auto" className="mt-1 text-muted">{r.remark}</p>}
                  </div>
                </div>
                <div className="host-result">
                  {r.action === "map" ? <>{r.ipv4 && <p>{r.ipv4}</p>}{r.ipv6 && <p>{r.ipv6}</p>}</>
                    : <p className="text-muted">{r.action === "block" ? "NXDOMAIN" : "正常解析"}</p>}
                </div>
                <div className="host-actions">
                  <Toggle name={name} enabled={r.enabled} disabled={busy}
                    onChange={enabled => save(rules.map(row => row === r ? { ...row, enabled } : row))} />
                  <RowAction name={name} action="编辑" disabled={busy} onPress={() => edit({ original: r })} />
                  <RowAction name={name} action="删除" disabled={busy} onPress={() => edit({ original: r, deleting: true })} />
                </div>
              </li>
            );
          })}
        </ul>
      ) : (
        <div className="flex flex-col items-center gap-2 py-4">
          <p className="text-muted" role="status">没有匹配的规则</p>
          <Button variant="secondary" size="sm" onPress={() => { setFilter("all"); setQuery(""); }}>清空筛选</Button>
        </div>
      )}
    </>
  );
}
