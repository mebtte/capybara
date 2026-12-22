import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DeviceHostname } from "../../src/api/deviceHostname.ts";
import { deviceAction, deviceDetails } from "./deviceActions.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const device = {
  mac, connection: "wifi", ssid: "home", band: "5g", interface: "phy1-ap0",
  addresses: ["192.168.1.40"], signal: -47, connectedSeconds: 60,
};
const endpoint = "**/api/session/device-hostname*";

async function open(t: TestContext, width: number, state: { current: DeviceHostname; writes: DeviceHostname[] }) {
  const page = await browser.newPage({
    viewport: { width, height: 640 }, isMobile: width < 980, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: [{ ...device, hostname: state.current.hostname || "Mac.lan" }] },
  }));
  await page.route(endpoint, route => {
    if (route.request().method() === "GET") return route.fulfill({ json: state.current });
    const body = route.request().postDataJSON();
    state.writes.push(body);
    if (body.revision !== state.current.revision) return route.fulfill({ status: 412, json: state.current });
    state.current = { mac, hostname: body.hostname, revision: String(state.writes.length).padStart(32, "0") };
    return route.fulfill({ json: state.current });
  });
  await page.evaluate(() => { location.hash = "devices"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog", { name: "修改设备名" });
  const field = dialog.getByRole("textbox", { name: "设备名", exact: true });
  const row = page.locator(".device-summary");
  return { page, button, dialog, field, row };
}

test("桌面与手机修改设备名, 过期版本保留草稿, 重新确认后可恢复自动识别", async t => {
  const initial = { mac, hostname: "", revision: "a".repeat(32) };
  const state = { current: initial, writes: [] as DeviceHostname[] };
  const desktop = await open(t, 1280, state);
  const phone = await open(t, 320, state);
  await deviceAction(desktop.page, "修改设备名", "click");
  await deviceAction(phone.page, "修改设备名", "tap");
  const long = "x".repeat(63);
  assert.equal(await desktop.field.inputValue(), "");
  await phone.dialog.getByText(/Mac.lan/).waitFor();
  await desktop.field.fill(long);
  await phone.field.fill("1h");
  assert.equal(await phone.button("保存").isDisabled(), true);
  await phone.dialog.getByText(/租期/).waitFor();
  await phone.field.fill("jupiter");
  await desktop.button("保存").click();
  await desktop.dialog.waitFor({ state: "hidden" });
  await desktop.row.getByText(long).waitFor();
  const latest = state.current.revision;
  await phone.button("保存").tap();
  await phone.dialog.getByText(long).waitFor();
  assert.equal(await phone.field.inputValue(), "jupiter");
  assert.ok(await phone.dialog.evaluate(node => node.scrollWidth <= node.clientWidth + 1));
  assert.equal(state.writes.length, 2);
  await phone.button("确认保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  await phone.row.getByText("jupiter").waitFor();
  await phone.row.getByText(device.addresses[0]).waitFor();
  await deviceDetails(phone.page).getByText("jupiter").waitFor();
  const saved = state.current.revision;
  await deviceAction(phone.page, "修改设备名", "tap");
  assert.equal(await phone.field.inputValue(), "jupiter");
  await phone.field.fill("");
  await phone.button("保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  await phone.row.getByText("Mac.lan").waitFor();
  assert.deepEqual(state.writes, [
    { ...initial, hostname: long }, { ...initial, hostname: "jupiter" },
    { mac, hostname: "jupiter", revision: latest }, { mac, hostname: "", revision: saved },
  ]);
});

test("设备列表只展示和搜索当前设备信息, 兼容旧版设备响应", async t => {
  const current = { mac, hostname: "living-room", revision: "a".repeat(32) };
  const { page, row } = await open(t, 1280, { current, writes: [] });
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: [{ ...device, hostname: "study-pc", note: "旧设备备注" }] },
  }));
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await row.getByText("study-pc").waitFor();
  assert.deepEqual(await page.locator(".device-columns span").allTextContents(), ["设备", "连接方式", "在线时长", "实时速率", "近3天流量"]);
  assert.doesNotMatch(await row.innerText(), /旧设备备注/);
  const search = page.getByLabel("搜索设备");
  await search.fill("旧设备备注");
  await page.getByText("没有匹配的设备").waitFor();
  await search.fill("Study");
  await row.getByText("study-pc").waitFor();
});

test("设备名读取失败后可重试, 同名冲突可修改, 登录过期回到登录页", async t => {
  const current = { mac, hostname: "", revision: "a".repeat(32) };
  const { page, button, field, dialog } = await open(t, 390, { current, writes: [] });
  let count = 0;
  await page.route(endpoint, route => {
    switch (++count) {
      case 1: return route.fulfill({ status: 423 });
      case 2: return route.fulfill({ json: current });
      case 3: return route.fulfill({ status: 409 });
      default: return route.fulfill({ status: 401 });
    }
  });
  await deviceAction(page, "修改设备名", "tap");
  await dialog.getByText(/待应用/).waitFor();
  await button("重新加载").tap();
  await field.fill("jupiter");
  await button("保存").tap();
  await dialog.getByText(/该设备名已被占用/).waitFor();
  assert.equal(await field.inputValue(), "jupiter");
  await field.fill("jupiter-2");
  await button("保存").tap();
  await page.getByLabel("root 密码").waitFor();
});
