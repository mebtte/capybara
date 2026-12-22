import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DeviceIP, DeviceIPUpdate } from "../../src/api/deviceIP.ts";
import { deviceAction, deviceDetails } from "./deviceActions.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const live = "192.168.240.153";
const device = {
  mac, hostname: "MacBook-Pro", connection: "wifi", ssid: "青青草原", band: "5g",
  interface: "phy1-ap0", addresses: [live, "fd00::2"], signal: -47, connectedSeconds: 60,
};
const endpoint = "**/api/session/device-ip*";
const initial = {
  mac, ip: "", revision: "a".repeat(32),
  subnets: [{ cidr: "192.168.240.0/24", gateway: "192.168.240.1" }],
};

async function open(t: TestContext, width: number, state: { current: DeviceIP; writes: DeviceIPUpdate[] },
  addresses = device.addresses) {
  const page = await browser.newPage({
    viewport: { width, height: 568 }, isMobile: width < 980, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({
    json: { devices: [{ ...device, addresses, fixedIp: state.current.ip || undefined }] },
  }));
  await page.route(endpoint, route => {
    if (route.request().method() === "GET") return route.fulfill({ json: state.current });
    const body = route.request().postDataJSON();
    state.writes.push(body);
    if (body.revision !== state.current.revision) return route.fulfill({ status: 412, json: state.current });
    state.current = { ...state.current, ip: body.ip, revision: String(state.writes.length).padStart(32, "0") };
    return route.fulfill({ json: state.current });
  });
  await page.evaluate(() => { location.hash = "devices"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog", { name: /固定 IP/ });
  const field = dialog.getByRole("textbox", { name: "固定 IPv4 地址" });
  const row = page.locator(".device-summary");
  return { page, button, dialog, field, row };
}

test("桌面和手机同时修改固定 IP, 冲突保留预填地址, 重新确认后支持取消固定", async t => {
  const state = { current: initial, writes: [] as DeviceIPUpdate[] };
  const desktop = await open(t, 1280, state);
  const phone = await open(t, 320, state);
  await deviceAction(desktop.page, "设置固定 IP", "click");
  await deviceAction(phone.page, "设置固定 IP", "tap");
  assert.equal(await desktop.field.inputValue(), live);
  await phone.dialog.getByText(/私有 WiFi 地址/).waitFor();
  await phone.field.fill("192.168.240.1");
  await phone.dialog.getByText(/路由器网关/).waitFor();
  assert.equal(await phone.button("保存").isDisabled(), true);
  const reserved = "192.168.240.185";
  await phone.field.fill(reserved);
  await phone.button("保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  const details = deviceDetails(phone.page);
  await details.getByText(reserved).waitFor();
  await details.getByText("fd00::2").waitFor();
  await details.getByRole("button", { name: "关闭" }).tap();
  await phone.row.getByText(live, { exact: true }).waitFor();
  assert.ok(!(await phone.row.innerText()).includes(reserved));
  const search = phone.page.getByLabel("搜索设备");
  await search.fill(reserved);
  await phone.row.getByText(device.hostname).waitFor();
  const latest = state.current.revision;
  await desktop.button("保存").click();
  await desktop.dialog.getByText(reserved).waitFor();
  await desktop.dialog.getByRole("alert").getByText(/已变化/).waitFor();
  assert.equal(await desktop.field.inputValue(), live);
  assert.equal(state.writes.length, 2);
  await desktop.button("确认保存").click();
  await desktop.dialog.waitFor({ state: "hidden" });
  await deviceDetails(desktop.page).getByRole("button", { name: "编辑固定 IP" }).waitFor();
  const confirmed = state.current.revision;
  await deviceAction(desktop.page, "编辑固定 IP", "click");
  assert.equal(await desktop.field.inputValue(), live);
  await desktop.button("取消固定").click();
  assert.equal(state.writes.length, 3);
  await desktop.button("确认取消固定").click();
  await desktop.dialog.waitFor({ state: "hidden" });
  await deviceDetails(desktop.page).getByRole("button", { name: "设置固定 IP" }).waitFor();
  assert.deepEqual(state.writes, [
    { mac, ip: reserved, revision: initial.revision }, { mac, ip: live, revision: initial.revision },
    { mac, ip: live, revision: latest }, { mac, ip: "", revision: confirmed },
  ]);
});

test("仅预填可用子网内的地址, 读取失败可重试, 占用时可修改, 登录过期回到登录页", async t => {
  const { page, button, field, dialog } = await open(t, 390, { current: initial, writes: [] },
    ["fd00::2", "192.168.1.9", live]);
  await page.route(endpoint, route => route.fulfill({ status: 423 }), { times: 1 });
  await deviceAction(page, "设置固定 IP", "tap");
  await dialog.getByText(/待应用/).waitFor();
  await button("重新加载").tap();
  assert.equal(await field.inputValue(), live);
  await page.route(endpoint, route => route.fulfill({ status: 409 }), { times: 1 });
  await button("保存").tap();
  await dialog.getByText(/已被占用/).waitFor();
  assert.equal(await field.inputValue(), live);
  await field.fill("192.168.240.202");
  await page.route(endpoint, route => route.fulfill({ status: 401 }), { times: 1 });
  await button("保存").tap();
  await page.getByLabel("root 密码").waitFor();
});

test("手机上解除旧网段的绑定, 冲突显示最新 IP, 无可用子网时允许重新读取", async t => {
  const state = { current: { ...initial, ip: "192.168.241.99", subnets: [] }, writes: [] as DeviceIPUpdate[] };
  const { page, button, field, dialog } = await open(t, 320, state, []);
  await deviceAction(page, "编辑固定 IP", "tap");
  await dialog.getByText(/暂无可用网段/).waitFor();
  assert.equal(await field.inputValue(), state.current.ip);
  assert.ok(!await field.isEditable());
  await button("取消固定").tap();
  await button("撤销").tap();
  assert.equal(await field.inputValue(), state.current.ip);
  await button("取消固定").tap();
  state.current = { ...state.current, ip: "192.168.241.200", revision: "b".repeat(32) };
  await button("确认取消固定").tap();
  await dialog.getByText(state.current.ip).waitFor();
  assert.equal(await field.inputValue(), "");
  assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await button("确认取消固定").tap();
  await dialog.waitFor({ state: "hidden" });
  await deviceAction(page, "设置固定 IP", "tap");
  await dialog.getByText(/暂无可用网段/).waitFor();
  assert.equal(await button("保存").count(), 0);
  state.current = initial;
  await button("重新加载").tap();
  await dialog.getByText(initial.subnets[0].cidr).waitFor();
  assert.equal(await field.inputValue(), "");
  assert.equal(await button("保存").isDisabled(), true);
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
});

test("设备切换网络后按最新子网校验原草稿, 保留其他设备信息", async t => {
  const state = { current: initial, writes: [] as DeviceIPUpdate[] };
  const { page, button, field, dialog, row } = await open(t, 390, state);
  await deviceAction(page, "设置固定 IP", "tap");
  await field.fill("192.168.240.100");
  state.current = { ...initial, subnets: [{ cidr: "10.0.0.0/24", gateway: "10.0.0.1" }] };
  await page.route(endpoint, route => route.fulfill({ status: 416 }), { times: 1 });
  await button("保存").tap();
  await button("重新加载").tap();
  await dialog.getByText("10.0.0.0/24").waitFor();
  assert.equal(await field.inputValue(), "192.168.240.100");
  assert.equal(await button("保存").isDisabled(), true);
  await field.fill("10.0.0.50");
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await deviceDetails(page).getByText("10.0.0.50").waitFor();
  await deviceDetails(page).getByText(device.ssid).waitFor();
  await row.getByText(device.hostname).waitFor();
  await row.getByText(live).waitFor();
  assert.deepEqual(state.writes, [{ mac, ip: "10.0.0.50", revision: initial.revision }]);
});
