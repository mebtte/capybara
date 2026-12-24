import type { OutletEntry } from "../api/outletSync";
import { groupStrategies } from "../api/proxy";
import type { SyncCommand, SyncConflict } from "../api/webdav";
import { updateLabel } from "../components/UpdateFrequency";

// 只核对已做出的选择, 其余配置由路由器在合并整份文件时核对.
export function outletChoiceError(conflicts: SyncConflict[], choices: SyncCommand["choices"]) {
  const names = new Set<string>();
  const removed = new Set<string>();
  const groups = [];
  for (const row of conflicts) {
    const choice = choices[row.id];
    if (!choice) continue;
    const selected = row[choice];
    if (!selected) {
      const other = row.local ?? row.remote;
      if (other && "proxySubscription" in other) removed.add(other.proxySubscription.id);
      continue;
    }
    if (!("proxySubscription" in selected || "proxyGroup" in selected)) continue;
    const { name } = "proxySubscription" in selected ? selected.proxySubscription : selected.proxyGroup;
    // 浏览器的 Unicode 小写转换可能展开为多个字符. 完整的大小写比较交由服务端处理.
    const key = name.replace(/[A-Z]/g, letter => letter.toLowerCase());
    if (names.has(key)) return <>多个出口使用了名称 <bdi>{name}</bdi>, 请保留其中一项.</>;
    names.add(key);
    if ("proxyGroup" in selected) groups.push(selected.proxyGroup);
  }
  for (const group of groups) {
    const missing = group.members.find(m => removed.has(m.subscription));
    if (missing) return <>分组 <bdi>{group.name}</bdi> 需要订阅 <bdi>{missing.subscriptionName}</bdi>, 请同时保留该订阅.</>;
  }
}

// 独立创建的同名出口有不同 ID. 分组成员同时标明来源, 便于核对各自的订阅和故障转移顺序.
export function OutletDetails({ entry }: { entry: OutletEntry }) {
  if ("proxySubscription" in entry) {
    const s = entry.proxySubscription;
    return <>订阅 <bdi>{s.name}</bdi> · {updateLabel(s.updateHours)}
      <span className="block text-muted">ID {s.id.slice(-8)} · 地址版本 {s.addressRevision.slice(0, 8)}</span>
    </>;
  }
  const g = entry.proxyGroup;
  return <>分组 <bdi>{g.name}</bdi> · {groupStrategies[g.strategy]}
    <span className="block text-muted">ID {g.id.slice(-8)} · {g.members.length} 个成员</span>
    {g.members.map((m, i) => (
      <span className="block" key={i}>
        <span className="text-muted tabular-nums">{i + 1}. </span>
        <bdi>{m.subscriptionName}</bdi> <span className="text-muted">({m.subscription.slice(-8)})</span> ·{" "}
        <bdi>{m.all ? "全部节点" : m.node}</bdi>
      </span>
    ))}
  </>;
}
