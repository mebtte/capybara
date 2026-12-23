import type { PointerEvent } from "react";

// 只跟踪手柄上的指针. 预览按原来的行坐标平移, 兼容不同高度的状态和错误提示.
export function dragSubscription(event: PointerEvent<HTMLElement>, from: number, drop: (to: number) => void, tap: () => void) {
  event.stopPropagation();
  const handle: HTMLElement = event.currentTarget;
  const list = handle.closest("ol")!;
  const rows = Array.from(list.querySelectorAll<HTMLElement>(":scope > li"));
  const source = rows[from];
  const start = event.clientY;
  const top = list.getBoundingClientRect().top;
  const bounds = rows.map(row => row.getBoundingClientRect().top - top);
  const height = source.getBoundingClientRect().height;
  const max = list.getBoundingClientRect().height - height - bounds[from];
  const header = document.querySelector(".page-header")?.getBoundingClientRect().bottom ?? 0;
  const controller = new AbortController();
  const { signal } = controller;
  let frame = 0;
  let dragging = false;

  function preview(y: number) {
    cancelAnimationFrame(frame);
    // 长列表靠近可视区上下边缘时滚动页面, 松手或取消即停止.
    const box = list.getBoundingClientRect();
    const dy = y < header + 32 && box.top < header ? -10 : y > innerHeight - 32 && box.bottom > innerHeight ? 10 : 0;
    if (dy) {
      window.scrollBy(0, dy);
      frame = requestAnimationFrame(() => preview(y));
    }
    const position = y - box.top;
    let to = 0;
    while (to + 1 < bounds.length && bounds[to + 1] <= position) to++;
    const offset = Math.min(max, Math.max(-bounds[from], position - (start - top)));
    rows.forEach((row, i) => {
      const delta = i === from ? offset : i > from && i <= to ? -height : i < from && i >= to ? height : 0;
      row.style.translate = "0 " + delta + "px";
    });
    return to;
  }

  function cancel() {
    controller.abort();
    cancelAnimationFrame(frame);
    delete source.dataset.dragging;
    for (const row of rows) row.style.removeProperty("translate");
  }

  handle.setPointerCapture(event.pointerId);
  handle.addEventListener("pointermove", e => {
    if (e.pointerId !== event.pointerId || !dragging && Math.abs(e.clientY - start) < 5) return;
    dragging = true;
    source.dataset.dragging = "true";
    preview(e.clientY);
  }, { signal });
  handle.addEventListener("pointerup", e => {
    if (e.pointerId !== event.pointerId) return;
    const to = dragging ? preview(e.clientY) : from;
    const box = (dragging ? list : handle).getBoundingClientRect();
    cancel();
    // 在组外松开即取消, 轻触手柄提供单步移动.
    if (e.clientY < box.top || e.clientY > box.bottom || e.clientX < box.left || e.clientX > box.right) return;
    if (dragging) drop(to);
    else tap();
  }, { signal });
  handle.addEventListener("lostpointercapture", cancel, { signal });
  handle.addEventListener("contextmenu", e => e.preventDefault(), { signal });
  window.addEventListener("blur", cancel, { signal });
  window.addEventListener("keydown", e => { if (e.key === "Escape") cancel(); }, { signal });
  return cancel;
}
