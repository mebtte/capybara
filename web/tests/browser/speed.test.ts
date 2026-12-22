import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter, session } from "./router.ts";

test("测速随采样更新进度和曲线, 停止后重测清空旧数据, 服务繁忙后可重试", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ locale: "zh-CN", reducedMotion: "reduce" });
  page.setDefaultTimeout(6000);
  await page.clock.install({ time: new Date("2026-12-20T12:00:00Z") });
  await page.clock.pauseAt(new Date("2026-12-20T12:01:00Z"));
  await openRouter(page);
  await page.evaluate(() => { location.hash = "speed"; });

  // 用虚拟时钟模拟 7 ms 往返, 下载 8.192 Mbps, 上传 4.096 Mbps. 首轮在上传途中暂停回包.
  const endpoint = "**/api/session/speed?*";
  const gate = Promise.withResolvers<void>();
  let uploads = 0;
  await page.route(endpoint, async route => {
    const request = route.request();
    const bytes = Number(new URL(request.url()).searchParams.get("bytes"));
    const upload = request.method() === "POST";
    await page.clock.fastForward(bytes ? bytes / (upload ? 512 : 1024) : 7);
    if (upload && ++uploads === 5) await gate.promise;
    return bytes && !upload
      ? route.fulfill({ contentType: "application/octet-stream", body: Buffer.alloc(bytes) })
      : route.fulfill({ status: 204 });
  });

  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const metrics = page.locator(".speed-metrics > div");
  const value = async (name: string) => Number(await metrics.filter({ hasText: name }).locator("dd strong").innerText());
  const download = page.locator('[data-speed-line="download"]');
  const upload = page.locator('[data-speed-line="upload"]');
  const dial = page.locator(".speed-dial");
  const start = await button("开始测速").boundingBox();
  assert.equal(await dial.locator(".speed-reading").textContent(), "0");
  await button("开始测速").click();
  await upload.waitFor({ state: "attached" });
  assert.equal(await download.count(), 1);
  assert.equal(await dial.getAttribute("data-direction"), "upload");
  assert.equal(await dial.locator(".speed-reading").textContent(), "4.10");
  assert.deepEqual(await button("停止测速").boundingBox(), start);
  const progress = Number(await page.getByRole("meter", { name: "测速进度" }).getAttribute("aria-valuenow"));
  assert.ok(progress > 55 && progress < 100);
  await button("停止测速").click();
  gate.resolve();
  await page.getByText("测速已停止").waitFor();
  assert.equal(await value("下载带宽"), 8.19);

  await page.route(endpoint, route => route.fulfill({ status: 429 }), { times: 1 });
  await button("重新测速").click();
  const busy = page.getByText(/路由器正在处理其他测速请求/);
  await busy.waitFor();
  assert.equal(await page.locator("[data-speed-line]").count(), 0);
  assert.deepEqual(await metrics.locator("dd strong").allTextContents(), ["—", "—", "—", "—"]);

  await button("重新测速").click();
  await page.getByText("测速完成").waitFor();
  assert.equal(await busy.count(), 0);
  assert.equal(await dial.getAttribute("data-direction"), "download");
  assert.equal(await dial.locator(".speed-reading").textContent(), "8.19");
  assert.deepEqual(await button("重新测速").boundingBox(), start);
  assert.equal(await download.count(), 1);
  assert.equal(await upload.count(), 1);
  assert.equal(await value("往返延迟"), 7);
  assert.equal(await value("延迟波动"), 0);
  assert.equal(await value("下载带宽"), 8.19);
  assert.equal(await value("上传带宽"), 4.1);
  for (const width of [320, 390, 981, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await page.locator("aside.sidebar").waitFor({ state: width > 980 ? "visible" : "hidden" });
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), String(width));
    assert.ok(await metrics.evaluateAll(rows => rows.every(row => row.scrollWidth <= row.clientWidth + 1)), String(width));
  }
});

test("长路由器名换行后两端图标与连线对齐, 手机首屏可操作", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ hasTouch: true, reducedMotion: "reduce", locale: "zh-CN" });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const hostname = "k".repeat(63);
  await page.route("**/api/session", route => route.fulfill({ json: { ...session, system: { ...session.system, hostname } } }));
  await page.goto("http://capybara.test/#speed");
  await page.reload();
  await page.getByText(hostname).waitFor();
  for (const [width, height] of [[320, 568], [390, 844], [981, 768], [1280, 800]]) {
    await page.setViewportSize({ width, height });
    await page.locator("aside.sidebar").waitFor({ state: width > 980 ? "visible" : "hidden" });
    const { centers, fits, touchable } = await page.locator(".speed-card").evaluate(card => {
      const centers = Array.from(card.querySelectorAll(".speed-peer svg, .speed-link"))
        .map(el => el.getBoundingClientRect()).filter(rect => rect.width)
        .map(rect => rect.top + rect.height / 2);
      const button = card.querySelector("button")!.getBoundingClientRect();
      return {
        centers, fits: card.scrollWidth <= card.clientWidth + 1,
        touchable: button.height >= 44 && button.bottom <= innerHeight,
      };
    });
    assert.ok(Math.max(...centers) - Math.min(...centers) <= 1, width + "px 两端未对齐");
    assert.ok(fits && touchable, width + "px 布局溢出");
  }
});
