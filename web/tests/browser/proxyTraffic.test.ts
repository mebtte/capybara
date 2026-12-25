import { compactChoices } from "./compactChoices.ts";
import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { proxyReport, source, subscription } from "../proxyTrafficFixture.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 860 }, isMobile: width < 980, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const visit = (hash: string) => page.evaluate(key => { location.hash = key; }, hash);
  const button = (name: string) => page.locator("main").getByRole("button", { name, exact: true });
  const list = (name: string) => page.getByRole("list", { name: name + "用量" });
  const totals = page.locator(".proxy-usage-totals dd");
  async function anchored() {
    await page.getByRole("heading", { name: "代理概览" }).waitFor();
    // 明细短于剩余视口时, 浏览器只能滚动到页尾.
    await page.waitForFunction(() => {
      const header = document.querySelector(".page-header")!.getBoundingClientRect();
      const top = document.querySelector(".proxy-usage")!.getBoundingClientRect().top;
      const atEnd = document.documentElement.scrollHeight - scrollY <= innerHeight + 1;
      return top >= header.bottom - 1 && (top < header.bottom + 24 || atEnd);
    });
  }
  async function layout() {
    const bad = await page.evaluate(() => [
      document.documentElement, ...document.querySelectorAll(".proxy-card, .proxy-usage-totals dd, .proxy-ranking li, .usage-scope button"),
    ].filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className));
    assert.deepEqual(bad, []);
    assert.ok(await page.locator(".proxy-usage button, .proxy-usage-link").evaluateAll(items =>
      items.every(el => el.getBoundingClientRect().height >= 40)));
  }
  return { page, visit, button, list, totals, layout, anchored };
}

for (const width of [320, 390, 1280]) {
  test(`${width}px 代理流量选日, 按设备和订阅双向筛选, 返回时保留日期`, async t => {
    const { page, visit, button, list, totals, layout } = await open(t, width);
    await visit("proxy");
    await list("设备").waitFor();
    await page.getByRole("heading", { name: "代理概览" }).waitFor();
    await page.getByText("代理流量", { exact: true }).waitFor();
    await page.getByText("Mihomo 内核", { exact: true }).waitFor();
    await button("检查更新").waitFor();
    assert.equal(await page.getByRole("dialog").count(), 0);
    assert.ok((await button("检查更新").boundingBox())!.y > (await page.locator(".proxy-usage").boundingBox())!.y);
    assert.equal(await page.locator(".proxy-usage").count(), 1);
    assert.equal(await page.evaluate(() => window.scrollY), 0);
    if (width > 980) {
      const menu = page.locator("#proxy-menu");
      assert.deepEqual(await menu.getByRole("button").allTextContents(), ["概览", "订阅", "分组", "分流规则"]);
      assert.equal(await menu.getByText("概览").getAttribute("aria-current"), "page");
    }
    await layout();
    await compactChoices(page).selected("近7天");
    assert.deepEqual(await totals.allTextContents(), ["19.22 GB", "2.75 GB", "21.97 GB"]);
    assert.equal(await list("设备").getByRole("button").count(), 4);
    const slider = page.getByRole("slider", { name: "每日流量" });
    await slider.press("ArrowLeft");
    await page.locator(".traffic-bar[data-selected=true][data-date='2026-12-19']").waitFor();
    await list("设备").waitFor();
    assert.deepEqual(await totals.allTextContents(), ["3.12 GB", "456 MB", "3.56 GB"]);
    await layout();
    await list("设备").getByText("客厅电视").tap();
    await list("订阅").waitFor();
    assert.equal(new URLSearchParams(page.url().split("?")[1]).get("source"), source);
    assert.equal(await list("订阅").getByRole("button").count(), 2);
    assert.equal(await button("按订阅查看").getAttribute("aria-pressed"), "true");
    await list("订阅").getByText("日常订阅").tap();
    await page.getByText("12-19 用量明细").waitFor();
    await layout();
    assert.equal(await totals.last().innerText(), "960 MB");
    await page.goBack();
    await list("订阅").getByText("日常订阅").waitFor();
    await button("移除客厅电视").tap();
    await list("设备").waitFor();
    await button("查看近7天").tap();
    await button("按订阅查看").tap();
    await list("订阅").getByText("已删除").waitFor();
    await list("订阅").getByText("备用订阅").tap();
    await list("设备").waitFor();
    await page.locator(".usage-scope").getByText(/已删除/).waitFor();
    assert.equal(await list("设备").getByRole("button").count(), 2);
    await list("设备").getByText("卡皮巴拉").tap();
    await list("功能").getByText("分流规则库更新").waitFor();
    await list("功能").getByText("节点测速及未归属流量").waitFor();
    await page.getByText(/首次同步前/).waitFor();
    assert.equal(await list("功能").getByRole("listitem").count(), 4);
    await compactChoices(page).choose("近90天");
    await list("功能").waitFor();
    assert.equal(await page.locator(".traffic-bar").count(), 90);
    await layout();
    await compactChoices(page).choose("当天");
    await slider.waitFor({ state: "hidden" });
    await list("功能").waitFor();
    await layout();
  });
}

test("关闭内核更新弹窗后, 保留已选日期、设备和流量明细", async t => {
  const { page, visit, list, button, totals, anchored } = await open(t, 390);
  const state = proxyState();
  state.service.version = "v1.19.34";
  await page.route("**/api/session/proxy", route => route.fulfill({ json: state }));
  await visit("proxy?days=7&source=capybara&date=2026-12-19");
  await list("功能").waitFor();
  await anchored();
  const link = page.url();
  const before = await totals.allTextContents();
  await button("更新内核").tap();
  const update = page.getByRole("dialog", { name: "更新 Mihomo 内核", exact: true });
  await update.getByText(/可更新至 v1.19.35/).waitFor();
  await page.keyboard.press("Escape");
  await update.waitFor({ state: "hidden" });
  await button("手动上传").waitFor();
  assert.equal(page.url(), link);
  assert.deepEqual(await totals.allTextContents(), before);
  await button("移除卡皮巴拉").waitFor();
  await page.locator(".traffic-bar[data-selected=true][data-date='2026-12-19']").waitFor();
  await list("功能").getByText("分流规则库更新").waitFor();
});

test("订阅和设备的近 7 天摘要跳至代理概览并定位流量, 删除订阅时提示历史保留", async t => {
  const { page, visit, list, totals, layout, anchored } = await open(t, 320);
  const state = proxyState();
  state.subscriptions[0].id = subscription;
  state.groups = [];
  await page.route("**/api/session/proxy", route => route.fulfill({ json: state }));
  const link = page.getByRole("link", { name: "查看明细" });
  await visit("proxy-subscriptions");
  await page.getByRole("tab", { name: "订阅 A" }).tap();
  await page.getByText("近7天代理流量").waitFor();
  await page.getByText("套餐剩余流量").waitFor();
  await page.getByRole("button", { name: "删除", exact: true }).tap();
  await page.getByText(/历史代理流量.*90 天/).waitFor();
  await page.getByText("取消", { exact: true }).tap();
  await layout();
  await link.tap();
  await page.getByRole("button", { name: "移除日常订阅" }).waitFor();
  await list("设备").waitFor();
  await anchored();
  assert.equal(new URL(page.url()).hash, "#proxy?days=7&subscription=" + subscription);
  await page.goBack();
  await page.getByRole("button", { name: "添加订阅" }).waitFor();
  await visit("devices");
  await page.getByRole("button", { name: /Living-Room/ }).tap();
  const dialog = page.getByRole("dialog", { name: "设备详情" });
  await dialog.locator(".proxy-usage-entry").getByText("6.94 GB").waitFor();
  await link.tap();
  await list("订阅").waitFor();
  await dialog.waitFor({ state: "hidden" });
  await anchored();
  assert.equal(new URL(page.url()).hash, "#proxy?days=7&source=" + encodeURIComponent(source));
  assert.equal(await totals.last().innerText(), "6.94 GB");
  await page.goBack();
  await page.getByRole("heading", { name: "设备管理" }).waitFor();
});

test("服务状态较慢时历史先显示, 安装入口排在图表前, 从菜单重进概览可清除筛选", async t => {
  const { page, visit, list, button, anchored } = await open(t, 1280);
  const service = Promise.withResolvers<void>();
  const state = proxyState();
  Object.assign(state.service, { installed: false, running: false, enabled: false, version: "" });
  await page.route("**/api/session/proxy", async route => {
    await service.promise;
    await route.fulfill({ json: state });
  });
  await visit("proxy?days=3&source=capybara");
  await list("功能").waitFor();
  await compactChoices(page).selected("近3天");
  service.resolve();
  await button("安装并启用").waitFor();
  await anchored();
  assert.equal(await button("检查更新").count(), 0);
  assert.ok((await button("安装并启用").boundingBox())!.y < (await page.locator(".proxy-usage").boundingBox())!.y);
  await page.locator("#proxy-menu").getByText("概览").tap();
  await list("设备").waitFor();
  assert.equal(new URL(page.url()).hash, "#proxy");
  assert.equal(await page.evaluate(() => scrollY), 0);
  await compactChoices(page).selected("近7天");
  assert.equal(await page.locator(".usage-scope").count(), 0);
});

test("暂停时历史可查, 缺档和已确认零流量各自展示, 读取失败后可重试", async t => {
  const { page, visit, list, button, totals } = await open(t, 390);
  let fail = true;
  await page.route("**/api/session/proxy", route => route.fulfill({ status: 503 }));
  await page.route("**/api/session/proxy-traffic?*", route => {
    if (fail) return route.fulfill({ status: 503 });
    const report = proxyReport(new URL(route.request().url()).searchParams);
    report.reason = "代理已停用, 流量统计已暂停";
    report.devices = [];
    report.history.states[2] = "incomplete";
    report.history.totals[2] = { upload: 0, download: 0 };
    report.history.daily![1] = { date: "2026-12-19", state: "incomplete" };
    report.history.totals[0] = { upload: 0, download: 0 };
    return route.fulfill({ json: report });
  });
  await visit("proxy");
  await page.getByText(/代理流量暂时无法读取/).waitFor();
  fail = false;
  await button("重新加载流量").tap();
  await page.getByText("数据不完整").waitFor();
  await page.getByText(/流量统计已暂停/).waitFor();
  assert.deepEqual(await totals.allTextContents(), ["—", "—", "—"]);
  assert.equal(await page.locator(".traffic-gap").count(), 1);
  assert.equal(await list("设备").count(), 0);
  await page.locator(".traffic-bar").last().tap();
  await page.getByText("所选时段暂无代理流量").waitFor();
  assert.deepEqual(await totals.allTextContents(), ["0 B", "0 B", "0 B"]);
});

test("采集有中断时, 近 7 天和单日均可查看已确认的流量与排行", async t => {
  const { page, visit, list, totals } = await open(t, 390);
  await page.route("**/api/session/proxy-traffic?*", route => {
    const report = proxyReport(new URL(route.request().url()).searchParams);
    report.history.states[2] = "incomplete";
    report.history.daily![1].state = "incomplete";
    return route.fulfill({ json: report });
  });
  await visit("proxy");
  await list("设备").waitFor();
  await page.getByText("仅展示已确认的用量").waitFor();
  assert.deepEqual(await totals.allTextContents(), ["19.22 GB", "2.75 GB", "21.97 GB"]);
  await page.getByRole("slider", { name: "每日流量" }).press("ArrowLeft");
  await list("设备").waitFor();
  await page.getByText("数据不完整").waitFor();
  assert.deepEqual(await totals.allTextContents(), ["3.12 GB", "456 MB", "3.56 GB"]);
});

test("代理流量快速切换时段后使用最新排行, 跨日过期的链接可恢复到近 7 天", async t => {
  const { page, visit, button, list, layout } = await open(t, 320);
  const delayed = Promise.withResolvers<void>();
  const started = Promise.withResolvers<void>();
  const renamed = "客厅电视盒";
  await page.route("**/api/session/proxy-traffic?*", async route => {
    const params = new URL(route.request().url()).searchParams;
    const report = proxyReport(params);
    if (params.get("days") === "3") {
      started.resolve();
      await delayed.promise;
      report.devices[0].name = "过期结果";
    }
    if (params.get("days") === "30") report.devices.find(row => row.id === source)!.name = renamed;
    await route.fulfill({ json: report });
  });
  await visit("proxy-traffic?days=7&date=2026-12-13");
  await page.getByText("所选日期超出当前时段").waitFor();
  assert.equal(new URL(page.url()).hash, "#proxy?days=7&date=2026-12-13");
  await button("查看近7天").tap();
  await list("设备").waitFor();
  await compactChoices(page).choose("近3天");
  await started.promise;
  await compactChoices(page).choose("近30天");
  await list("设备").waitFor();
  delayed.resolve();
  const device = list("设备").getByText(renamed, { exact: true });
  await device.waitFor();
  await compactChoices(page).selected("近30天");
  assert.equal(await page.locator(".traffic-bar").count(), 30);
  assert.equal(await page.getByText("过期结果").count(), 0);
  await layout();
  await device.tap();
  await button("移除" + renamed).waitFor();
  assert.equal(new URLSearchParams(page.url().split("?")[1]).get("source"), source);
});
