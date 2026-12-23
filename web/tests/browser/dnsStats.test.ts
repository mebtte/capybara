import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { EnhancedCommand, Period } from "../../src/api/dnsStats.ts";
import { dnsDashboard, dnsReport, dohState } from "../dnsStatsFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number, empty = false) {
  const page = await browser.newPage({
    viewport: { width, height: width < 980 ? 640 : 900 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5500);
  await openRouter(page);
  const writes: EnhancedCommand[] = [], reads: string[] = [];
  const current = { revision: "1".repeat(32), enhanced: false };
  await page.route("**/api/session/doh", route => route.fulfill({ json: dohState }));
  await page.route("**/api/session/dns-rules", route => route.fulfill({ json: dnsDashboard() }));
  await page.route("**/api/session/dns-stats?*", route => {
    const req = route.request();
    const period = new URL(req.url()).searchParams.get("range") as Period;
    if (req.method() === "POST") {
      const update = req.postDataJSON() as EnhancedCommand;
      writes.push(update);
      if (current.revision !== update.revision) return route.fulfill({ status: 412 });
      current.enhanced = update.enhanced;
      current.revision = String(writes.length + 1).repeat(32);
    } else reads.push(period);
    const report = dnsReport(period, current.enhanced);
    if (empty) {
      report.live = false;
      report.points = report.points.map(p => ({ ...p, rules: false, upstream: false }));
      report.sources = {};
    }
    return route.fulfill({ json: { ...report, revision: current.revision } });
  });
  await page.evaluate(() => { location.hash = "hosts"; });
  const card = page.locator(".host-list"), doh = page.locator(".doh-card .dns-summary");
  const tab = (name: string) => card.getByRole("tab", { name });
  await doh.getByRole("slider").waitFor();
  if (!empty) await card.getByRole("slider").waitFor();
  return { page, card, doh, tab, current, writes, reads };
}

for (const width of [320, 390, 1280]) {
  test(width + "px 共享统计范围, 指标切换, 手机点选和键盘选时, 时间轴完整显示", async t => {
    const { page, card, doh, tab, reads } = await open(t, width);
    assert.deepEqual(reads, ["24h"]);
    assert.equal(await tab("统计").getAttribute("aria-selected"), "true");
    await doh.getByText("99.72%").waitFor();
    await card.getByText("20.23%").waitFor();
    const chart = card.getByRole("slider");
    await chart.tap();
    assert.ok(Number(await chart.getAttribute("aria-valuenow")) < 200);
    await chart.press("Home");
    assert.equal(await chart.getAttribute("aria-valuenow"), "1");
    await chart.press("ArrowRight");
    assert.equal(await chart.getAttribute("aria-valuenow"), "2");
    await doh.getByRole("button", { name: /平均探测延迟/ }).tap();
    await doh.getByRole("slider", { name: "平均探测延迟趋势" }).waitFor();
    await card.getByRole("button", { name: /拦截率/ }).tap();
    await card.getByRole("slider", { name: "拦截率趋势" }).waitFor();
    for (const [label, size] of [["1 小时", 60], ["30 天", 30], ["7 天", 168]] as const) {
      await card.getByRole("button", { name: label, exact: true }).tap();
      await card.locator('[role="slider"][aria-valuemax="' + size + '"]').waitFor();
      assert.equal(await doh.getByRole("button", { name: label, exact: true }).getAttribute("aria-pressed"), "true");
      assert.ok(await page.locator(".dns-dates:visible span").evaluateAll(els => els.length >= 6 && els.every(e => e.clientHeight <= 17)));
      assert.ok(await page.locator(".host-list,.dns-summary,.dns-range,.dns-ranking,.dns-metric").evaluateAll(els =>
        els.every(el => el.scrollWidth <= el.clientWidth + 1)));
    }
    assert.deepEqual(reads, ["24h", "1h", "30d", "7d"]);
    await tab("自定义").tap();
    await card.getByText(/近 7 天 命中/).first().waitFor();
    await tab("订阅").tap();
    await card.getByText(/近 7 天 命中.*拦截/).first().waitFor();
  });
}

test("增强统计按用户选择启用, 估算排行独立于时段, 关闭后清空", async t => {
  const { card, writes } = await open(t, 320);
  const enhanced = card.locator(".dns-ranking").last();
  const toggle = enhanced.locator(".switch__content");
  assert.equal(await enhanced.getByRole("list").count(), 0);
  await toggle.tap();
  await enhanced.getByText("ads.example.org").waitFor();
  await enhanced.getByRole("tab", { name: "设备 IP" }).tap();
  await enhanced.getByText("192.168.1.100").waitFor();
  await enhanced.getByRole("button", { name: /查看全部/ }).tap();
  assert.equal(await enhanced.getByRole("listitem").count(), 20);
  await card.getByRole("button", { name: "7 天", exact: true }).tap();
  await enhanced.getByText("ads.example.org").waitFor();
  await toggle.tap();
  await enhanced.getByText("ads.example.org").waitFor({ state: "hidden" });
  assert.deepEqual(writes, [
    { revision: "1".repeat(32), enhanced: true },
    { revision: "2".repeat(32), enhanced: false },
  ]);
});

test("过期的增强统计修改显示另一端的实际状态, 用户核对后重新提交", async t => {
  const { card, writes, current } = await open(t, 1280);
  const toggle = card.locator(".dns-ranking .switch__content");
  current.enhanced = true;
  current.revision = "d".repeat(32);
  await toggle.tap();
  await card.getByRole("alert").filter({ hasText: "另一端" }).waitFor();
  await card.getByText("ads.example.org").waitFor();
  await toggle.tap();
  await card.getByText("ads.example.org").waitFor({ state: "hidden" });
  assert.deepEqual(writes[1], { revision: "d".repeat(32), enhanced: false });
});

test("只有探测数据时可用率仍可查看, 规则默认打开自定义, 统计留空", async t => {
  const { card, doh, tab } = await open(t, 390, true);
  await doh.getByRole("slider", { name: "可用率趋势" }).waitFor();
  await doh.getByRole("button", { name: /上游查询/ }).tap();
  await doh.getByText(/暂无上游查询/).waitFor();
  await card.getByText("添加规则", { exact: true }).waitFor();
  await tab("统计").tap();
  await card.getByText(/启用需要域名规则服务/).waitFor();
  assert.equal(await card.getByRole("slider").count(), 0);
  assert.equal(await card.locator(".dns-metric strong").first().innerText(), "—");
});
