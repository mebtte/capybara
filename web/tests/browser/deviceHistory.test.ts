import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { Device } from "../../src/api/devices.ts";
import { deviceAction, deviceDetails } from "./deviceActions.ts";
import { openRouter } from "./router.ts";
import { compactChoices } from "./compactChoices.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const mac = "02:12:34:56:78:9a";
const revision = "c".repeat(32);
const routerTime = "2026-12-20T09:10:11+08:00";
const offline: Device = {
  mac, hostname: "tablet", connection: "wifi", band: "5g", ssid: "书房", interface: "phy0-ap0",
  online: false, addresses: [], lastAddresses: ["192.168.1.30", "fd00::3"],
  lastSeen: Date.parse(routerTime) / 1000 - 3 * 86400, signal: null, connectedSeconds: null, forgetRevision: revision,
};
const online: Device = {
  mac: "02:12:34:56:78:9b", hostname: "Desktop", connection: "wired", ssid: "", interface: "lan1",
  online: true, addresses: ["192.168.1.23"], signal: null, connectedSeconds: null,
};
const configured: Device = {
  mac: "02:12:34:56:78:9c", hostname: "printer", online: false, connection: "unknown", ssid: "", interface: "",
  addresses: [], fixedIp: "192.168.1.70", signal: null, connectedSeconds: null, forgetRevision: revision,
};

async function open(t: TestContext, width: number, devices: Device[], blocked = false, showOffline = true) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN",
    timezoneId: "UTC", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  await page.route("**/api/session/devices", route => route.fulfill({ json: { devices, routerTime, timeZone: "Asia/Shanghai" } }));
  await page.route("**/api/session/device-blocks", route => route.fulfill({
    json: { devices: blocked ? [{ mac, note: "禁止访问" }] : [] },
  }));
  await page.evaluate(() => { location.hash = "devices"; });
  await page.getByRole("heading", { name: "设备管理" }).waitFor();
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const trigger = button("离线设备 " + devices.filter(d => !d.online).length);
  await trigger.waitFor();
  const history = page.getByRole("dialog", { name: "离线设备" });
  if (showOffline) {
    await trigger.tap();
    await history.waitFor();
  }
  const rows = (showOffline ? history : page.locator("main")).locator(".device-summary");
  const details = deviceDetails(page);
  return { page, history, details, rows, button, trigger, dialog: page.getByRole("dialog", { name: "忘记设备" }) };
}

test("手机连接方式使用下拉菜单, 保留分组数量和触控高度", async t => {
  const devices = ["", "", "客厅", "客厅", "书房"].map((ssid, i) => ({
    ...online, mac: "02:12:34:56:78:0" + i, ssid, connection: ssid ? "wifi" as const : "wired" as const,
  }));
  const { page, rows } = await open(t, 320, devices, false, false);
  const picker = compactChoices(page, page.locator(".device-networks"), "连接方式");
  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 844 });
    const rects = await page.locator(".device-networks button").evaluateAll(buttons =>
      buttons.map(b => ({ top: b.offsetTop, height: b.offsetHeight, width: b.offsetWidth })));
    assert.equal(rects.length, 1);
    assert.ok(rects.every(r => r.top === rects[0].top && r.height >= 40 && r.width >= 40), JSON.stringify(rects));
  }
  assert.deepEqual(await picker.names(), ["全部5", "有线2", "客厅2", "书房1"]);
  await picker.choose("书房 1");
  assert.equal(await rows.count(), 1);
});

test("窄屏设备入口移至内容区, 主列表和离线弹窗筛选互相独立", async t => {
  const { page, history, rows, button, trigger } = await open(t, 1280, [online, offline], false, false);
  assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["Desktop"]);
  assert.equal(await page.getByRole("group", { name: "在线状态" }).count(), 0);
  for (const width of [320, 360, 390, 600, 601, 780, 781, 980, 981, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    const [a, b] = await Promise.all([trigger.boundingBox(), button("黑名单").boundingBox()]);
    assert.ok(a && b && a.x + a.width < b.x && a.y === b.y && a.height >= 40 && b.height >= 40);
    assert.equal(await trigger.evaluate(el => !!el.closest(".page-header")), width > 600);
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".header-inner, .device-list")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)), String(width));
  }
  await button("有线 1").tap();
  await page.getByLabel("搜索设备").fill("Desktop");
  await trigger.tap();
  await history.getByText("tablet").waitFor();
  assert.equal(await history.getByRole("button", { name: /^有线 / }).count(), 0);
  await history.getByLabel("搜索设备").fill("书房");
  await button("关闭").tap();
  await history.waitFor({ state: "hidden" });
  assert.equal(await page.getByLabel("搜索设备").inputValue(), "Desktop");
  assert.equal(await button("有线 1").getAttribute("aria-pressed"), "true");
});

for (const width of [320, 1280]) {
  test(`${width}px 在线和离线列表按 MAC 显示近7天流量合计, 区分零流量和缺失数据`, async t => {
    const devices = [online, offline, configured];
    const { page, button, trigger } = await open(t, width, devices, false, false);
    async function checkTraffic(device: Device, expected: string) {
      const cell = button(device.hostname).locator(".device-traffic").filter({ hasText: expected });
      await cell.waitFor();
      if (width === 320) assert.equal(await cell.innerText(), "近7天 " + expected);
      assert.ok(await cell.evaluate(el => [el, el.closest(".device-summary")!].every(
        item => item.scrollWidth <= item.clientWidth + 1,
      )));
    }

    // 首次响应缺少流量统计, 设备列表刷新后以最新快照为准.
    await checkTraffic(online, "—");
    const traffic7d = { [configured.mac]: 0, [offline.mac]: 1023.75 * 1024 ** 2, [online.mac]: 1.5 * 1024 ** 3 };
    await page.route("**/api/session/devices", route => route.fulfill({ json: { devices, routerTime, traffic7d } }));
    await button("刷新").tap();
    await checkTraffic(online, "1.5 GB");
    await trigger.tap();
    await checkTraffic(offline, "1023.75 MB");
    await checkTraffic(configured, "0 B");
  });

  test(`${width}px 在线和离线设备独立按近7天流量排序, 筛选和刷新后保持排序`, async t => {
    const phone = { ...online, mac: "02:12:34:56:78:9d", hostname: "Phone" };
    const other = { ...phone, mac: "02:12:34:56:78:9e", hostname: "Phone5" };
    const devices = [online, phone, other, configured, offline];
    const { page, button, trigger, rows, history, details } = await open(t, width, devices, false, false);
    const traffic7d = { [phone.mac]: 0, [other.mac]: 900, [configured.mac]: 1, [offline.mac]: 2 };
    await page.route("**/api/session/devices", route => route.fulfill({ json: { devices, routerTime, traffic7d } }));
    await button("刷新").tap();
    await rows.locator(".device-traffic").filter({ hasText: "900 B" }).waitFor();
    const sort = button("近7天流量从高到低");
    const names = () => rows.locator(".device-identity").allTextContents();
    assert.equal(await sort.getAttribute("aria-pressed"), "false");
    await sort.tap();
    assert.deepEqual(await names(), ["Phone5", "Phone", "Desktop"]);
    const search = page.getByLabel("搜索设备");
    await search.fill("phone");
    assert.deepEqual(await names(), ["Phone5", "Phone"]);
    traffic7d[phone.mac] = 1024;
    await button("刷新").tap();
    await rows.first().locator(".device-traffic").filter({ hasText: "1 KB" }).waitFor();
    await search.fill("");
    assert.deepEqual(await names(), ["Phone", "Phone5", "Desktop"]);

    await trigger.tap();
    await history.waitFor();
    const offlineSort = history.getByRole("button", { name: "近7天流量从高到低" });
    assert.equal(await offlineSort.getAttribute("aria-pressed"), "false");
    await offlineSort.tap();
    const first = history.locator(".device-summary").first();
    await first.getByText("tablet").tap();
    await details.getByText(mac.toUpperCase()).waitFor();
    await details.getByRole("button", { name: "关闭" }).tap();
    await history.getByRole("button", { name: "关闭" }).tap();
    await history.waitFor({ state: "hidden" });
    assert.equal(await sort.getAttribute("aria-pressed"), "true");
    await sort.tap();
    assert.deepEqual(await names(), ["Desktop", "Phone", "Phone5"]);
  });

  test(`${width}px 多条件筛选离线设备, 展示路由器时间和上次地址, 可设置固定 IP 和限速`, async t => {
    const { page, rows, button, history, details } = await open(t, width, [online, offline, configured]);
    assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["tablet", "printer"]);
    await rows.first().getByText("最后在线 3 天前").waitFor();
    await rows.first().getByText("上次 IP 192.168.1.30").waitFor();
    assert.doesNotMatch(await rows.first().innerText(), /书房|fd00::3|phy0-ap0/);
    await rows.last().getByText("暂无连接记录").waitFor();
    await rows.last().getByText("固定 IP 192.168.1.70").waitFor();
    await history.getByText(/超过 180 天.*永久保留.*流量统计单独保留 90 天/).waitFor();
    assert.ok(await page.evaluate(() =>
      [document.documentElement, ...document.querySelectorAll(".device-list, .device-summary, .device-filters")]
        .every(el => el.scrollWidth <= el.clientWidth + 1)));
    if (width < 980) {
      assert.ok(await page.locator(".device-filters button").evaluateAll(items =>
        items.every(item => item.clientHeight >= 40)));
    }
    const connections = compactChoices(page, history, "连接方式");
    await connections.choose("书房 1");
    assert.equal(await rows.count(), 1);
    const search = history.getByLabel("搜索设备");
    await search.fill("192.168.1.23");
    await page.getByText("没有匹配的设备").waitFor();
    await search.fill("FD00::3");
    // 点击地址也能打开整行对应的详情. 子弹窗逐层返回后保留筛选条件.
    assert.equal(await button("tablet").getAttribute("aria-haspopup"), "dialog");
    await rows.getByText("上次 IP 192.168.1.30").tap();
    const facts = details.locator(".device-facts");
    await facts.getByText("2026-12-17 09:10:11").waitFor();
    await facts.getByText("书房", { exact: true }).waitFor();
    await facts.getByText("192.168.1.30").waitFor();
    await facts.getByText("fd00::3").waitFor();
    await details.getByText("流量统计", { exact: true }).waitFor();
    await button("修改限速").waitFor();
    assert.doesNotMatch(await details.innerText(), /实时速率|信号强度|连接时长/);
    assert.ok(await details.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await page.route("**/api/session/device-ip?*", route => route.fulfill({ json: {
      mac, ip: "", revision, subnets: [{ cidr: "192.168.1.0/24", gateway: "192.168.1.1" }],
    } }));
    await details.getByRole("button", { name: "设置固定 IP" }).tap();
    await page.getByText("上次 IPv4 192.168.1.30").waitFor();
    assert.equal(await page.getByRole("textbox", { name: "固定 IPv4 地址" }).inputValue(), "");
    assert.ok(await button("保存").isDisabled());
    await page.getByRole("dialog", { name: "设置固定 IP" }).getByText("取消", { exact: true }).tap();
    await details.getByRole("button", { name: "修改限速" }).tap();
    await page.getByRole("dialog", { name: /修改限速/ }).waitFor();
    await page.getByRole("dialog", { name: "修改限速" }).getByText("取消", { exact: true }).tap();
    await details.getByRole("button", { name: "关闭" }).tap();
    await history.waitFor();
    assert.equal(await search.inputValue(), "FD00::3");
    await connections.selected(width <= 740 ? "书房" : "书房 1");
    assert.equal(await rows.count(), 1);
  });
}

test("设备重连和离线时详情跟随同一 MAC, 记录移除后回到离线列表", async t => {
  const devices = [offline, configured];
  const { page, button, rows, details } = await open(t, 390, devices);
  const refresh = () => page.evaluate(() => { document.dispatchEvent(new Event("visibilitychange")); });
  await button("tablet").tap();
  await details.getByRole("button", { name: "忘记设备" }).waitFor();

  // 另一台同名设备占据原来的位置, 当前设备改名并切换到有线连接.
  devices[0] = { ...configured, hostname: "tablet" };
  devices[1] = { ...online, mac, hostname: "docked" };
  await refresh();
  await details.getByText("在线", { exact: true }).waitFor();
  await details.getByText("docked").waitFor();
  await details.getByText(mac.toUpperCase()).waitFor();
  await details.getByText(online.addresses[0]).waitFor();
  await details.getByText("实时速率").waitFor();
  assert.equal(await button("忘记设备").count(), 0);

  devices[1] = offline;
  await refresh();
  await details.getByText("离线", { exact: true }).waitFor();
  await details.getByRole("button", { name: "忘记设备" }).waitFor();
  assert.equal(await details.getByText("实时速率").count(), 0);
  devices.pop();
  await refresh();
  await details.waitFor({ state: "hidden" });
  await rows.getByText("tablet").waitFor();
  assert.equal(await details.count(), 0);
});

test("两端忘记同一台离线设备, 过期版本被拒绝, 用户核对最新状态后重新确认", async t => {
  const devices = [offline];
  const desktop = await open(t, 1280, devices);
  const phone = await open(t, 320, devices);
  const writes: unknown[] = [];
  for (const { page, dialog } of [desktop, phone]) {
    await page.route("**/api/session/device-forget", route => {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.revision !== devices[0]?.forgetRevision) return route.fulfill({ status: 412 });
      devices.length = 0;
      return route.fulfill({ status: 204 });
    });
    await deviceAction(page, "忘记设备", "tap");
    await dialog.getByText(/设备名.*固定 IP.*限速.*流量统计/).waitFor();
  }
  assert.deepEqual(writes, []);
  await desktop.button("确认忘记").tap();
  await desktop.history.getByText("暂无离线设备").waitFor();
  // 另一端保留最初的确认快照, 同一 MAC 已重新接入并离线.
  const latest = "d".repeat(32);
  devices.push({ ...offline, hostname: "new-tablet", forgetRevision: latest });
  await phone.button("确认忘记").tap();
  await phone.dialog.getByRole("alert").getByText(/已变化/).waitFor();
  await phone.button("返回列表").tap();
  await phone.rows.getByText("new-tablet").waitFor();
  await deviceAction(phone.page, "忘记设备", "tap");
  await phone.dialog.getByText(/new-tablet/).waitFor();
  await phone.button("确认忘记").tap();
  await phone.history.getByText("暂无离线设备").waitFor();
  assert.deepEqual(writes, [{ mac, revision }, { mac, revision }, { mac, revision: latest }]);
});

test("拉黑设备永久保留, 详情可查看名单及修改配置", async t => {
  const { page, rows, details } = await open(t, 320, [{
    ...offline, blocked: true, lastSeen: offline.lastSeen! - 180 * 86400, forgetRevision: undefined,
  }], true);
  await rows.getByText("已拉黑").waitFor();
  await rows.getByText("最后在线 183 天前").waitFor();
  await rows.tap();
  for (const name of ["设置设备别名", "修改设备名", "设置固定 IP"]) {
    await details.getByRole("button", { name, exact: true }).waitFor();
  }
  assert.equal(await details.getByRole("button", { name: /^(忘记设备|拉黑)$/ }).count(), 0);
  await details.getByRole("button", { name: "查看黑名单" }).tap();
  await page.getByRole("dialog", { name: "黑名单" }).getByText(/拉黑期间永久保留/).waitFor();
  await page.getByText("禁止访问").waitFor();
});

test("仅有配置的设备支持手动忘记, 清理待恢复时引导前往设置页", async t => {
  const { page, button, dialog } = await open(t, 320, [configured]);
  await page.route("**/api/session/device-forget", route => route.fulfill({ status: 424 }));
  await deviceAction(page, "忘记设备", "tap");
  await dialog.getByText("固定 IP 192.168.1.70").waitFor();
  await button("确认忘记").tap();
  await dialog.getByRole("alert").getByText(/请到设置页/).waitFor();
  await button("返回列表").tap();
});

test("拉黑后立即同步行状态和详情, 解禁后取得新版本再开放清理", async t => {
  const { page, rows, button, details } = await open(t, 390, [{ ...offline, blocked: false }]);
  const refreshed = Promise.withResolvers<void>();
  let blocked = false;
  await page.route("**/api/session/device-blocks", route => {
    if (route.request().method() === "PUT") blocked = route.request().postDataJSON().blocked;
    return route.fulfill({ json: { devices: blocked ? [{ mac, note: "" }] : [] } });
  });
  await page.route("**/api/session/devices", async route => {
    if (!blocked) await refreshed.promise;
    return route.fulfill({ json: { routerTime, devices: [{
      ...offline, blocked, hostname: blocked ? "tablet" : "unblocked", forgetRevision: blocked ? undefined : "b".repeat(32),
    }] } });
  });
  await deviceAction(page, "拉黑", "tap");
  await button("确认拉黑").tap();
  await details.getByRole("button", { name: "查看黑名单" }).waitFor();
  await details.getByRole("button", { name: "关闭" }).tap();
  await rows.getByText("已拉黑").waitFor();
  await deviceAction(page, "查看黑名单", "tap");
  await button("取消拉黑").tap();
  await page.getByText("暂无拉黑设备").waitFor();
  await page.getByRole("dialog", { name: "黑名单" }).getByRole("button", { name: "关闭" }).tap();
  await details.getByRole("button", { name: "拉黑", exact: true }).waitFor();
  assert.equal(await button("忘记设备").count(), 0);
  refreshed.resolve();
  await details.getByText("unblocked").waitFor();
  await details.getByRole("button", { name: "忘记设备" }).tap();
  await page.getByRole("dialog", { name: "忘记设备" }).getByText("取消", { exact: true }).tap();
  await details.getByRole("button", { name: "关闭" }).tap();
  await rows.getByText("unblocked").waitFor();
  assert.equal(await rows.getByText("已拉黑").count(), 0);
});

for (const width of [320, 390, 1280]) {
  test(`${width}px 在线设备按 WiFi 分组, 合并同名双频并支持搜索, 兼容长名称`, async t => {
    const ssid = "W".repeat(32);
    const wifi: Device = { ...online, mac: "02:12:34:56:78:9d", connection: "wifi", ssid: offline.ssid, band: "2g", hostname: "Phone" };
    const devices: Device[] = [
      online, wifi, { ...wifi, mac: "02:12:34:56:78:9e", ssid, hostname: "TV" },
      { ...wifi, mac: "02:12:34:56:78:9f", ssid: "", hostname: "Watch" },
      { ...wifi, mac: "02:12:34:56:78:90", band: "5g", hostname: "Phone5" }, offline,
    ];
    const { page, rows, button } = await open(t, width, devices, false, false);
    const connections = page.getByRole("group", { name: "连接方式" });
    const mobile = width <= 740;
    const picker = compactChoices(page, connections, "连接方式");
    const options = connections.getByRole("button");
    if (mobile) await picker.trigger.tap();
    const menu = picker.menu;
    const labels = await (mobile ? menu.getByRole("menuitemradio") : options).locator("bdi").allTextContents();
    assert.deepEqual(labels.slice(0, 2), ["全部", "有线"]);
    assert.deepEqual(labels.slice(2).sort(), [ssid, "书房", "未识别 WiFi"].sort());
    const offsets = await (mobile ? menu.getByRole("menuitemradio") : options).evaluateAll(items => items.map(el => {
      const label = el.querySelector("bdi")!;
      const box = el.querySelector("svg")?.getBoundingClientRect();
      const center = label.getBoundingClientRect().top + parseFloat(getComputedStyle(label).lineHeight) / 2;
      return { offset: box ? box.top + box.height / 2 - center : 0, fits: el.scrollWidth <= el.clientWidth + 1, height: el.clientHeight };
    }));
    assert.ok(offsets.every(({ offset, fits, height }) => Math.abs(offset) <= 1 && fits && height >= 40), JSON.stringify(offsets));
    if (mobile) {
      await page.keyboard.press("Escape");
      await menu.waitFor({ state: "hidden" });
    }
    await picker.choose("书房 2");
    assert.deepEqual(await rows.locator(".device-identity").allTextContents(), ["Phone", "Phone5"]);
    await page.getByLabel("搜索设备").fill("phone5");
    await rows.getByText("Phone5").waitFor();
    assert.equal(await rows.count(), 1);
    await page.getByLabel("搜索设备").fill("");
    await picker.choose(ssid + " 1");
    await rows.getByText("TV").waitFor();
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".device-list, .device-summary, .device-networks")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)));
    await picker.choose("全部 5");
    assert.equal(await rows.count(), 5);
    await picker.choose("有线 1");
    await rows.getByText("Desktop").waitFor();

    // 最后一台有线设备离开时切回全部, 重新接入后保持选择.
    devices.shift();
    await button("刷新").tap();
    await picker.selected(mobile ? "全部" : "全部 4");
    if (mobile) assert.equal((await picker.names()).some(name => name.startsWith("有线")), false);
    else assert.equal(await connections.getByRole("button", { name: /^有线 / }).count(), 0);
    assert.equal(await rows.count(), 4);
    devices.unshift(online);
    await button("刷新").tap();
    await rows.getByText("Desktop").waitFor();
    await picker.selected(mobile ? "全部" : "全部 5");
    assert.equal(await rows.count(), 5);
  });
}
