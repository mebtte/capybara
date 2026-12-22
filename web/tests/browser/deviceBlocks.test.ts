import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { deviceAction, deviceDetails } from "./deviceActions.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const other = "02:12:34:56:78:9b";
const device = {
  mac, hostname: "Living-Room", connection: "wifi", ssid: "home", band: "5g",
  interface: "phy1-ap0", addresses: ["192.168.1.40"], signal: -47, connectedSeconds: 60,
};
const endpoint = "**/api/session/device-blocks";
const block = { mac, blocked: true, expectedBlocked: false, note: "暂停接入" };
const unblock = { mac, blocked: false, expectedBlocked: true, expectedNote: block.note };

async function open(t: TestContext, width: number, blocked: Map<string, string>, writes: unknown[], stayOnline = false) {
  const page = await browser.newPage({
    viewport: { width, height: 640 }, isMobile: width < 980, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: blocked.has(mac) && !stayOnline ? [] : [device] },
  }));
  await page.route(endpoint, route => {
    let status = 200;
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.expectedBlocked !== blocked.has(body.mac) || body.expectedNote !== blocked.get(body.mac)) status = 412;
      else if (body.blocked) blocked.set(body.mac, body.note);
      else blocked.delete(body.mac);
    }
    const devices = Array.from(blocked, ([mac, note]) => ({ mac, note }));
    return route.fulfill({ status, json: { devices } });
  });
  await page.evaluate(() => { location.hash = "devices"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog", { name: /^(拉黑设备|黑名单)$/ });
  for (const name of ["黑名单", device.hostname]) {
    const box = (await button(name).boundingBox())!;
    assert.ok(box.width >= 40 && box.height >= 40);
  }
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  return { page, button, dialog, field: dialog.getByRole("textbox", { name: "拉黑备注" }) };
}

test("桌面和手机拉黑同一设备, 名单保留离线设备, 取消时核对最新状态", async t => {
  const blocked = new Map<string, string>();
  const writes: unknown[] = [];
  const desktop = await open(t, 1280, blocked, writes);
  const phone = await open(t, 320, blocked, writes);
  for (const { page, dialog, field } of [desktop, phone]) {
    await deviceAction(page, "拉黑", "tap");
    await dialog.getByText(/Living-Room/).waitFor();
    await dialog.getByText(mac.toUpperCase()).waitFor();
    await dialog.getByText(/任何 WiFi/).waitFor();
    assert.equal(await field.inputValue(), "");
  }
  assert.equal(writes.length, 0);
  blocked.set(other, "x".repeat(64));
  await desktop.field.fill("  " + block.note + " ");
  await desktop.button("确认拉黑").click();
  await desktop.dialog.waitFor({ state: "hidden" });
  await desktop.page.getByText("暂无在线设备").waitFor();
  await phone.button("确认拉黑").tap();
  await phone.dialog.getByRole("alert").getByText(/备注已变化/).waitFor();
  await phone.dialog.getByText(/已在黑名单中/).waitFor();
  await phone.dialog.getByText("拉黑备注 " + block.note).waitFor();
  await phone.button("关闭").tap();
  for (const { button, dialog } of [desktop, phone]) {
    await button("黑名单").tap();
    await dialog.getByText(device.hostname).waitFor();
    await dialog.getByText(block.note).waitFor();
    await dialog.getByText("x".repeat(64)).waitFor();
    assert.ok(await dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1));
  }
  for (const { dialog } of [desktop, phone]) {
    await dialog.getByRole("listitem").filter({ hasText: mac.toUpperCase() }).getByRole("button", { name: "取消拉黑" }).tap();
    await dialog.getByText(mac.toUpperCase()).waitFor({ state: "hidden" });
  }
  await phone.dialog.getByRole("alert").getByText(/备注已变化/).waitFor();
  await phone.button("取消拉黑").tap();
  await phone.dialog.getByText("暂无拉黑设备").waitFor();
  await phone.button("关闭").tap();
  await phone.page.locator(".device-summary").getByText(device.hostname).waitFor();
  await phone.button(device.hostname).tap();
  await deviceDetails(phone.page).getByRole("button", { name: "拉黑", exact: true }).waitFor();
  assert.deepEqual(writes, [block, { ...block, note: "" }, unblock, unblock,
    { ...unblock, mac: other, expectedNote: "x".repeat(64) }]);
  assert.equal(blocked.size, 0);
});

test("仍在线的拉黑设备展示状态, 点击状态进入详情查看黑名单", async t => {
  const writes: unknown[] = [];
  const { page, button } = await open(t, 320, new Map([[mac, block.note]]), writes, true);
  const status = page.locator(".device-heading").getByText("已拉黑", { exact: true });
  await status.tap();
  await deviceDetails(page).getByRole("button", { name: "查看黑名单" }).waitFor();
  assert.equal(await button("拉黑").count(), 0);
  await button("查看黑名单").tap();
  const list = page.getByRole("dialog", { name: "黑名单", exact: true });
  await list.getByText(mac.toUpperCase()).waitFor();
  await list.getByText(block.note).waitFor();
  assert.deepEqual(writes, []);
});

test("拉黑备注可清空, 备注冲突时保留另一端的新限制并按当前备注重新确认", async t => {
  const writes: unknown[] = [];
  const blocked = new Map<string, string>();
  const { page, dialog, button, field } = await open(t, 320, blocked, writes);
  await deviceAction(page, "拉黑", "tap");
  await field.fill("字".repeat(65));
  await dialog.getByText(/备注最多 64 个字符/).waitFor();
  assert.ok(await button("确认拉黑").isDisabled());
  await field.fill("");
  await button("确认拉黑").tap();
  await dialog.waitFor({ state: "hidden" });
  await button("黑名单").tap();
  await dialog.getByText(device.hostname).waitFor();
  assert.equal(await dialog.getByRole("listitem").getByText(/字/).count(), 0);
  blocked.set(mac, "已重新拉黑");
  await button("取消拉黑").tap();
  await dialog.getByRole("alert").getByText(/备注已变化/).waitFor();
  await dialog.getByText("已重新拉黑").waitFor();
  await button("取消拉黑").tap();
  await dialog.getByText("暂无拉黑设备").waitFor();
  await button("关闭").tap();
  await page.locator(".device-summary").getByText(device.hostname).waitFor();
  assert.deepEqual(writes, [{ ...block, note: "" }, { ...unblock, expectedNote: "" }, { ...unblock, expectedNote: "已重新拉黑" }]);
});

test("名单读取失败时可重试并保留设备页, 配置冲突后重新确认, 登录过期回到登录页", async t => {
  const writes: unknown[] = [];
  const { page, dialog, button, field } = await open(t, 390, new Map(), writes);
  await page.route(endpoint, route => route.fulfill({ status: 503 }), { times: 1 });
  await button("黑名单").tap();
  await dialog.getByText(/暂时无法读取/).waitFor();
  await button("重新加载").tap();
  await dialog.getByText("暂无拉黑设备").waitFor();
  await button("关闭").tap();
  await deviceAction(page, "拉黑", "tap");
  await field.fill(block.note);
  await page.route(endpoint, route => route.fulfill({ status: 409 }), { times: 1 });
  await button("确认拉黑").tap();
  await dialog.getByText(/WiFi 配置已变化/).waitFor();
  assert.equal(await button("确认拉黑").count(), 0);
  await button("重新加载").tap();
  assert.equal(await field.inputValue(), block.note);
  await button("确认拉黑").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [block]);
  await button("黑名单").tap();
  await button("取消拉黑").waitFor();
  await page.route(endpoint, route => route.fulfill({ status: 401 }), { times: 1 });
  await button("取消拉黑").tap();
  await page.getByLabel("root 密码").waitFor();
});
