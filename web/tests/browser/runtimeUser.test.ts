import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter, session } from "./router.ts";

test("设置页在运行端口和版本更新之间显示运行用户, 用户名缺失时保留 UID", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ viewport: { width: 1280, height: 720 }, reducedMotion: "reduce" });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "system"; });
  const rows = page.locator(".system-settings .system-row");
  const row = rows.filter({ hasText: "运行用户" });
  await page.getByText("路由器时间").waitFor();
  assert.equal(await row.count(), 0);

  await page.evaluate(() => { location.hash = "settings"; });
  await row.waitFor();
  assert.deepEqual(await rows.locator(".card__title").allTextContents(), [
    "运行端口", "运行用户", "WebDAV", "版本更新",
  ]);
  const value = row.locator("p");
  assert.equal(await value.textContent(), "root UID 0");
  assert.equal(await row.getByRole("button").count(), 0);

  // 登录账号固定为 root, 单独变更进程身份, 同时模拟运行端口读取失败.
  await page.route("**/api/session/settings", route => route.fulfill({ status: 503 }));
  await page.setViewportSize({ width: 320, height: 568 });
  const name = "service-" + "a".repeat(32);
  for (const [runtimeUser, expected] of [
    [{ uid: 1001, name }, `${name} UID 1001`],
    [{ uid: 1001 }, "UID 1001"],
    [undefined, "暂不可用"],
  ] as const) {
    await page.route("**/api/session", route => route.fulfill({ json: { ...session, runtimeUser } }), { times: 1 });
    await page.reload();
    await rows.filter({ hasText: "运行端口" }).getByRole("button", { name: "重新加载" }).waitFor();
    assert.equal(await value.textContent(), expected);
    assert.ok(await row.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  }
});
