import type { ReactNode } from "react";
import { Icon } from "../components/Icon";
import { nodeRegion, regionName, withoutRegionFlag } from "./region";

interface Props {
  name: string;
  source?: string;
  badge?: ReactNode;
  detail?: ReactNode;
}

// 只从原节点名推断地区, 保留节点自身的编号和顺序信息.
export function NodeLabel({ name, source, badge, detail }: Props) {
  const code = nodeRegion(name);
  const label = withoutRegionFlag(name);
  const title = code ? regionName(code) + " (按节点名称识别)" : "地区未知";
  return (
    <span className="inline-flex min-w-0 max-w-full items-start gap-2 align-top">
      <span role="img" title={title} aria-label={title} data-region={code}
        className="flex h-[1lh] w-5 shrink-0 items-center text-muted">
        {code ? (
          <svg width="20" height="20" aria-hidden="true"><use href={"/node-flags.svg#" + code} /></svg>
        ) : <Icon name="globe" />}
      </span>
      <span className="min-w-0">
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <bdi className="min-w-0" title={label !== name ? name : undefined}>{source && source + " · "}{label}</bdi>
          {badge}
        </span>
        {detail && <span className="mt-1 block text-xs text-muted">{detail}</span>}
      </span>
    </span>
  );
}
