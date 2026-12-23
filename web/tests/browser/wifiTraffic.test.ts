import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { mt6000WithSharedWiFi, simulateWiFi } from "../../dev/wifiSimulation.ts";
import { wifiTraffic } from "../../dev/wifiTraffic.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function openWiFi(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: width === 844 ? 390 : 740 }, hasTouch: true, isMobile: width < 980,
    reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await page.clock.install();
  await openRouter(page);
  const config = (await simulateWiFi(mt6000WithSharedWiFi()).loadWiFi())!;
  await page.route("**/api/session/wifi", route => {
    assert.equal(route.request().method(), "GET");
    return route.fulfill({ json: config });
  });
  await page.evaluate(() => { location.hash = "wifi"; });
  const entries = page.locator(".wifi-traffic");
  await entries.first().waitFor();
  const dialog = page.getByRole("dialog", { name: "WiFi 流量" });
  return { page, config, entries, dialog, totals: dialog.locator(".traffic-totals dd") };
}

for (const width of [320, 844, 1280]) {
  test(width + "px 每个热点显示近7天合计, 按天查看双频合并用量并切换五档范围", async t => {
    const { entries, dialog, totals } = await openWiFi(t, width);
    assert.equal(await entries.count(), 3);
    assert.match(await entries.first().innerText(), /32 GB/);
    assert.match(await entries.nth(1).innerText(), /192 MB/);
    assert.ok(await entries.evaluateAll(buttons => buttons.every(el =>
      el.scrollWidth <= el.clientWidth + 1 && Array.from(el.querySelectorAll("svg")).every(icon => {
        const { top, height } = icon.getBoundingClientRect();
        if (!height) return true;
        const line = icon.parentElement!.getBoundingClientRect();
        return Math.abs(top + height / 2 - (line.top + line.height / 2)) <= 1;
      }))));
    if (width < 980) assert.ok(await entries.evaluateAll(buttons => buttons.every(el => el.clientHeight >= 40)));
    await entries.first().tap();
    await dialog.getByText(/双频合并统计, 包含局域网传输/).waitFor();
    assert.equal(await dialog.getByRole("button", { name: "近7天" }).getAttribute("aria-pressed"), "true");
    assert.deepEqual(await totals.allTextContents(), ["28 GB", "4 GB", "32 GB"]);
    for (const days of [1, 3, 7, 30, 90]) {
      const select = dialog.getByRole("button", { name: days === 1 ? "当天" : "近" + days + "天" });
      await select.tap();
      assert.equal(await select.getAttribute("aria-pressed"), "true");
      assert.equal(await dialog.locator(".traffic-bar").count(), days === 1 ? 0 : days);
      assert.ok(await dialog.locator(".modal__body,.traffic-totals,.wifi-traffic-filter,.traffic-range,.traffic-daily").evaluateAll(nodes =>
        nodes.every(node => node.scrollWidth <= node.clientWidth + 1)));
    }
    await dialog.getByRole("button", { name: "关闭" }).tap();
    await dialog.waitFor({ state: "detached" });
    await entries.last().tap();
    await dialog.getByText("仅展示已确认的用量").waitFor();
    assert.deepEqual(await totals.allTextContents(), ["4 GB", "512 MB", "4.5 GB"]);
    await dialog.getByRole("button", { name: "前一天" }).tap();
    assert.match(await dialog.getByRole("slider").getAttribute("aria-valuetext") ?? "", /数据不完整.*576 MB/);
    assert.equal(await dialog.locator(".traffic-bar .traffic-gap").count(), 1);
  });
}

for (const width of [320, 1280]) {
  test(width + "px 列表和流量详情共用类型, 切换和轮询保留时段及选中的日期", async t => {
    const { page, config, entries, dialog, totals } = await openWiFi(t, width);
    const list = page.locator(".wifi-list .wifi-traffic-filter");
    const inList = (name: string) => list.getByRole("button", { name, exact: true });
    const inDialog = (name: string) => dialog.getByRole("button", { name, exact: true });
    assert.equal(await inList("总流量").getAttribute("aria-pressed"), "true");
    assert.ok(await list.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    if (width < 980) assert.ok(await list.getByRole("button").evaluateAll(items => items.every(el => el.clientHeight >= 40)));
    await inList("公网").tap();
    assert.match(await entries.first().getAttribute("aria-label") ?? "", /近7天公网流量 27 GB/);
    assert.match(await entries.nth(1).innerText(), /0 B/);
    await entries.first().tap();
    assert.equal(await inDialog("公网").getAttribute("aria-pressed"), "true");
    assert.deepEqual(await totals.allTextContents(), ["24 GB", "3 GB", "27 GB"]);
    await inDialog("近3天").tap();
    await inDialog("前一天").tap();
    await inDialog("局域网").tap();
    assert.equal(await inDialog("近3天").getAttribute("aria-pressed"), "true");
    assert.deepEqual(await totals.allTextContents(), ["1.38 GB", "352 MB", "1.72 GB"]);
    const chart = dialog.getByRole("slider");
    assert.match(await chart.getAttribute("aria-valuetext") ?? "", /2026-12-19.*640 MB/);
    config.trafficLAN!.home = wifiTraffic(4, 2);
    await page.clock.fastForward(10_100);
    await totals.last().getByText("66 MB").waitFor();
    assert.equal(await inDialog("局域网").getAttribute("aria-pressed"), "true");
    assert.equal(await inDialog("近3天").getAttribute("aria-pressed"), "true");
    assert.match(await chart.getAttribute("aria-valuetext") ?? "", /2026-12-19.*24 MB/);
    await inDialog("关闭").tap();
    await dialog.waitFor({ state: "detached" });
    assert.equal(await inList("局域网").getAttribute("aria-pressed"), "true");
    assert.match(await entries.first().getAttribute("aria-label") ?? "", /近7天局域网流量 192 MB/);
    // 老记录只有总量. 分类缺失仍可打开详情, 在同一弹窗切回总量.
    await entries.last().getByText("暂无数据").waitFor();
    await entries.last().tap();
    await dialog.getByText(/暂无该分类的流量记录.*nftables/).waitFor();
    assert.equal(await totals.count(), 0);
    await inDialog("总流量").tap();
    assert.deepEqual(await totals.allTextContents(), ["4 GB", "512 MB", "4.5 GB"]);
  });
}

test("等待采样和缺失数据单独提示, 流量刷新保留选择, 完整的零值正常展示", async t => {
  const { page, config, entries, dialog, totals } = await openWiFi(t, 390);
  const data = config.traffic!;
  data.home = wifiTraffic(0, 0);
  data.home.states.fill("loading");
  delete data.iot;
  delete config.trafficInternet!.iot;
  delete config.trafficLAN!.iot;
  data.default_radio1 = wifiTraffic(0, 0, true);
  await page.clock.fastForward(10_100);
  await entries.first().getByText("等待采样").waitFor();
  assert.ok(await entries.nth(1).isDisabled());
  assert.doesNotMatch(await entries.last().innerText(), /0 B/);
  await entries.first().tap();
  await dialog.getByText(/等待首次采样/).waitFor();
  data.home.states.fill("ready");
  await page.clock.fastForward(10_100);
  const select = dialog.getByRole("button", { name: "近30天" });
  await select.tap();
  assert.deepEqual(await totals.allTextContents(), ["0 B", "0 B", "0 B"]);
  data.home = wifiTraffic(4, 2);
  await page.clock.fastForward(10_100);
  await totals.last().getByText("804 MB").waitFor();
  assert.equal(await select.getAttribute("aria-pressed"), "true");
});
