import { useEffect, useRef, type KeyboardEvent, type PointerEvent } from "react";

export interface TabOrder {
  revision: string;
  save: (ids: string[]) => void;
}

function outletTab(target: EventTarget) {
  return target instanceof Element ? target.closest<HTMLElement>("[data-outlet]") : null;
}

// 用原始布局计算落点. 预览只平移标签, 保留选中项和面板, 松手时才提交一次.
function preview(tabs: HTMLElement[], from: number, startX: number) {
  const source = tabs[from];
  const list = source.parentElement!;
  const scroller = list.parentElement!;
  const start = startX - list.getBoundingClientRect().left;
  const width = source.offsetWidth;
  const min = tabs[0].offsetLeft - source.offsetLeft;
  const max = tabs.at(-1)!.offsetLeft + tabs.at(-1)!.offsetWidth - source.offsetLeft - width;
  let x = startX;
  let to = from;
  let frame = 0;

  function move(clientX: number) {
    x = clientX;
    cancelAnimationFrame(frame);
    const { left, right } = scroller.getBoundingClientRect();
    const scroll = scroller.scrollLeft;
    if (x < left + 28) scroller.scrollLeft -= 8;
    else if (x > right - 28) scroller.scrollLeft += 8;
    if (scroll !== scroller.scrollLeft) frame = requestAnimationFrame(() => move(x));

    const pos = x - list.getBoundingClientRect().left;
    const delta = Math.min(max, Math.max(min, pos - start));
    // 拖到任意宽度的相邻标签上即可换位.
    to = tabs.findIndex(tab => pos < tab.offsetLeft + tab.offsetWidth);
    if (to < 0) to = tabs.length - 1;
    tabs.forEach((tab, i) => {
      const shift = i === from ? delta : i > from && i <= to ? -width : i < from && i >= to ? width : 0;
      tab.style.translate = shift + "px";
    });
  }

  source.dataset.dragging = "true";
  return {
    move,
    finish() {
      cancelAnimationFrame(frame);
      delete source.dataset.dragging;
      for (const tab of tabs) tab.style.removeProperty("translate");
      return to;
    },
  };
}

export function useTabOrder(ids: string[], select: (id: string) => void, order?: TabOrder) {
  const cancel = useRef<(() => void) | undefined>(undefined);
  useEffect(() => () => cancel.current?.(), [order?.revision]);

  function move(from: number, to: number) {
    if (!order || from === to || !ids[to]) return;
    const next = ids.slice();
    next.splice(to, 0, ...next.splice(from, 1));
    order.save(next);
  }

  function onKeyDownCapture(event: KeyboardEvent) {
    const tab = outletTab(event.target);
    if (!tab || !event.altKey || !["ArrowLeft", "ArrowRight"].includes(event.key)) return;
    event.preventDefault();
    event.stopPropagation();
    const i = ids.indexOf(tab.dataset.outlet!);
    move(i, i + (event.key === "ArrowLeft" ? -1 : 1));
  }

  function onPointerDownCapture(event: PointerEvent<HTMLDivElement>) {
    const tab = outletTab(event.target);
    if (!tab || !event.isPrimary || event.button !== 0) return;
    // HeroUI 在鼠标按下时切换面板. 可排序标签等到松手后再区分点击与拖动.
    event.stopPropagation();
    cancel.current?.();
    const container: HTMLDivElement = event.currentTarget;
    const { clientX, clientY, pointerId, pointerType } = event;
    const from = ids.indexOf(tab.dataset.outlet!);
    const touch = pointerType === "touch";
    const controller = new AbortController();
    const { signal } = controller;
    let drag: ReturnType<typeof preview> | undefined;
    function begin() {
      drag = preview(Array.from(container.querySelectorAll<HTMLElement>("[data-outlet]")), from, clientX);
    }
    // 触屏先长按再拖动, 普通横滑继续交给标签栏滚动.
    const hold = touch ? window.setTimeout(begin, 350) : undefined;
    function finish() {
      clearTimeout(hold);
      controller.abort();
      cancel.current = undefined;
      return drag?.finish();
    }
    cancel.current = finish;
    container.setPointerCapture(pointerId);
    container.addEventListener("touchmove", e => {
      if (drag && e.cancelable) e.preventDefault();
    }, { signal, passive: false });
    container.addEventListener("contextmenu", e => e.preventDefault(), { signal });
    container.addEventListener("pointermove", e => {
      if (e.pointerId !== pointerId) return;
      if (!drag && Math.hypot(e.clientX - clientX, e.clientY - clientY) > 6) {
        if (touch) return finish();
        begin();
      }
      drag?.move(e.clientX);
    }, { signal });
    container.addEventListener("pointerup", e => {
      if (e.pointerId !== pointerId) return;
      const to = finish();
      if (to === undefined) {
        if (tab.contains(document.elementFromPoint(e.clientX, e.clientY))) {
          tab.focus({ preventScroll: true });
          select(ids[from]);
        }
      } else {
        const box = container.getBoundingClientRect();
        if (e.clientY >= box.top - 24 && e.clientY <= box.bottom + 24) move(from, to);
      }
    }, { signal });
    container.addEventListener("lostpointercapture", finish, { signal });
    window.addEventListener("blur", finish, { signal });
    window.addEventListener("keydown", e => { if (e.key === "Escape") finish(); }, { signal });
  }

  return order && ids.length > 1 ? { onPointerDownCapture, onKeyDownCapture } : undefined;
}
