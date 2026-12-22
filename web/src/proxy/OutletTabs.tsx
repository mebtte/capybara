import { Card, Tabs } from "@heroui/react";
import { useState, type ReactNode } from "react";
import type { Outlet } from "./model";

interface Props<T extends Outlet> {
  name: "订阅" | "分组";
  outlets: T[];
  children: (selected: T | undefined) => ReactNode;
}

export function OutletTabs<T extends Outlet>({ name, outlets, children }: Props<T>) {
  const [tab, setTab] = useState("all");
  // 按 ID 保持选中状态. 改名时标签同步更新, 选中的出口被任一端删除后回到全部.
  const selected = outlets.find(outlet => outlet.id === tab);
  const active = selected?.id ?? "all";
  return (
    <Tabs variant="secondary" selectedKey={active} onSelectionChange={key => setTab(String(key))} className="outlet-tabs min-w-0">
      <Tabs.ListContainer>
        <Tabs.List aria-label={"选择" + name}>
          <Tabs.Tab id="all" className="h-10 w-auto shrink-0">全部<Tabs.Indicator /></Tabs.Tab>
          {outlets.map(({ id, name }) => (
            <Tabs.Tab key={id} id={id} className="h-10 w-auto shrink-0">
              <bdi className="max-w-48 truncate" title={name}>{name}</bdi><Tabs.Indicator />
            </Tabs.Tab>
          ))}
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
