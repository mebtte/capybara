import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const wifi = {
  mac: "02:12:34:56:78:9a", connection: "wifi", ssid: "客厅", band: "5g", interface: "phy1-ap0", signal: -54,
  connectedSeconds: 7560, addresses: ["192.168.1.104"], hostname: "Living-Room",
  proxyConfigured: true, proxyMode: "smart", proxyRunning: true, limitConfigured: true, limitActive: true,
};
const wired = {
  mac: "02:12:34:56:78:9b", connection: "wired", ssid: "", interface: "lan1", signal: null,
  connectedSeconds: null, observedSeconds: 98765, addresses: ["192.168.1.105"], hostname: "NAS",
};

async function setup(t: TestContext) {
  const page = await browser.newPage({ locale: "zh-CN", reducedMotion: "reduce" });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  const devices = [wifi, wired, {
    ...wifi, mac: "02:12:34:56:78:9d", hostname: "tablet", proxyRunning: undefined, limitActive: undefined,
  }, {
    ...wifi, mac: "02:12:34:56:78:9c", hostname: "a".repeat(63), ssid: "w".repeat(32), signal: -78, proxyMode: "global",
    limitActive: false, proxyRunning: false,
  }];
  const traffic7d = { [wifi.mac]: 2 * 1024 ** 3, [wired.mac]: 1023.75 * 1024 ** 2 };
  await page.route("**/api/session/devices", route => route.fulfill({ json: { devices, traffic7d } }));
  return page;
}

test("设备列表展示接入点, 信号, 速率, 在线时长和已设置的策略, 长文本在窄屏内换行", async t => {
  const page = await setup(t);
  await page.route("**/api/session/device-rates", route => route.fulfill({ json: {
    [wifi.mac]: { download: 1048576, upload: 0 },
    [wired.mac]: { download: 1023.75 * 1024 ** 2, upload: 1023.75 * 1024 ** 2 },
  } }));
  await page.evaluate(() => { location.hash = "devices"; });
  const row = page.getByRole("button", { name: wifi.hostname, exact: true });
  await row.getByText("1 MB/s", { exact: true }).waitFor();
  assert.equal(await row.locator(".device-rates [title=实时上传]").innerText(), "0 B/s");
  assert.equal(await row.locator(".device-link bdi").innerText(), "客厅");
  assert.equal(await row.locator(".device-signal").innerText(), "-54 dBm");
  assert.equal(await row.locator(".device-duration").innerText(), "2小时6分");
  assert.deepEqual(await row.locator(".device-policies .chip").allTextContents(), ["限速", "智能分流"]);
  assert.equal(await row.locator(".device-traffic").innerText(), "2 GB");
  const nas = page.getByRole("button", { name: wired.hostname, exact: true });
  assert.equal(await nas.locator(".device-duration").innerText(), "≈1天3小时");
  assert.equal(await nas.locator(".device-signal, .device-policies").count(), 0);
  const pending = page.getByRole("button", { name: "tablet", exact: true });
  assert.deepEqual(await pending.locator(".device-policies .chip").allTextContents(), ["限速待确认", "代理待确认"]);
  const weak = page.locator(".device-summary").last();
  assert.equal(await weak.locator(".device-link path").first().getAttribute("opacity"), "0.22");
  assert.deepEqual(await weak.locator(".device-policies .chip").allTextContents(), ["限速未生效", "代理未运行"]);
  assert.match(await weak.locator(".device-policies .chip").last().getAttribute("title") ?? "", /全局代理/);
  for (const width of [320, 390, 640, 812, 900, 1024, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    assert.ok(await page.locator(".device-summary, .device-usage, .device-rates, .device-link, .device-duration").evaluateAll(
      nodes => nodes.every(n => n.scrollWidth <= n.clientWidth + 1)), String(width));
    assert.ok(await row.locator(".device-link svg").isVisible());
    const description = await row.evaluate(el => document.getElementById(el.getAttribute("aria-describedby")!)?.textContent);
    assert.match(description ?? "", /-54 dBm.*下载 1 MB\/s 上传 0 B\/s/);
  }
});

test("设备详情的滚动条贴齐弹窗右侧, 正文保留与标题相同的间距", async t => {
  const page = await setup(t);
  await page.evaluate(() => { location.hash = "devices"; });
  await page.getByRole("button", { name: wifi.hostname, exact: true }).click();
  await page.locator(".traffic-range").waitFor();
  for (const width of [390, 1280]) {
    await page.setViewportSize({ width, height: 568 });
    assert.ok(await page.locator(".device-dialog").evaluate(dialog => {
      const body = dialog.querySelector(".modal__body")!;
      const content = dialog.querySelector(".device-details")!.getBoundingClientRect();
      const header = dialog.querySelector(".modal__header")!.getBoundingClientRect();
      const box = body.getBoundingClientRect();
      const scrollbar = box.width - body.clientWidth;
      return body.scrollHeight > body.clientHeight && Math.abs(box.right - dialog.getBoundingClientRect().right) <= 1
        && Math.abs(content.right + scrollbar - header.right) <= 1;
    }), `${width}px`);
  }
});

test("速率批量刷新, 打开详情时暂停, 服务异常时保留设备行", async t => {
  const page = await setup(t);
  let polls = 0;
  await page.route("**/api/session/device-rates", route => {
    if (++polls === 1) return route.fulfill({ json: {} });
    if (polls === 2) return route.fulfill({ json: { [wifi.mac]: { download: 0, upload: 1024 } } });
    return route.fulfill({ status: 424 });
  });
  await page.evaluate(() => { location.hash = "devices"; });
  const row = page.getByRole("button", { name: wifi.hostname, exact: true });
  await row.getByText("采样中").waitFor();
  await row.getByText("1 KB/s", { exact: true }).waitFor();
  await row.click();
  const dialog = page.getByRole("dialog", { name: "设备详情" });
  await dialog.waitFor();
  await page.waitForTimeout(2200);
  assert.equal(polls, 2);
  await dialog.getByRole("button", { name: "关闭" }).click();
  await row.locator(".device-rates").getByText("—").waitFor();
  assert.match(await row.innerText(), /192\.168\.1\.104/);
});
