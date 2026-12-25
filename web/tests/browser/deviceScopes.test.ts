import { compactChoices } from "./compactChoices.ts";
import { strict as assert } from "node:assert";
import { after, before, test } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";
import { deviceDetails } from "./deviceActions.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const a = "02:12:34:56:78:9a", b = "02:12:34:56:78:9b", c = "02:12:34:56:78:9c";
const devices = [a, b, c].map((mac, i) => ({
  mac, hostname: ["tablet", "desktop", "phone"][i], connection: "wired", ssid: "", interface: "lan1",
  online: i !== 2, signal: null, connectedSeconds: null, addresses: i !== 2 ? ["192.168.1." + (i + 10)] : [],
}));
const history = (upload: number) => ({
  start: "2026-12-20T00:00:00+08:00", daily: [{ date: "2026-12-20", state: "ready", upload, download: 0 }],
  totals: Array(5).fill({ upload, download: 0 }), states: Array(5).fill("ready"),
});

for (const width of [320, 1280]) {
  test(`${width}px 设备列表, 详情和离线设备同步流量分类, 排序沿用当前分类`, async t => {
    const page = await browser.newPage({ viewport: { width, height: 844 }, isMobile: width < 980,
      hasTouch: true, reducedMotion: "reduce", locale: "zh-CN" });
    t.after(() => page.close());
    page.setDefaultTimeout(6000);
    await openRouter(page);
    await page.route("**/api/session/devices", route => route.fulfill({ json: {
      devices, traffic7d: { [a]: 900, [b]: 700, [c]: 500 }, trafficInternet7d: { [a]: 100, [b]: 700 },
      trafficLAN7d: { [a]: 800, [b]: 0, [c]: 200 },
    } }));
    await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: {
      ...history(900), mac: a, classified: true, trafficInternet: history(100), trafficLAN: history(800),
    } }));
    await page.evaluate(() => { location.hash = "devices"; });
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const rows = page.locator(".online-rows .device-summary");
    await button("近7天流量从高到低").tap();
    await rows.first().locator(".device-traffic").filter({ hasText: "900 B" }).waitFor();
    await compactChoices(page, page.locator(".device-list"), "设备流量类型").choose("公网");
    await rows.first().locator(".device-traffic").filter({ hasText: "700 B" }).waitFor();
    await button("tablet").tap();
    const dialog = deviceDetails(page);
    await dialog.locator(".traffic-totals").getByText("100 B").first().waitFor();
    const types = compactChoices(page, dialog, "设备流量类型");
    await types.selected("公网");
    await compactChoices(page, dialog).choose("近90天");
    await types.choose("局域网");
    await dialog.locator(".traffic-totals").getByText("800 B").first().waitFor();
    await compactChoices(page, dialog).selected("近90天");
    assert.ok(await dialog.locator(".device-details").evaluate(e => e.scrollWidth <= e.clientWidth + 1));
    await dialog.getByRole("button", { name: "关闭", exact: true }).first().tap();
    await rows.first().locator(".device-traffic").filter({ hasText: "800 B" }).waitFor();
    await rows.last().locator(".device-traffic").filter({ hasText: "0 B" }).waitFor();
    await button("离线设备 1").tap();
    const offline = page.getByRole("dialog", { name: "离线设备" });
    await offline.locator(".device-traffic").filter({ hasText: "200 B" }).waitFor();
    await compactChoices(page, offline, "设备流量类型").choose("公网");
    await offline.locator(".device-traffic").filter({ hasText: "—" }).waitFor();
    const controls = offline.locator(".device-scopes button,button[aria-label^='设备流量类型: ']");
    assert.equal(await controls.count(), width <= 740 ? 1 : 3);
    assert.ok(await controls.evaluateAll(buttons => buttons.every(b => b.clientHeight >= 40 && b.scrollWidth <= b.clientWidth + 1)));
  });
}
