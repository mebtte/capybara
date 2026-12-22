import { strict as assert } from "node:assert";
import type { Page } from "playwright";

export function deviceDetails(page: Page) {
  return page.getByRole("dialog", { name: "设备详情", exact: true });
}

export async function deviceAction(page: Page, name: string, method: "click" | "tap") {
  const details = deviceDetails(page);
  // 只选择当前可操作的设备行. 连续编辑时复用已打开的详情.
  if (!await details.isVisible()) {
    const row = page.getByRole("button").and(page.locator(".device-summary"));
    const box = await row.boundingBox();
    assert.ok(box && box.width >= 40 && box.height >= 40);
    assert.equal(await row.getAttribute("aria-haspopup"), "dialog");
    await row[method]();
  }
  await details.getByRole("button", { name, exact: true })[method]();
}
