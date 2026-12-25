import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { Period } from "../../src/api/dnsStats.ts";
import { periods } from "../../src/api/trafficPeriods.ts";
import { dnsDashboard, dnsReport, dohState } from "../dnsStatsFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number, empty = false) {
  const page = await browser.newPage({
    viewport: { width, height: width < 980 ? 640 : 900 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN", timezoneId: "America/Los_Angeles",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5500);
  await openRouter(page);
  const reads: Period[] = [];
  await page.route("**/api/session/doh", route => route.fulfill({ json: dohState }));
  await page.route("**/api/session/dns-rules", route => route.fulfill({ json: dnsDashboard() }));
  await page.route("**/api/session/dns-stats?*", route => {
    const req = route.request();
    const period = new URL(req.url()).searchParams.get("range") as Period;
    assert.equal(req.method(), "GET");
    reads.push(period);
    const report = dnsReport(period);
    if (empty) {
      report.live = false;
      report.points = report.points.map(p => ({ ...p, rules: false, upstream: false }));
      report.sources = {};
      report.domains = [];
      report.devices = [];
    }
    return route.fulfill({ json: report });
  });
  const mobile = width < 980;
  const menu = page.getByRole("navigation", { name: "主菜单" });
  const openMenu = page.getByRole("button", { name: "打开主菜单" });
  if (mobile) await openMenu.tap();
  await menu.getByRole("button", { name: "DNS", exact: true }).tap();
  const group = menu.getByRole("group", { name: "DNS" });
  await group.waitFor();
  assert.deepEqual(await group.getByRole("button").allTextContents(), ["概览", "加密 DNS", "域名规则"]);
  assert.ok(await group.getByRole("button").evaluateAll(items => items.every(item =>
    item.clientHeight >= 40 && item.scrollWidth <= item.clientWidth && getComputedStyle(item).alignItems === "center")));
  if (mobile) {
    assert.equal(new URL(page.url()).hash, "");
    await group.getByText("概览").tap();
    await menu.waitFor({ state: "hidden" });
  }
  await page.getByRole("heading", { name: "DNS 概览" }).waitFor();
  const overview = page.locator(".dns-overview");
  const card = page.getByRole("region", { name: "域名统计" });
  const doh = page.getByRole("region", { name: "DoH 统计" });
  async function openRules() {
    if (mobile) await openMenu.tap();
    await group.getByText("域名规则").tap();
    const rules = page.locator(".host-list");
    await rules.getByText("添加规则", { exact: true }).waitFor();
    assert.equal(new URL(page.url()).hash, "#hosts");
    assert.equal(await page.locator(".dns-summary,.doh-card").count(), 0);
    assert.equal(await rules.getByRole("tab").count(), 2);
    assert.equal(await rules.getByRole("tab", { name: /自定义/ }).getAttribute("aria-selected"), "true");
    return rules;
  }
  await doh.getByRole("slider").waitFor();
  if (!empty) await card.getByRole("slider").waitFor();
  return { page, overview, card, doh, openRules, reads };
}

for (const width of [320, 390, 1280]) {
  test(width + "px 共享统计范围, 指标切换, 手机点选和键盘选日, 时间轴完整显示", async t => {
    const { page, card, doh, openRules, reads } = await open(t, width);
    assert.deepEqual(reads, ["7d"]);
    assert.deepEqual(await card.locator(".traffic-range button").allTextContents(), ["当天", "近3天", "近7天", "近30天", "近90天"]);
    assert.equal(await card.locator('.traffic-range [aria-pressed="true"]').innerText(), "近7天");
    await card.getByText("按路由器时间每天 00:00 起算").waitFor();
    assert.equal(await page.locator(".host-list,.doh-card").count(), 0);
    await card.getByText("规则服务运行中").waitFor();
    await doh.getByText("运行正常").waitFor();
    await doh.getByText("99.75%").waitFor();
    await card.getByText("18.5%").waitFor();
    const chart = card.getByRole("slider");
    await card.locator("time").getByText("2026-12-23").waitFor();
    await card.getByRole("button", { name: "前一天" }).tap();
    await card.locator("time").getByText("2026-12-22").waitFor();
    await card.getByRole("button", { name: "后一天" }).tap();
    await chart.tap();
    assert.ok(Number(await chart.getAttribute("aria-valuenow")) < 7);
    await chart.press("Home");
    assert.equal(await chart.getAttribute("aria-valuenow"), "1");
    await chart.press("ArrowRight");
    assert.equal(await chart.getAttribute("aria-valuenow"), "2");
    await doh.getByRole("button", { name: /平均探测延迟/ }).tap();
    await doh.getByRole("slider", { name: "平均探测延迟趋势" }).waitFor();
    await card.getByRole("button", { name: /拦截率/ }).tap();
    await card.getByRole("slider", { name: "拦截率趋势" }).waitFor();
    await card.getByRole("button", { name: "当天" }).tap();
    await card.getByText("42,900 次").waitFor();
    assert.equal(await page.locator(".dns-trend,button.dns-metric").count(), 0);
    assert.equal(await doh.locator('.traffic-range [aria-pressed="true"]').innerText(), "当天");
    for (const [label, size] of [["近3天", 3], ["近30天", 30], ["近90天", 90], ["近7天", 7]] as const) {
      await card.getByRole("button", { name: label, exact: true }).tap();
      await card.locator('[role="slider"][aria-valuemax="' + size + '"]').waitFor();
      assert.equal(await doh.getByRole("button", { name: label, exact: true }).getAttribute("aria-pressed"), "true");
      assert.ok(await page.locator(".dns-dates:visible span").evaluateAll(els => els.length >= 6 && els.every(e => e.clientHeight <= 17)));
      assert.ok(await page.locator(".dns-card,.dns-summary,.traffic-range,.dns-ranking,.dns-metric").evaluateAll(els =>
        els.every(el => el.scrollWidth <= el.clientWidth + 1)));
    }
    assert.deepEqual(reads, ["7d", "1d", "3d", "30d", "90d", "7d"]);
    const rules = await openRules();
    await rules.getByText(/近7天命中/).first().waitFor();
    await rules.getByRole("tab", { name: "订阅" }).tap();
    await rules.getByText(/近7天命中.*拦截/).first().waitFor();
    assert.deepEqual(reads, ["7d", "1d", "3d", "30d", "90d", "7d"]);
  });
}

for (const width of [320, 1280]) {
  test(width + "px 拦截域名和设备排行跟随时段, 优先显示设备名称", async t => {
    const { overview, card, reads } = await open(t, width);
    const ranking = overview.getByRole("region", { name: "拦截排行" });
    await ranking.getByText("ads.example.org").waitFor();
    await ranking.getByText("拦截域名和来源设备的汇总计数最多保留 90 天.").waitFor();
    assert.equal(await ranking.getByRole("switch").count(), 0);
    const devices = ranking.getByRole("tab", { name: "设备", exact: true });
    const domains = ranking.getByRole("tab", { name: "拦截域名", exact: true });
    assert.ok(await devices.evaluate(e => e.getBoundingClientRect().height >= 40));
    await devices.tap();
    await ranking.getByText("客厅平板").waitFor();
    const rows = ranking.getByRole("listitem");
    assert.deepEqual(await rows.nth(0).locator("bdi").allTextContents(), ["客厅平板"]);
    assert.equal(await rows.nth(0).locator("bdi").getAttribute("title"), "192.168.1.100");
    assert.deepEqual(await rows.nth(1).locator("bdi").allTextContents(), ["office-gateway-" + "a".repeat(48)]);
    assert.deepEqual(await rows.nth(2).locator("bdi").allTextContents(), ["192.168.1.102"]);
    assert.ok(await rows.evaluateAll(items => items.every(item => item.scrollWidth <= item.clientWidth + 1)));
    if (width === 320) assert.ok(await rows.nth(1).locator("bdi").evaluate(name =>
      name.clientHeight > Number.parseFloat(getComputedStyle(name).lineHeight)));
    await ranking.getByRole("button", { name: /查看全部/ }).tap();
    assert.equal(await rows.count(), 20);
    for (const { name, days } of periods) {
      await card.getByRole("button", { name, exact: true }).tap();
      await ranking.getByText(`${name}的前 20 项, 次数为估算值.`).waitFor();
      assert.equal(await devices.getAttribute("aria-selected"), "true");
      await rows.first().getByText(`约 ${(380 * days).toLocaleString("zh-CN")} 次`).waitFor();
      await domains.tap();
      await rows.first().getByText(`约 ${(180 * days).toLocaleString("zh-CN")} 次`).waitFor();
      await devices.tap();
    }
    assert.deepEqual(reads, ["7d", "1d", "3d", "7d", "30d", "90d"]);
  });
}

test("切换时段等待新排行, 延迟返回的旧时段结果不会覆盖", { timeout: 12000 }, async t => {
  const { page, overview, card } = await open(t, 1280);
  const started = Promise.withResolvers<void>(), release = Promise.withResolvers<void>();
  const completed = Promise.withResolvers<void>();
  const ranking = overview.getByRole("region", { name: "拦截排行" });
  await page.route("**/api/session/dns-stats?range=3d", async route => {
    started.resolve();
    await release.promise;
    await route.fulfill({ json: dnsReport("3d") });
    completed.resolve();
  });
  try {
    await ranking.getByText("ads.example.org").waitFor();
    await card.getByRole("button", { name: "近3天", exact: true }).tap();
    await started.promise;
    await ranking.waitFor({ state: "hidden" });
    await card.getByRole("button", { name: "当天", exact: true }).tap();
    await ranking.getByText("当天的前 20 项, 次数为估算值.").waitFor();
    release.resolve();
    await completed.promise;
    await ranking.getByRole("listitem").first().getByText("约 180 次").waitFor();
  } finally {
    release.resolve();
  }
});

test("只有探测数据时可用率仍可查看, 规则默认打开自定义, 拦截排行留空", async t => {
  const { overview, card, doh, openRules } = await open(t, 390, true);
  await doh.getByRole("slider", { name: "可用率趋势" }).waitFor();
  await doh.getByRole("button", { name: /上游查询/ }).tap();
  await doh.getByText(/暂无上游查询/).waitFor();
  await card.getByText("规则服务已停用").waitFor();
  await card.getByText(/启用需要域名规则服务/).waitFor();
  assert.equal(await card.getByRole("slider").count(), 0);
  assert.equal(await card.locator(".dns-metric strong").first().innerText(), "—");
  const ranking = overview.getByRole("region", { name: "拦截排行" });
  await ranking.getByText("暂无拦截记录").waitFor();
  await ranking.getByRole("tab", { name: "设备", exact: true }).tap();
  await ranking.getByText("暂无拦截记录").waitFor();
  await openRules();
});

test("折叠侧栏可切换 DNS 子页, 加密 DNS 独立加载, 浏览器返回时保留概览时段", async t => {
  const { page, card, reads } = await open(t, 1280);
  await card.getByRole("button", { name: "近3天", exact: true }).tap();
  await card.locator('[role="slider"][aria-valuemax="3"]').waitFor();
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await button("收起侧边栏").tap();
  await button("DNS").tap();
  await page.getByRole("menuitem", { name: "加密 DNS" }).tap();
  await page.getByRole("heading", { name: "加密 DNS", exact: true }).waitFor();
  await button("添加服务商").waitFor();
  assert.equal(new URL(page.url()).hash, "#dns-doh");
  assert.equal(await page.locator(".dns-overview,.host-list").count(), 0);
  assert.deepEqual(reads, ["7d", "3d"]);
  await page.goBack();
  await card.locator('[role="slider"][aria-valuemax="3"]').waitFor();
  await button("展开侧边栏").tap();
  assert.equal(await page.locator('#dns-menu [aria-current="page"]').innerText(), "概览");
  await button("域名规则").tap();
  await page.waitForURL("**/#hosts");
  await page.reload();
  await button("添加规则").waitFor();
  assert.equal(await page.locator('#dns-menu [aria-current="page"]').innerText(), "域名规则");
});

test("订阅名称和 DoH 状态加载失败时继续展示图表, 可分别重试", async t => {
  const { page, overview } = await open(t, 1280);
  await page.route("**/api/session/dns-rules", route => route.fulfill({ status: 503 }), { times: 1 });
  await page.route("**/api/session/doh", route => route.fulfill({ status: 503 }), { times: 1 });
  await page.reload();
  const retry = (name: string) => overview.getByRole("button", { name, exact: true });
  await retry("重新加载来源").waitFor();
  await retry("重新检查").waitFor();
  await overview.getByRole("region", { name: "拦截排行" }).getByText("ads.example.org").waitFor();
  assert.equal(await overview.getByRole("slider").count(), 2);
  assert.equal(await overview.getByText("已删除的订阅").count(), 0);
  await retry("重新加载来源").click();
  await overview.getByText("AdRules", { exact: true }).waitFor();
  await retry("重新检查").click();
  await overview.getByText("运行正常").waitFor();
});

test("概览接续 DoH 设置, 失败后重新检查回退状态并进入加密 DNS", async t => {
  const { page, overview } = await open(t, 390);
  let state = "running";
  await page.route("**/api/session/doh/setup", route => route.fulfill({ json: { state, reason: state === "failed" ? "config" : "" } }));
  await page.route("**/api/session/doh", route => route.fulfill({ json: { ...dohState, state: "fallback" } }));
  await page.reload();
  await overview.getByText("正在设置").waitFor();
  state = "failed";
  await overview.getByText(/应用 DNS 配置失败/).waitFor();
  await overview.getByRole("button", { name: "重新检查" }).tap();
  await overview.getByText("已回退").waitFor();
  await overview.getByRole("link", { name: "查看加密 DNS" }).tap();
  await page.locator(".doh-card").getByText("已回退").waitFor();
});
