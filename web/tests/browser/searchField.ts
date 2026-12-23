import { strict as assert } from "node:assert";
import type { Locator } from "playwright";

// 镜圈在 SVG 画布内偏左上. 直接量渲染后的 circle, 同时把输入框与分隔线间的空隙计入文字起点.
export async function checkSearchField(search: Locator) {
  await search.scrollIntoViewIfNeeded();
  const geometry = await search.evaluate(input => {
    const prefix = input.closest(".input-group")!.querySelector(".input-group__prefix")!;
    const lens = prefix.querySelector("svg circle")!.getBoundingClientRect();
    const slot = prefix.getBoundingClientRect();
    const box = input.getBoundingClientRect();
    const style = getComputedStyle(input);
    const textStart = box.left + parseFloat(style.borderLeftWidth) + parseFloat(style.paddingLeft) + parseFloat(style.textIndent);
    return {
      dx: lens.left + lens.width / 2 - (slot.left + slot.width / 2),
      dy: lens.top + lens.height / 2 - (box.top + box.height / 2),
      gap: textStart - slot.right,
      visible: lens.width > 0 && lens.height > 0 && !!input.getAttribute("placeholder") && input.matches(":placeholder-shown"),
    };
  });
  const detail = JSON.stringify(geometry);
  assert.ok(geometry.visible, detail);
  assert.ok(Math.abs(geometry.dx) <= 1 && Math.abs(geometry.dy) <= 1, detail);
  assert.ok(geometry.gap >= 12, detail);
  await checkPlaceholder(search);
}

// Chromium 的搜索框会给清除按钮留位. 输入框的内容宽度足够时, 原生占位文字仍可能被裁切.
async function checkPlaceholder(search: Locator) {
  const page = search.page();
  const session = await page.context().newCDPSession(page);
  try {
    const selector = await search.evaluate(input => "#" + CSS.escape(input.id));
    const { root } = await session.send("DOM.getDocument");
    const { nodeId } = await session.send("DOM.querySelector", { nodeId: root.nodeId, selector });
    const { node } = await session.send("DOM.describeNode", { nodeId, depth: -1, pierce: true });
    const placeholder = node.shadowRoots?.[0]?.children?.find(child => child.attributes?.includes("-webkit-input-placeholder"));
    assert.ok(placeholder);
    const { object } = await session.send("DOM.resolveNode", { backendNodeId: placeholder.backendNodeId });
    const { result } = await session.send("Runtime.callFunctionOn", {
      objectId: object.objectId, returnByValue: true,
      functionDeclaration: "function() { return [this.clientWidth, this.scrollWidth]; }",
    });
    const [available, width] = result.value;
    assert.ok(available > 0 && width <= available, "占位文字所需宽度 " + width + "px, 可用 " + available + "px");
  } finally {
    await session.detach();
  }
}
