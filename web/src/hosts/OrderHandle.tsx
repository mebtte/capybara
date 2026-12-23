import { Button, Dropdown } from "@heroui/react";
import { useEffect, useRef, useState } from "react";
import { Icon } from "../components/Icon";
import { dragSubscription } from "./dragSubscription";

interface Props {
  ids: string[];
  index: number;
  name: string;
  busy: boolean;
  save: (ids: string[]) => void;
}

export function OrderHandle({ ids, index, name, busy, save }: Props) {
  const [menu, setMenu] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const restore = useRef(false);
  const cancel = useRef<() => void>(undefined);
  const order = ids.join(",");
  // 其它设备调整了本组顺序时丢弃旧的拖动预览.
  useEffect(() => {
    setMenu(false);
    // 保存期间按钮停用, 成功后将焦点还给同一条订阅, 支持连续用键盘调整.
    if (restore.current && !busy) {
      restore.current = false;
      if (document.activeElement === document.body) button.current?.focus();
    }
    return () => cancel.current?.();
  }, [order, busy]);

  function move(to: number) {
    if (busy || to === index || !ids[to]) return;
    const next = ids.slice();
    next.splice(to, 0, ...next.splice(index, 1));
    save(next);
  }

  return (
    <div className="host-grip"
      onPointerDownCapture={event => {
        if (busy || menu || !event.isPrimary || event.button !== 0) return;
        cancel.current?.();
        cancel.current = dragSubscription(event, index, move, () => setMenu(true));
      }}
      onKeyDownCapture={event => {
        if (menu || !["ArrowUp", "ArrowDown"].includes(event.key)) return;
        event.preventDefault();
        event.stopPropagation();
        const next = index + (event.key === "ArrowUp" ? -1 : 1);
        restore.current = !!ids[next];
        move(next);
      }}>
      <Dropdown isOpen={menu} onOpenChange={setMenu}>
        <Button ref={button} isIconOnly size="sm" variant="ghost" aria-label={"调整顺序 " + name} aria-keyshortcuts="ArrowUp ArrowDown"
          className="size-10 cursor-grab touch-none text-muted" isDisabled={busy}>
          <Icon name="grip" />
        </Button>
        <Dropdown.Popover placement="bottom start" className="min-w-28">
          <Dropdown.Menu aria-label="调整顺序">
            {[-1, 1].map(delta => (
              <Dropdown.Item key={delta} id={String(delta)} textValue={delta < 0 ? "上移" : "下移"}
                isDisabled={busy || !ids[index + delta]} onAction={() => move(index + delta)}>
                <span className={delta < 0 ? "-rotate-90" : "rotate-90"}><Icon name="chevron" /></span>
                {delta < 0 ? "上移" : "下移"}
              </Dropdown.Item>
            ))}
          </Dropdown.Menu>
        </Dropdown.Popover>
      </Dropdown>
    </div>
  );
}
