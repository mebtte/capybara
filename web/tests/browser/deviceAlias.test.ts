import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DeviceAliasUpdate } from "../../src/api/deviceAlias.ts";
import { proxyState } from "../proxyFixture.ts";
import { deviceAction, deviceDetails } from "./deviceActions.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const device = {
  mac, hostname: "Living-Room", connection: "wifi", ssid: "home", band: "5g",
  interface: "phy1-ap0", addresses: ["192.168.1.40"], signal: -47, connectedSeconds: 60,
};

async function open(t: TestContext, width: number, state: { alias: string; writes: DeviceAliasUpdate[] }, blocked = false) {
  const page = await browser.newPage({
    viewport: { width, height: 640 }, isMobile: width < 980, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: [{ ...device, online: !blocked, blocked, alias: state.alias || undefined }] },
  }));
  await page.route("**/api/session/device-blocks", route => route.fulfill({
    json: { devices: blocked ? [{ mac, note: "暂停接入" }] : [] },
  }));
  await page.route("**/api/session/device-alias", route => {
    const body = route.request().postDataJSON();
    state.writes.push(body);
    if (body.expectedAlias !== state.alias) return route.fulfill({ status: 412, json: { mac, alias: state.alias } });
    state.alias = body.alias;
    return route.fulfill({ json: { mac, alias: state.alias } });
  });
  await page.evaluate(() => { location.hash = "devices"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  if (blocked) await button("离线设备 1").tap();
  const dialog = page.getByRole("dialog", { name: /^(设置|修改)设备别名$/ });
  const field = dialog.getByRole("textbox", { name: "设备别名" });
  const identity = page.locator(".device-identity");
  await identity.waitFor();
  return { page, button, dialog, field, identity };
}

test("桌面和手机设置中文别名, 重新核对另一端的更新, 搜索和清空后显示原设备名", async t => {
  const state = { alias: "", writes: [] as DeviceAliasUpdate[] };
  const desktop = await open(t, 1280, state);
  const phone = await open(t, 320, state);
  const long = "书房".repeat(32);
  const alias = "客厅电视 📺";
  await deviceAction(desktop.page, "设置设备别名", "click");
  await deviceAction(phone.page, "设置设备别名", "tap");
  for (const { dialog } of [desktop, phone]) await dialog.getByText(device.hostname, { exact: true }).waitFor();
  await desktop.field.fill(long);
  await phone.field.fill(long + "灯");
  assert.ok(await phone.button("保存").isDisabled());
  await phone.dialog.getByText(/最多 64/).waitFor();
  await phone.field.fill(" " + alias + " ");
  await desktop.button("保存").click();
  await desktop.identity.getByText(long).waitFor();
  await phone.button("保存").tap();
  await phone.dialog.getByText(long).waitFor();
  assert.equal(await phone.dialog.locator("bdi").first().innerText(), long);
  assert.equal(await phone.field.inputValue(), " " + alias + " ");
  assert.ok(await phone.dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1));
  await phone.button("再次确认").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  const details = deviceDetails(phone.page);
  await details.getByText(alias).waitFor();
  await details.getByRole("button", { name: "关闭" }).tap();
  await phone.identity.getByText(alias).waitFor();
  const search = phone.page.getByLabel("搜索设备");
  await search.fill("书房");
  await phone.page.getByText("没有匹配的设备").waitFor();
  for (const query of ["客厅", "living-room"]) {
    await search.fill(query);
    await phone.identity.getByText(alias).waitFor();
  }
  await phone.identity.tap();
  await phone.page.locator(".device-facts").getByText(device.hostname).waitFor();
  await phone.button("修改限速").tap();
  const limit = phone.page.getByRole("dialog", { name: "修改限速" });
  await limit.getByText(alias).waitFor();
  await limit.getByRole("button", { name: "取消" }).tap();
  await deviceAction(phone.page, "修改设备别名", "tap");
  await phone.dialog.getByText(alias, { exact: true }).waitFor();
  await phone.dialog.getByText("设备名 " + device.hostname, { exact: true }).waitFor();
  assert.equal(await phone.field.inputValue(), alias);
  const updatedAlias = "影音设备";
  state.alias = updatedAlias;
  await phone.field.fill("");
  await phone.button("保存").tap();
  await phone.dialog.getByText(updatedAlias, { exact: true }).waitFor();
  assert.equal(await phone.dialog.locator("bdi").first().innerText(), updatedAlias);
  assert.equal(await phone.dialog.getByText(alias, { exact: true }).count(), 0);
  assert.equal(await phone.field.inputValue(), "");
  await phone.button("再次确认").tap();
  await phone.identity.getByText(device.hostname).waitFor();
  await details.getByText(device.hostname).waitFor();
  await details.getByRole("button", { name: "设置设备别名" }).waitFor();
  assert.deepEqual(state.writes, [
    { mac, alias: long, expectedAlias: "" }, { mac, alias, expectedAlias: "" },
    { mac, alias, expectedAlias: long }, { mac, alias: "", expectedAlias: alias },
    { mac, alias: "", expectedAlias: updatedAlias },
  ]);
});

test("离线设备和黑名单优先显示最新别名, 长别名在手机和桌面均可查看", async t => {
  const state = { alias: "a".repeat(64), writes: [] as DeviceAliasUpdate[] };
  const { page, identity, dialog, field, button } = await open(t, 320, state, true);
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 640 });
    await identity.getByText(state.alias).waitFor();
    assert.ok(await identity.evaluate(el => {
      const row = el.closest(".device-summary")!;
      return row.clientHeight >= 40 && [row, el.closest(".device-list")!].every(node => node.scrollWidth <= node.clientWidth + 1);
    }), String(width));
    await identity.tap();
    const details = deviceDetails(page);
    await details.getByText(state.alias).waitFor();
    assert.ok(await details.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await details.getByRole("button", { name: "关闭" }).tap();
  }
  await page.setViewportSize({ width: 320, height: 640 });
  await deviceAction(page, "修改设备别名", "tap");
  await dialog.getByText(state.alias, { exact: true }).waitFor();
  assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await field.fill("旧手机");
  await button("保存").tap();
  await identity.getByText("旧手机").waitFor();
  await deviceAction(page, "查看黑名单", "tap");
  const list = page.getByRole("dialog", { name: "黑名单" });
  await list.getByText("旧手机").waitFor();
  await list.getByText(mac.toUpperCase()).waitFor();
  await list.getByText("暂停接入").waitFor();
});

test("拉黑后设备行暂时消失, 确认弹窗和黑名单沿用别名", async t => {
  const alias = "客厅电视";
  const { page, button } = await open(t, 390, { alias, writes: [] });
  let blocked = false;
  await page.route("**/api/session/device-blocks", route => {
    if (route.request().method() === "PUT") blocked = true;
    return route.fulfill({ json: { devices: blocked ? [{ mac, note: "" }] : [] } });
  });
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: blocked ? [] : [{ ...device, alias }] },
  }));
  await deviceAction(page, "拉黑", "tap");
  await page.getByRole("dialog", { name: "拉黑设备" }).getByText(alias).waitFor();
  await button("确认拉黑").tap();
  await page.getByText("暂无在线设备").waitFor();
  await button("黑名单").tap();
  await page.getByRole("dialog", { name: "黑名单" }).getByText(alias).waitFor();
});

test("删除代理分组时按别名和 MAC 定位正在使用的设备", async t => {
  const alias = "书房电脑";
  const { page, button } = await open(t, 320, { alias, writes: [] });
  const proxy = proxyState();
  proxy.devices = [{ mac, mode: "global", target: "g0", revision: "a".repeat(32) }];
  await page.route("**/api/session/proxy", route => route.fulfill({ json: proxy }));
  await page.evaluate(() => { location.hash = "proxy-groups"; });
  await page.getByRole("tab", { name: "工作", exact: true }).tap();
  await button("删除").tap();
  const dialog = page.getByRole("dialog", { name: "删除分组" });
  await dialog.getByText(alias).waitFor();
  await dialog.getByText(mac.toUpperCase()).waitFor();
  assert.ok(await dialog.getByRole("button", { name: "删除" }).isDisabled());
});
