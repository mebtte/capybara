import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter, session } from "./router.ts";

test("状态趋势按实际刷新时间推进, 共用网速刻度, 缺失读数只断开对应曲线", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN" });
  page.setDefaultTimeout(5000);
  await page.clock.install({ time: new Date("2026-12-20T12:00:00Z") });
  await page.clock.pauseAt(new Date("2026-12-20T12:01:00Z"));
  await openRouter(page);

  const { system } = session;
  const cpu = page.getByRole("meter", { name: "CPU 使用率" });
  await cpu.waitFor();
  await page.getByText("最近 60 秒").waitFor();
  const lines = (key: string) => page.locator(`.status-trend [data-series="${key}"] path[stroke]`);
  // 将线段宽度换算成秒, 检查首个点靠右, 后续读数按实际经过时间展开.
  const seconds = (key: string) => lines(key).evaluateAll(paths => paths.map(path => {
    const svg = (path as SVGPathElement).ownerSVGElement!;
    return Math.round(60 * path.getBoundingClientRect().width / svg.getBoundingClientRect().width);
  }));
  assert.deepEqual(await seconds("cpu"), [0]);
  async function sample(cpuUsage: number, download: number, upload: number, elapsed = 5000) {
    const wan = { ...system.wan, rate: { download, upload } };
    await page.route("**/api/session", route => route.fulfill({ json: {
      ...session, system: { ...system, cpuUsage, wan },
    } }), { times: 1 });
    await page.clock.fastForward(elapsed);
    await cpu.getByText(cpuUsage + "%", { exact: true }).waitFor();
  }

  await sample(0, 2 ** 24, 2 ** 23);
  for (const key of ["cpu", "memory", "download", "upload"]) assert.deepEqual(await seconds(key), [5]);
  const height = (key: string) => page.locator(`.status-trend [data-series="${key}"] circle`).evaluate(circle => {
    const svg = (circle as SVGCircleElement).ownerSVGElement!;
    return Math.round(100 * (1 - Number(circle.getAttribute("cy")) / svg.viewBox.baseVal.height));
  });
  assert.equal(await height("download"), 100);
  assert.equal(await height("upload"), 50);
  assert.equal(await height("cpu"), 0);
  assert.equal(await height("memory"), 28);

  await sample(10, -1, 0);
  await sample(20, 0, 1024);
  assert.deepEqual(await seconds("download"), [5, 0]);
  assert.deepEqual(await seconds("upload"), [15]);
  await sample(30, 0, 0, 20_000);
  assert.deepEqual(await seconds("cpu"), [0]);
  assert.deepEqual(await seconds("upload"), [0]);
});

test("路由器流量随状态刷新, 独立展示 WAN 接口累计和自然日统计, 保留选中的范围和日期", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN", hasTouch: true });
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.getByText("自动刷新", { exact: true }).tap();
  const card = page.locator(".wan-traffic");
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const totals = card.locator(".traffic-totals dd");
  const chart = card.getByRole("slider", { name: "每日流量" });
  const daily = Array.from({ length: 90 }, (_, age) => ({
    date: new Date(Date.UTC(2026, 11, 20 - age)).toISOString().slice(0, 10),
    state: "ready", download: 2048, upload: 1024,
  }));
  const history = {
    start: "2026-12-20T00:00:00+08:00", daily, states: Array(5).fill("ready"),
    totals: [1, 3, 7, 30, 90].map(days => ({ download: days * 2048, upload: days * 1024 })),
  };
  async function refresh(wanTraffic: unknown, traffic = { download: 1048576, upload: 0 }) {
    const wan = { ...session.system.wan, traffic };
    await page.route("**/api/session", route => route.fulfill({ json: {
      ...session, wanTraffic, system: { ...session.system, wan },
    } }), { times: 1 });
    await button("刷新").tap();
  }
  await card.getByText(/暂时无法读取按日统计/).waitFor();
  // 首次采样前保留归档计划的修复入口, 占位计数按状态留空.
  await refresh({ ...history, daily: [], states: Array(5).fill("loading"),
    archiveIssue: { reason: "absent", retrying: false, revision: "a".repeat(32) } });
  await card.getByText("正在读取历史流量").waitFor();
  assert.deepEqual(await totals.allTextContents(), ["—", "—", "—"]);
  assert.ok(await button("修复归档计划").isEnabled());
  await refresh({ ...history, daily: daily.slice(0, 1), resetAt: "2026-12-20T15:30:00+08:00",
    totals: Array(5).fill(history.totals[0]) });
  await card.getByText(/2026-12-20 15:30:00 起算/).waitFor();
  assert.equal(await button("修复归档计划").count(), 0);
  assert.equal(await button("近7天").getAttribute("aria-pressed"), "true");
  assert.deepEqual(await totals.allTextContents(), ["2 KB", "1 KB", "3 KB"]);
  assert.equal(await card.locator(".traffic-bar").count(), 1);
  assert.ok(await button("前一天").isDisabled() && await button("后一天").isDisabled());
  assert.match(await card.locator(".wan-counter").innerText(), /WAN 接口累计\s*下载\s*1 MB\s*上传\s*0 B/);

  await refresh(history);
  await card.getByText(/每天 00:00 起算/).waitFor();
  assert.deepEqual(await totals.allTextContents(), ["14 KB", "7 KB", "21 KB"]);
  assert.equal(await card.locator(".traffic-bar").count(), 7);
  await button("近90天").tap();
  assert.equal(await card.locator(".traffic-bar").count(), 90);
  await chart.press("Home");
  await refresh(history, { download: 0, upload: 0 });
  await card.locator(".wan-counter").getByText("0 B", { exact: true }).nth(1).waitFor();
  assert.equal(await button("近90天").getAttribute("aria-pressed"), "true");
  assert.equal(await card.locator("time").getAttribute("datetime"), daily[89].date);
  for (const width of [320, 390, 741, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    assert.ok(await card.evaluate(el => el.scrollWidth <= el.clientWidth + 1
      && el.clientWidth === el.parentElement!.clientWidth), width + "px 路由器流量卡片宽度");
  }
  await button("当天").tap();
  assert.equal(await chart.count(), 0);
  await refresh({ ...history, totals: [] });
  await card.getByText(/暂时无法读取按日统计/).waitFor();
  assert.match(await card.locator(".wan-counter").innerText(), /1 MB/);
  assert.ok(await page.getByRole("meter", { name: "CPU 使用率" }).isVisible());
});
