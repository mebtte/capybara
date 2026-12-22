import { Chip } from "@heroui/react";
import type { ReactNode } from "react";
import { nodeStatus } from "./model";
import { NodeLabel } from "./NodeLabel";
import type { NodeRow } from "./nodeRows";

interface Props {
  rows: NodeRow[];
  badge?: string;
  actions?: ReactNode;
  children?: ReactNode;
}

export function NodeList({ rows, badge, actions, children }: Props) {
  return (
    <>
      <div className="proxy-line justify-between">
        <div className="proxy-line">
          <h3 className="text-base font-semibold">{rows.length} 个节点</h3>
          {badge && <Chip size="sm" variant="secondary">{badge}</Chip>}
        </div>
        {actions}
      </div>
      {children}
      {rows.length ? (
        <ul aria-label="节点列表" className="border-t border-separator">
          {rows.map(row => (
            <li key={row.key} className="proxy-node gap-3 py-3">
              <NodeLabel name={row.name}
                badge={row.current && <Chip size="sm" color="success" variant="soft">当前</Chip>}
                detail={row.source && <><bdi>{row.source}</bdi>{row.groups && <> · <bdi>{row.groups.join(", ")}</bdi></>}</>} />
              {/* 延迟与节点名共用首行中心线, 下方的订阅和分组信息独立换行. */}
              <span className={"shrink-0 self-start tabular-nums " + (row.status === "removed" ? "text-danger" : "text-muted")}>
                {row.status === "removed" ? "已移除" : row.status === "pending" ? "待核对" : nodeStatus(row.status)}
              </span>
            </li>
          ))}
        </ul>
      ) : <p className="py-6 text-center text-muted">暂无节点</p>}
    </>
  );
}
