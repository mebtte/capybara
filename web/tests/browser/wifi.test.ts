import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { mt6000WithSharedWiFi, simulateWiFi } from "../../dev/wifiSimulation.ts";
import { SessionError } from "../../src/api/session.ts";
import { validRadios } from "../../src/api/wifiValidation.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

// 用同一份模拟配置响应写入和关闭弹窗后的 GET, 同时记录浏览器真正发出的请求.
async function wifi(t: TestContext, width = 375, api = simulateWiFi()) {
  const page = await browser.newPage({
    viewport: { width, height: 740 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const writes: unknown[] = [];
  const failures: (number | "recovered")[] = [];
  await page.route(/\/api\/session\/wifi(?:-radio)?$/, async route => {
    const req = route.request();
    if (req.method() === "GET") return route.fulfill({ json: await api.loadWiFi() });
    const body = req.postDataJSON();
    writes.push({ method: req.method(), body });
    const failure = failures.shift();
    if (failure === "recovered") return route.fulfill({ status: 409, headers: { "X-Capybara-WiFi-Recovered": "1" } });
    if (failure) return route.fulfill({ status: failure });
    if (req.url().endsWith("/wifi-radio")) {
      const radio = (await api.loadWiFi())!.radios.find(r => r.id === body.id);
      if (!radio || radio.settings?.revision !== body.revision) return route.fulfill({ status: 409 });
      return route.fulfill({ json: await api.setWiFiRadio(radio, body) });
    }
    if (req.method() === "POST") {
      const [radio, secondary] = Array.isArray(body.radio) ? body.radio : [body.radio];
      const json = await api.addWiFi({ ...body, radio, secondary });
      return route.fulfill({ json });
    }
    // 以请求中的原始频段还原弹窗快照, 让模拟器与最新分组核对. 目标频段单独交给编辑操作.
    const { id, revision, radio, ssid, expectedRadios } = body;
    if (!validRadios(expectedRadios) || !expectedRadios.includes(radio)) return route.fulfill({ status: 400 });
    const current = (await api.loadWiFi())!.networks.find(n => n.id === id);
    if (!current) return route.fulfill({ status: 409 });
    const network = {
      ...current, ...(body.expectedAccess ?? body.update?.access?.expectedAccess),
      revision, radio, ssid, secondary: expectedRadios.find((value: string) => value !== radio),
    };
    try {
      const json = req.method() === "DELETE" ? await api.deleteWiFi(network)
        : req.method() === "PUT" ? await api.setWiFiAccess(network, body.internet, body.lan, body.admin)
        : await api.updateWiFi(network, body.update ?? body);
      return route.fulfill({ json });
    } catch (error) {
      if (error instanceof SessionError) return route.fulfill({ status: error.status });
      throw error;
    }
  });
  await page.evaluate(() => { location.hash = "wifi"; });
  const rows = page.locator(".wifi-network");
  await rows.first().waitFor();
  const dialog = page.getByRole("dialog", { name: /^(添加 WiFi|编辑 WiFi|删除 WiFi|编辑无线网卡)$/ });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const name = dialog.getByPlaceholder("最多 32 个 UTF-8 字节");
  return { page, rows, dialog, name, button, writes, failures };
}

const revision = "0".repeat(32);
const changed = "1".padStart(32, "0");
const ref = { id: "home", revision, radio: "radio0", ssid: "客厅", expectedRadios: ["radio0", "radio1"] };
const single = { id: "iot", revision, radio: "radio0", ssid: "智能家居", expectedRadios: ["radio0"] };
const dual = { ...single, revision: changed, expectedRadios: ["radio0", "radio1"] };

async function expandOnPhone(t: TestContext, api: ReturnType<typeof simulateWiFi>) {
  const mobile = await wifi(t, 375, api);
  await mobile.button("智能家居 编辑 WiFi").tap();
  await mobile.dialog.getByText("5 GHz", { exact: true }).tap();
  await mobile.button("保存").tap();
  await mobile.dialog.waitFor({ state: "hidden" });
  assert.deepEqual(mobile.writes, [{ method: "PATCH", body: { ...single, update: { radios: ["radio0", "radio1"] } } }]);
}

test("WiFi 显示健康检查和编辑入口, 编辑多项设置只需一次保存", async t => {
  const { rows, dialog, name, button, writes } = await wifi(t, 320);
  assert.equal(await rows.getByRole("switch").count(), 0);
  assert.equal(await rows.getByRole("button", { name: /编辑 WiFi$/ }).count(), 2);
  assert.equal(await rows.getByRole("button", { name: /健康检查$/ }).count(), 2);
  assert.equal(await rows.first().locator(".wifi-permissions .check").count(), 3);
  assert.equal(await rows.last().locator(".wifi-permissions .close").count(), 3);
  assert.match(await rows.last().textContent() ?? "", /管理页 已关闭/);
  await button("客厅 编辑 WiFi").tap();
  assert.equal(await button("保存").isDisabled(), true);
  await name.fill("新客厅");
  await dialog.getByText("5 GHz", { exact: true }).tap();
  await dialog.getByText("允许访问管理页", { exact: true }).tap();
  await dialog.getByText("启用 WiFi", { exact: true }).tap();
  await dialog.getByText("管理页访问将受影响").waitFor();
  assert.deepEqual(writes, []);
  await button("保存").tap();
  await button("新客厅 编辑 WiFi").waitFor();
  assert.deepEqual(writes, [{ method: "PATCH", body: { ...ref, update: {
    newSSID: "新客厅", radios: ["radio0"], enabled: false,
    access: {
      internet: true, lan: true, admin: false,
      expectedAccess: { gateway: "192.168.240.1", internet: true, lan: true, admin: true },
    },
  } } }]);
  assert.equal(await rows.first().locator(".wifi-permissions .close").count(), 1);
  assert.equal(await rows.first().locator(".wifi-band").count(), 1);
  await rows.first().getByText("已停用").first().waitFor();
});

for (const width of [320, 1280]) {
  test(`${width}px 添加和编辑独立 WiFi 时, 通过管理页开关调整管理权限`, async t => {
    const { rows, dialog, name, button, writes } = await wifi(t, width);
    const title = "允许访问管理页";
    const admin = dialog.getByRole("switch", { name: title, exact: true });
    const hint = dialog.getByText("请仅对可信网络开启.", { exact: true });
    await button("添加 WiFi").tap();
    await name.fill("书房");
    await dialog.getByPlaceholder("8 到 63 个 ASCII 字符").fill("example-123");
    assert.equal(await dialog.getByRole("switch", { name: /管理页/ }).count(), 1);
    assert.equal(await admin.isChecked(), false);
    await dialog.getByText(title, { exact: true }).tap();
    await hint.waitFor();
    await button("保存并应用").tap();
    const row = rows.filter({ hasText: "书房" });
    await row.getByText("管理页 已开启").waitFor();
    assert.ok(await row.locator(".wifi-permissions .chip").evaluateAll(items =>
      items.length === 3 && items.every(item => item.getBoundingClientRect().top === items[0].getBoundingClientRect().top)));
    assert.ok(await row.evaluate(el => el.scrollWidth <= el.clientWidth));
    await button("书房 编辑 WiFi").tap();
    assert.equal(await admin.isChecked(), true);
    await hint.waitFor();
    await dialog.getByText(title, { exact: true }).tap();
    await dialog.getByText("管理页访问将受影响").waitFor();
    await button("保存").tap();
    await row.getByText("管理页 已关闭").waitFor();
    assert.equal(writes.length, 2);
  });

  test(`${width}px 添加开放 WiFi 清空密码, 切回加密时需重新填写`, async t => {
    const { page, rows, dialog, name, button, writes } = await wifi(t, width);
    const password = dialog.getByPlaceholder("8 到 63 个 ASCII 字符");
    const trigger = dialog.locator(".select__trigger");
    const save = button("保存并应用");
    async function selectMode(mode: string) {
      await trigger.tap();
      await page.getByRole("option", { name: mode, exact: true }).tap();
    }
    await button("添加 WiFi").tap();
    await name.fill("访客");
    await trigger.getByText("WPA2+3", { exact: true }).waitFor();
    assert.ok(await save.isDisabled());
    await password.fill("example-123");
    await selectMode("开放 (无密码)");
    await password.waitFor({ state: "hidden" });
    await selectMode("WPA2");
    assert.equal(await password.inputValue(), "");
    assert.ok(await save.isDisabled());
    await selectMode("开放 (无密码)");
    await dialog.getByText("开放网络允许附近的设备直接连接.").waitFor();
    if (width === 320) await dialog.getByText("5 GHz", { exact: true }).tap();
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth));
    await save.tap();
    const guest = rows.filter({ hasText: "访客" });
    await guest.getByText("开放", { exact: true }).waitFor();
    assert.equal(await guest.locator(".wifi-band").count(), width === 320 ? 1 : 2);
    assert.deepEqual(writes, [{ method: "POST", body: {
      radio: width === 320 ? "radio0" : ["radio0", "radio1"], ssid: "访客", encryption: "none",
      enabled: true, internet: true, lan: false, admin: false,
    } }]);
  });

  test(`${width}px 共享热点显示原管理规则, 启用独立网段后由用户选择管理权限`, async t => {
    const api = simulateWiFi(mt6000WithSharedWiFi());
    const { rows, dialog, button, writes } = await wifi(t, width, api);
    const shared = rows.filter({ hasText: "书房" });
    await shared.getByText("管理页沿用系统规则").waitFor();
    assert.doesNotMatch(await shared.textContent() ?? "", /管理页 已(开启|关闭)/);
    assert.ok(await shared.evaluate(el => el.scrollWidth <= el.clientWidth));
    await button("书房 编辑 WiFi").tap();
    await dialog.getByText(/管理页访问沿用 OpenWrt 防火墙规则/).waitFor();
    assert.equal(await dialog.getByLabel("下载限速").count(), 0);
    assert.ok(await button("保存").isDisabled());
    await dialog.getByText("启用独立网段", { exact: true }).tap();
    await dialog.getByLabel("下载限速").waitFor();
    await dialog.getByText(/设备需重新获取 IP 地址/).waitFor();
    await dialog.getByText(/如需继续通过此 WiFi/).waitFor();
    await dialog.getByText("管理页访问将受影响").waitFor();
    const admin = dialog.getByRole("switch", { name: "允许访问管理页" });
    assert.equal(await admin.isChecked(), false);
    const enable = width === 1280;
    if (enable) await dialog.getByText("允许访问管理页", { exact: true }).tap();
    assert.deepEqual(writes, []);
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal((await api.loadWiFi())!.networks.at(-1)?.adminInherited, undefined);
    assert.match(await shared.textContent() ?? "", enable ? /管理页 已开启/ : /管理页 已关闭/);
    assert.equal(writes.length, 1);
  });
}

test("手机添加双频 WiFi 时设置总限速, 电脑读取并单独取消限速", async t => {
  const api = simulateWiFi();
  const phone = await wifi(t, 320, api);
  await phone.button("添加 WiFi").tap();
  await phone.name.fill("访客");
  await phone.dialog.getByPlaceholder("8 到 63 个 ASCII 字符").fill("example-123");
  const download = phone.dialog.getByLabel("下载限速");
  await download.fill("10000.001");
  await phone.dialog.getByText(/限速范围/).waitFor();
  assert.ok(await phone.button("保存并应用").isDisabled());
  await download.fill("12.345");
  await phone.dialog.getByLabel("上传限速").fill("0.001");
  assert.ok(await phone.dialog.locator(".wifi-limit-fields").evaluate(el => el.scrollWidth <= el.clientWidth));
  await phone.button("保存并应用").tap();
  const guest = phone.rows.filter({ hasText: "访客" });
  await guest.getByText("下载限速 12.345 Mbps").waitFor();
  await guest.getByText("上传限速 0.001 Mbps").waitFor();
  assert.ok(await guest.evaluate(el => el.scrollWidth <= el.clientWidth));
  const access = { internet: true, lan: false, admin: false };
  assert.deepEqual(phone.writes, [{ method: "POST", body: {
    radio: ["radio0", "radio1"], ssid: "访客", encryption: "sae-mixed", password: "example-123",
    enabled: true, ...access, limit: { download: 12345, upload: 1 },
  } }]);

  const desktop = await wifi(t, 1280, api);
  await desktop.button("访客 编辑 WiFi").tap();
  const down = desktop.dialog.getByLabel("下载限速");
  const up = desktop.dialog.getByLabel("上传限速");
  assert.equal(await down.inputValue(), "12.345");
  assert.equal(await up.inputValue(), "0.001");
  assert.ok(await desktop.button("保存").isDisabled());
  await down.fill("");
  await up.fill("0");
  await desktop.button("保存").tap();
  await desktop.dialog.waitFor({ state: "hidden" });
  assert.equal(await desktop.rows.getByText(/限速/).count(), 0);
  assert.deepEqual(desktop.writes, [{ method: "PATCH", body: {
    ...ref, id: "ap1", ssid: "访客", update: { access: {
      ...access, limit: { download: 0, upload: 0 }, expectedAccess: { ...access, gateway: "192.168.242.1" },
    } },
  } }]);
});

test("桌面编辑支持选择加密方式, 取消删除保留草稿, 确认删除使用原名称和频段", async t => {
  const { rows, page, dialog, name, button, writes } = await wifi(t, 1280);
  assert.equal(await rows.getByRole("button", { name: /编辑 WiFi$/ }).count(), 2);
  await button("客厅 编辑 WiFi").tap();
  await dialog.locator(".select__trigger").tap();
  await page.getByRole("option", { name: "WPA3", exact: true }).tap();
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ method: "PATCH", body: { ...ref, update: { encryption: "sae" } } }]);
  await button("客厅 编辑 WiFi").tap();
  await name.fill("未保存");
  await dialog.getByText("5 GHz", { exact: true }).tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("客厅", { exact: true }).waitFor();
  await dialog.getByText("2.4 GHz + 5 GHz", { exact: true }).waitFor();
  await dialog.getByText("取消", { exact: true }).tap();
  assert.equal(await name.inputValue(), "未保存");
  await button("删除 WiFi").tap();
  assert.equal(writes.length, 1);
  await button("确认删除").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes.slice(1), [{ method: "DELETE", body: { ...ref, revision: changed } }]);
  assert.equal(await rows.count(), 1);
});

test("手机扩为双频后, 电脑旧弹窗停用 WiFi 被拒绝, 重新确认双频后才能停用", async t => {
  const api = simulateWiFi();
  const { rows, dialog, button, writes } = await wifi(t, 1280, api);
  const edit = button("智能家居 编辑 WiFi");
  const toggle = dialog.getByText("启用 WiFi", { exact: true });
  const save = button("保存");
  const update = { enabled: false };
  await edit.tap();
  await toggle.tap();
  await expandOnPhone(t, api);
  const expanded = await api.loadWiFi();
  await save.tap();
  await dialog.getByRole("alert").getByText(/已取消.*请关闭弹窗.*重新确认/).waitFor();
  assert.ok(await save.isDisabled());
  assert.deepEqual(writes, [{ method: "PATCH", body: { ...single, update } }]);
  assert.deepEqual(await api.loadWiFi(), expanded);

  await dialog.getByText("取消", { exact: true }).tap();
  const bands = rows.filter({ hasText: "智能家居" }).locator(".wifi-band");
  await bands.getByText("5 GHz", { exact: true }).waitFor();
  assert.equal(await bands.getByText("正常", { exact: true }).count(), 2);
  await edit.tap();
  await dialog.getByText("双频合一").waitFor();
  await toggle.tap();
  await save.tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes.slice(1), [{ method: "PATCH", body: { ...dual, update } }]);
  assert.equal(await bands.getByText("已停用", { exact: true }).count(), 2);
});

test("手机只改 WiFi 密码时, 电脑须重载同名同频热点才能继续编辑", async t => {
  const api = simulateWiFi();
  const desktop = await wifi(t, 1280, api);
  const phone = await wifi(t, 390, api);
  for (const view of [desktop, phone]) await view.button("客厅 编辑 WiFi").tap();
  await desktop.name.fill("新客厅");
  await phone.dialog.getByPlaceholder("留空保留原密码").fill("example-secret");
  await phone.button("保存").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  await desktop.button("保存").tap();
  await desktop.dialog.getByRole("alert").getByText(/已取消.*重新确认/).waitFor();
  assert.ok(await desktop.button("保存").isDisabled());
  await desktop.dialog.getByText("取消", { exact: true }).tap();
  await desktop.button("客厅 编辑 WiFi").tap();
  assert.equal(await desktop.name.inputValue(), "客厅");
  await desktop.name.fill("新客厅");
  await desktop.button("保存").tap();
  await desktop.button("新客厅 编辑 WiFi").waitFor();
  assert.deepEqual(desktop.writes, [revision, changed].map(version =>
    ({ method: "PATCH", body: { ...ref, revision: version, update: { newSSID: "新客厅" } } })));
});

test("手机将 WiFi 改为双频后, 电脑上的单频删除请求被拒绝, 刷新后可重新确认", async t => {
  const api = simulateWiFi();
  const { rows, dialog, button, writes } = await wifi(t, 1280, api);
  await button("智能家居 编辑 WiFi").tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("2.4 GHz", { exact: true }).waitFor();

  await expandOnPhone(t, api);
  await button("确认删除").tap();
  await dialog.getByRole("alert").getByText(/已取消删除.*重新确认名称和频段/).waitFor();
  assert.ok(await button("确认删除").isDisabled());
  assert.deepEqual(writes, [{ method: "DELETE", body: single }]);

  await dialog.getByText("取消", { exact: true }).tap();
  await rows.filter({ hasText: "智能家居" }).getByText("5 GHz", { exact: true }).waitFor();
  await button("智能家居 编辑 WiFi").tap();
  await button("删除 WiFi").tap();
  await dialog.getByText("2.4 GHz + 5 GHz", { exact: true }).waitFor();
  await button("确认删除").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes.slice(1), [{ method: "DELETE", body: dual }]);
  assert.deepEqual((await api.loadWiFi())!.networks.map(n => n.ssid), ["客厅"]);
});

test("取消放弃编辑, 写入失败保留草稿供重试, 配置冲突要求重新打开", async t => {
  const { dialog, name, button, writes, failures } = await wifi(t);
  const edit = button("客厅 编辑 WiFi");
  await edit.tap();
  await name.fill("临时");
  await dialog.getByText("取消", { exact: true }).tap();
  assert.equal(writes.length, 0);
  await edit.tap();
  assert.equal(await name.inputValue(), "客厅");
  await name.fill("新名称");
  failures.push(503, 409);
  await button("保存").tap();
  await dialog.getByRole("alert").getByText(/请稍后重试/).waitFor();
  assert.equal(await name.inputValue(), "新名称");
  await button("保存").tap();
  await dialog.getByText(/请关闭弹窗/).waitFor();
  assert.ok(await button("保存").isDisabled());
  await dialog.getByText("取消", { exact: true }).tap();
  await edit.tap();
  assert.equal(await name.inputValue(), "客厅");
  const expected = { method: "PATCH", body: { ...ref, update: { newSSID: "新名称" } } };
  assert.deepEqual(writes, [expected, expected]);
});

// 先模拟上次编辑仍在等待, 再模拟下一次写入时完成恢复. 两次都需要重新读取并确认.
const recoverySteps = [[424, /等待恢复.*自动重试/], ["recovered", /已恢复.*重新确认/]] as const;

test("WiFi 改名等待上次编辑恢复, 重新确认后保留已恢复的有线 LAN 权限", async t => {
  const api = simulateWiFi();
  const { dialog, name, rows, button, failures, writes } = await wifi(t, 375, api);
  const edit = button("智能家居 编辑 WiFi");
  for (const [status, message] of recoverySteps) {
    await edit.tap();
    assert.equal(await name.inputValue(), "智能家居");
    await name.fill("书房");
    failures.push(status);
    if (status === "recovered") await api.setWiFiAccess((await api.loadWiFi())!.networks[1], false, true, false);
    await button("保存").tap();
    await dialog.getByRole("alert").getByText(message).waitFor();
    assert.ok(await button("保存").isDisabled());
    assert.ok(await button("删除 WiFi").isDisabled());
    await button("重新加载").tap();
  }
  await rows.last().locator(".wifi-permissions .check").waitFor();
  assert.equal(writes.length, 2);
  await edit.tap();
  await name.fill("书房");
  await button("保存").tap();
  await button("书房 编辑 WiFi").waitFor();
  assert.ok((await api.loadWiFi())!.networks[1].lan);
  assert.deepEqual(writes, [revision, revision, changed].map(version =>
    ({ method: "PATCH", body: { ...single, revision: version, update: { newSSID: "书房" } } })));
});

test("共享网卡遇到 WiFi 恢复时锁定保存, 重新加载关联热点后再提交信道", async t => {
  const api = simulateWiFi();
  const { page, dialog, button, failures, writes } = await wifi(t, 1280, api);
  async function chooseChannel() {
    await button("radio0 编辑网卡").tap();
    await dialog.locator(".select__trigger").filter({ hasText: "自动" }).tap();
    await page.getByRole("option", { name: "11", exact: true }).tap();
  }
  for (const [status, message] of recoverySteps) {
    await chooseChannel();
    failures.push(status);
    if (status === "recovered") await api.editWiFi((await api.loadWiFi())!.networks[0], "新客厅");
    await button("确认保存").tap();
    await dialog.getByRole("alert").getByText(message).waitFor();
    assert.equal(await button("确认保存").count(), 0);
    await button("重新加载").tap();
  }
  await button("新客厅 编辑 WiFi").waitFor();
  assert.equal(writes.length, 2);
  await chooseChannel();
  await dialog.locator(".radio-impact").getByText("新客厅").waitFor();
  await button("确认保存").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.equal((await api.loadWiFi())!.radios[0].settings?.channel, "11");
  assert.equal(writes.length, 3);
});

test("添加 WiFi 时普通冲突可以继续编辑, 遇到恢复需要重新打开", async t => {
  const { dialog, name, button, failures } = await wifi(t);
  const save = button("保存并应用");
  for (const [status, message] of recoverySteps) {
    await button("添加 WiFi").tap();
    assert.equal(await dialog.getByRole("switch", { name: "允许访问管理页" }).isChecked(), false);
    await name.fill("访客");
    await dialog.getByPlaceholder("8 到 63 个 ASCII 字符").fill("example-123");
    if (status === 424) {
      failures.push(409);
      await save.tap();
      await dialog.getByRole("alert").getByText(/同名网络/).waitFor();
      assert.ok(await name.isEditable());
      await name.fill("新访客");
    }
    failures.push(status);
    await save.tap();
    await dialog.getByRole("alert").getByText(message).waitFor();
    assert.ok(await save.isDisabled());
    await button("重新加载").tap();
  }
});
