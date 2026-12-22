import { Card, Chip, Tabs } from "@heroui/react";
import { useState, type ReactNode } from "react";
import type { Outlet } from "./model";
import { useTabOrder, type TabOrder } from "./useTabOrder";

interface Props<T extends Outlet> {
  name: "订阅" | "分组";
  outlets: T[];
  counts: Map<string, number>;
  order?: TabOrder;
  children: (selected: T | undefined) => ReactNode;
}

export function OutletTabs<T extends Outlet>({ name, outlets, counts, order, children }: Props<T>) {
  const [tab, setTab] = useState("all");
  const sorting = useTabOrder(outlets.map(o => o.id), setTab, order);
  // 按 ID 保持选中状态. 改名时标签同步更新, 选中的出口被任一端删除后回到全部.
  const selected = outlets.find(outlet => outlet.id === tab);
  const active = selected?.id ?? "all";
  return (
    <Tabs variant="secondary" selectedKey={active} onSelectionChange={key => setTab(String(key))} className="outlet-tabs min-w-0">
      <Tabs.ListContainer {...sorting}>
        <Tabs.List aria-label={"选择" + name}>
          {[{ id: "all", name: "全部" }, ...outlets].map(({ id, name }) => {
            const sortable = sorting && id !== "all";
            const count = counts.get(id) ?? 0;
            return (
              <Tabs.Tab key={id} id={id} className="h-10 w-auto shrink-0 gap-1.5 px-3"
                data-outlet={sortable ? id : undefined} aria-label={name} aria-describedby={"outlet-count-" + id}>
                <bdi className="max-w-48 truncate" title={name}>{name}</bdi>
                <Chip size="sm" variant="secondary" className="tabular-nums">{count}</Chip>
                <span hidden id={"outlet-count-" + id}>{count} 个节点{sortable && ", 按 Alt 加左右方向键排序"}</span>
                <Tabs.Indicator />
              </Tabs.Tab>
            );
          })}
        </Tabs.List>
      </Tabs.ListContainer>
      <Tabs.Panel id={active} className="mt-2 p-0">
        <Card className="proxy-card">
          {outlets.length ? children(selected) : <p className="py-6 text-center text-muted">暂无{name}</p>}
        </Card>
      </Tabs.Panel>
    </Tabs>
  );
}
