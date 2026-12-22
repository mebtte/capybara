import { Button } from "@heroui/react";
import { useState } from "react";
import type { Member, ProxyState } from "../api/proxy";
import { Icon } from "../components/Icon";
import { MemberChoices, MemberLabel } from "./MemberChoices";
import { inventory, memberKey } from "./model";

interface Props {
  state: ProxyState;
  members: Member[];
  onChange: (next: Member[]) => void;
  ordered: boolean;
  busy: boolean;
}

export function Members({ state, members, onChange, ordered, busy }: Props) {
  const [drag, setDrag] = useState<number>();
  const { byID, unknown, missing, empty } = inventory(state);
  const existing = members.filter(member => !missing(member));

  function move(from: number, to: number) {
    if (from === to || busy) return;
    const next = members.slice();
    next.splice(to, 0, ...next.splice(from, 1));
    onChange(next);
  }

  return (
    <>
      <div className="proxy-line justify-between">
        <span className="font-semibold">已选成员 · {members.length} / 256</span>
        {existing.length < members.length && (
          <Button type="button" size="sm" variant="ghost" isDisabled={busy} onPress={() => onChange(existing)}>清理已移除节点</Button>
        )}
      </div>
      {!!members.length && (
        <ol className="proxy-nodes shrink-0" aria-label="已选成员">
          {members.map((member, i) => {
            const sub = byID.get(member.subscription);
            const source = sub?.name ?? "已移除的订阅";
            const name = source + " · " + (member.all ? "全部节点" : member.node);
            const detail = missing(member) ? <span className="text-danger">已移除</span>
              : unknown.has(member.subscription) ? "待核对" : member.all ? sub?.nodes.length : undefined;
            return (
              <li key={memberKey(member)} className="proxy-node py-1" draggable={ordered && !busy}
                onDragStart={() => setDrag(i)} onDragEnd={() => setDrag(undefined)}
                onDragOver={event => { if (drag !== undefined) event.preventDefault(); }}
                onDrop={event => { event.preventDefault(); if (drag !== undefined) move(drag, i); }}>
                <MemberLabel member={member} source={source} detail={detail} />
                <div className="flex shrink-0">
                  {ordered && ([-1, 1] as const).map(delta => (
                    <Button key={delta} type="button" isIconOnly size="sm" variant="ghost"
                      aria-label={(delta < 0 ? "上移 " : "下移 ") + name} isDisabled={busy || !members[i + delta]}
                      onPress={() => move(i, i + delta)}>
                      <span className={delta < 0 ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
                    </Button>
                  ))}
                  <Button type="button" isIconOnly size="sm" variant="ghost" aria-label={"移除 " + name} isDisabled={busy}
                    onPress={() => onChange(members.filter((_, j) => i !== j))}><Icon name="close" /></Button>
                </div>
              </li>
            );
          })}
        </ol>
      )}
      {empty({ members }) && <p className="text-danger">分组为空时, 关联设备将使用直连.</p>}
      <MemberChoices subscriptions={state.subscriptions} unknown={unknown} members={members} busy={busy} onChange={onChange} />
    </>
  );
}
