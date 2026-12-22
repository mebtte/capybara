import { strict as assert } from "node:assert";
import { test } from "node:test";
import { isDeepStrictEqual } from "node:util";
import { chromium } from "playwright";
import { openRouter } from "./router.ts";

test("手机和电脑编辑同一设备限速, 过期的修改和取消都要重新加载后确认", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const mac = "02:12:34:56:78:9a";
  const other = { mac: "02:12:34:56:78:9b", upload: 8000, download: 30000 };
  const original = { upload: 5000, download: 20000 };
  const reduced = { ...original, download: 2000 };
  const updated = { ...reduced, upload: 1000 };
  const cleared = { upload: 0, download: 0 };
  const writes: unknown[] = [];
  let current = original;

  async function open(width: number) {
    const page = await browser.newPage({
      viewport: { width, height: 844 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
    });
    page.setDefaultTimeout(5000);
    await openRouter(page);
    // 两端共享路由器配置, 只按本次提交的设备核对原速率.
    await page.route("**/api/session/device-limits", route => {
      const req = route.request();
      if (req.method() === "PUT") {
        const body = req.postDataJSON();
        writes.push(body);
        if (body.mac !== mac || !isDeepStrictEqual(body.expected, current)) return route.fulfill({ status: 412 });
        current = { upload: body.upload, download: body.download };
      }
      const limits = [other];
      if (current.upload || current.download) limits.push({ mac, ...current });
      return route.fulfill({ json: { limits, active: true, offloading: false } });
    });
    await page.evaluate(() => { location.hash = "devices"; });
    await page.getByRole("button", { name: /Living-Room/ }).tap();
    const panel = page.locator(".device-limits");
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const dialog = page.getByRole("dialog", { name: /^(设置|修改)限速$/ });
    await button("修改限速").waitFor();
    async function reloadAfterConflict() {
      await panel.getByText(/限速已变化.*重新加载.*再次确认/).waitFor();
      await dialog.waitFor({ state: "hidden" });
      assert.equal(await panel.locator(".limit-actions, .limit-values").count(), 0);
      await panel.getByRole("button", { name: "重新加载" }).tap();
      await button("修改限速").waitFor();
    }
    return { panel, dialog, button, reloadAfterConflict };
  }

  const desktop = await open(1280);
  const phone = await open(320);
  await desktop.button("修改限速").tap();
  await desktop.dialog.getByLabel("上传限速").fill("1");
  await phone.button("修改限速").tap();
  await phone.dialog.getByLabel("下载限速").fill("2");
  await phone.button("保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  await desktop.button("保存").tap();
  await desktop.reloadAfterConflict();
  assert.deepEqual(current, reduced);
  assert.equal(writes.length, 2);

  await desktop.button("修改限速").tap();
  assert.equal(await desktop.dialog.getByLabel("下载限速").inputValue(), "2");
  await desktop.dialog.getByLabel("上传限速").fill("1");
  await desktop.button("保存").tap();
  await desktop.dialog.waitFor({ state: "hidden" });
  await phone.button("取消限速").tap();
  await phone.reloadAfterConflict();
  await phone.panel.getByText("1 Mbps", { exact: true }).waitFor();
  assert.deepEqual(current, updated);
  assert.equal(writes.length, 4);
  await phone.button("取消限速").tap();
  await phone.button("设置限速").waitFor();

  // 另一台设备变更不影响本机首次设置, 按未限速时的 0/0 提交.
  other.download = 40000;
  await phone.button("设置限速").tap();
  await phone.dialog.getByLabel("下载限速").fill("7");
  await phone.button("保存").tap();
  await phone.panel.getByText("7 Mbps", { exact: true }).waitFor();
  assert.deepEqual(writes, [
    { mac, ...reduced, expected: original },
    { mac, upload: 1000, download: 20000, expected: original },
    { mac, ...updated, expected: reduced },
    { mac, ...cleared, expected: reduced },
    { mac, ...cleared, expected: updated },
    { mac, upload: 0, download: 7000, expected: cleared },
  ]);
});
