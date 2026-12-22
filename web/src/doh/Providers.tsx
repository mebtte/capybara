import { Button, Input, Spinner } from "@heroui/react";
import { useState } from "react";
import { failures, type DohConfig, type DohResult, type DohState } from "../api/doh";
import { filtering, providerLimit, validDomain } from "../api/dohProviders";
import { Icon } from "../components/Icon";
import type { Edit } from "./ProviderEditor";
import type { SessionChange } from "./useDoh";
import { useProbe } from "./useProbe";

interface Props {
  config: DohConfig;
  health?: DohState["health"];
  disabled: boolean;
  onChange: SessionChange;
  edit: (edit: Edit) => void;
  update: (patch: Partial<DohConfig>) => void;
}

function Result({ row, total, test, query }: { row?: DohResult; total: number; test?: DohResult; query: string }) {
  return (
    <div className="doh-result text-muted" aria-live="polite">
      {row && <span className={row.reason ? "text-danger" : "text-accent"}>
        自动检测 {failures[row.reason] || row.latencyMs + " ms"}
      </span>}
      {test && <span className={test.reason ? "text-danger" : "text-accent"}>
        手动测试 {failures[test.reason] || test.latencyMs + " ms"}
      </span>}
      {query && test && !test.reason && <span>{test.addresses?.join(", ") || "无 IPv4 记录"}</span>}
      {!test && !row && "待检测"}
      {row?.queries !== undefined && (
        <span>查询 {row.queries} 次{row.errors !== undefined && " · 失败 " + row.errors + " 次"}
          {total > 0 && " · 占比 " + (row.queries / total * 100).toFixed(1) + "%"}</span>
      )}
    </div>
  );
}

export function Providers({ config, health, disabled, onChange, edit, update }: Props) {
  const { providers } = config;
  const ordered = config.strategy === "ordered";
  const [drag, setDrag] = useState<number>();
  const [domain, setDomain] = useState("");
  const probe = useProbe(onChange);
  const query = domain.trim().replace(/\.$/, "");
  const invalid = domain.trim() && !validDomain(query);
  const busy = disabled || probe.busy;
  const total = health?.results.every(row => row.queries !== undefined)
    ? health.results.reduce((sum, row) => sum + (row.queries ?? 0), 0) : 0;

  function move(from: number, to: number) {
    if (busy || !ordered || from === to || !providers[from] || !providers[to]) return;
    const next = providers.slice();
    next.splice(to, 0, ...next.splice(from, 1));
    update({ providers: next });
  }

  return (
    <section className="doh-providers">
      <div className="doh-line">
        <h3 className="font-semibold">服务商</h3>
        <Button variant="secondary" size="sm" isDisabled={busy || providers.length >= providerLimit}
          onPress={() => edit({ index: providers.length })}><Icon name="plus" />添加服务商</Button>
      </div>
      <p className="text-muted">
        路由器定期自动检测, 可复用已有的 HTTPS 连接. 手动测试会计入解析服务商域名和新建连接的耗时.
      </p>
      {providers.length >= providerLimit && <p className="text-muted">最多添加 {providerLimit} 家服务商.</p>}
      <ol>
        {providers.map((row, i) => (
          <li className="doh-provider" data-ordered={ordered} key={row.name} draggable={ordered && !busy}
            onDragStart={() => setDrag(i)} onDragEnd={() => setDrag(undefined)}
            onDragOver={event => { if (drag !== undefined) event.preventDefault(); }}
            onDrop={event => { event.preventDefault(); if (drag !== undefined) move(drag, i); }}>
            <div className="flex min-w-0 flex-col gap-1">
              <strong className="font-medium">{ordered && (i + 1) + ". "}<bdi>{row.name}</bdi></strong>
              <span className="text-muted">{new URL(row.url).host}</span>
              {filtering(row.url) && <span className="text-muted">{filtering(row.url)}</span>}
            </div>
            <Result row={health?.results[i]} total={total} test={probe.results?.[i]} query={query} />
            <div className="doh-actions">
              {ordered && [-1, 1].map(delta => (
                <Button key={delta} isIconOnly size="sm" variant="ghost" aria-label={(delta < 0 ? "上移 " : "下移 ") + row.name}
                  isDisabled={busy || !providers[i + delta]} onPress={() => move(i, i + delta)}>
                  <span className={delta < 0 ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
                </Button>
              ))}
              <Button size="sm" variant="ghost" aria-label={"编辑 " + row.name} isDisabled={busy}
                onPress={() => edit({ index: i })}>编辑</Button>
              <Button size="sm" variant="ghost" className="text-danger" aria-label={"删除 " + row.name}
                isDisabled={busy || providers.length === 1} onPress={() => edit({ index: i, remove: true })}>删除</Button>
            </div>
          </li>
        ))}
      </ol>
      <form className="doh-test" onSubmit={event => {
        event.preventDefault();
        if (!busy && !invalid) void probe.test({ providers, domain: query || undefined });
      }}>
        <Input aria-label="测试域名" placeholder="测试域名 (可选)" value={domain} autoComplete="off" spellCheck="false"
          autoCapitalize="none" readOnly={busy} onChange={event => { probe.clear(); setDomain(event.target.value); }} />
        <Button size="sm" type="submit" variant="secondary" isDisabled={disabled || !!invalid} isPending={probe.busy}>
          {probe.busy && <Spinner size="sm" color="current" />}{query ? "测试解析" : "测试延迟"}
        </Button>
      </form>
      {invalid && <p className="text-danger">请输入完整的域名, 例如 www.example.com</p>}
      {probe.error && <p role="alert" className="text-danger">{probe.error}</p>}
    </section>
  );
}
