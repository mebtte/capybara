import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chromium } from "playwright";
import { openRouter, session } from "./router.ts";

test("状态页读后台历史, 温度曲线偏好跨页面保存, 无传感器时隐藏温度卡", async t => {
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN", hasTouch: true });
  page.setDefaultTimeout(5000);
  await openRouter(page);

  const time = Date.UTC(2026, 11, 20, 12) / 1000;
  const temperatures = [{ id: "soc", name: "SoC", celsius: 52.8 }, { id: "phy", name: "WiFi 5 GHz", celsius: 58 }];
  const points = [
    { time: time - 600, cpu: 20, memory: 28, download: 1000, upload: 500, temperatures: { soc: 51, phy: 55 } },
    { time: time - 300, cpu: 15, memory: 25, download: 0, temperatures: { soc: 52, phy: 57 } },
    { time, cpu: 25, memory: 29, download: 1000, upload: 500, temperatures: { soc: 52.8, phy: 58 } },
  ];
  let sensors = temperatures;
  await page.route("**/api/session/status-history?*", route => route.fulfill({ json: { time, points, temperatures: sensors } }));
  await page.reload();

  const temp = page.getByRole("region", { name: "硬件温度" });
  const cpu = page.getByRole("meter", { name: "CPU 使用率" });
  await cpu.getByText("12.5%").waitFor();
  await page.locator('.status-trend [data-series="cpu"] path[stroke]').first().waitFor({ state: "attached" });
  assert.equal(await page.getByText(/近\s*24 小时|最近采样|实时下载/).count(), 0);
  const system = page.locator(".status-card").filter({ has: page.getByText("系统信息", { exact: true }) });
  await system.getByText("设备名", { exact: true }).waitFor();
  assert.ok(await system.getByText("运行时间", { exact: true }).isVisible());
  assert.equal(await page.locator(".device-banner").count(), 0);

  const soc = temp.getByRole("button", { name: "SoC温度曲线" });
  const wifi = temp.getByRole("button", { name: "WiFi 5 GHz温度曲线" });
  await soc.tap();
  assert.equal(await temp.locator('[data-series="soc"]').count(), 0);
  await page.reload();
  await wifi.waitFor();
  assert.equal(await soc.getAttribute("aria-pressed"), "false");
  assert.equal(await temp.locator('[data-series="phy"]').count(), 1);
  assert.ok(await temp.locator('[data-series="phy"] path[stroke]').first().evaluate(path =>
    getComputedStyle(path).strokeDasharray === "none" && getComputedStyle(path).strokeWidth === "1.25px"));
  const stroke = await temp.locator('[data-series="phy"] path[stroke]').first().evaluate(path => getComputedStyle(path).stroke);
  const selectedStyle = await wifi.evaluate(button => {
    const { backgroundColor, color } = getComputedStyle(button);
    return { backgroundColor, color };
  });
  assert.equal(selectedStyle.color, stroke);
  assert.notEqual(selectedStyle.backgroundColor, stroke);
  assert.notEqual(selectedStyle.backgroundColor, "rgba(0, 0, 0, 0)");
  assert.equal(await wifi.locator("strong").innerText(), "58°C");
  await wifi.tap();
  await temp.getByText("点击传感器显示曲线").waitFor();
  await soc.tap();
  await temp.locator('[data-series="soc"]').waitFor();

  for (const width of [320, 390, 741, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    assert.ok(await temp.evaluate(el => el.scrollWidth <= el.clientWidth + 1), width + "px 温度卡片宽度");
    assert.ok(await page.locator(".traffic-card").evaluate(el => {
      const footer = el.querySelector(".status-footer")!.getBoundingClientRect();
      return footer.top - el.querySelector(".status-chart")!.getBoundingClientRect().bottom <= 13
        && el.getBoundingClientRect().bottom - footer.bottom <= 25;
    }),
    width + "px 网络图表与底部指标间距");
  }
  assert.ok(await temp.locator(".temperature-sensors").evaluate(el => {
    const [first, second] = Array.from(el.querySelectorAll("button"), button => button.getBoundingClientRect());
    return first.left === el.getBoundingClientRect().left && second.left - first.right <= 9;
  }));
  await page.setViewportSize({ width: 390, height: 844 });
  const menuTrigger = temp.getByRole("button", { name: "温度曲线", exact: true });
  await menuTrigger.tap();
  assert.equal(await soc.count(), 0);
  const tempMenu = page.getByRole("menu", { name: "温度曲线", exact: true });
  const socOption = tempMenu.getByRole("menuitemcheckbox", { name: /SoC/ });
  const wifiOption = tempMenu.getByRole("menuitemcheckbox", { name: /WiFi 5 GHz/ });
  assert.equal(await socOption.getAttribute("aria-checked"), "true");
  assert.equal(await wifiOption.getAttribute("aria-checked"), "false");
  await wifiOption.tap();
  assert.equal(await wifiOption.getAttribute("aria-checked"), "true");
  await socOption.tap();
  assert.equal(await temp.locator('[data-series="soc"]').count(), 0);
  assert.equal(await temp.locator('[data-series="phy"]').count(), 1);
  await page.reload();
  await menuTrigger.tap();
  assert.equal(await socOption.getAttribute("aria-checked"), "false");
  assert.equal(await wifiOption.getAttribute("aria-checked"), "true");
  await page.setViewportSize({ width: 1280, height: 844 });
  await wifi.waitFor();
  assert.equal(await wifi.getAttribute("aria-pressed"), "true");
  sensors = [];
  await page.reload();
  await page.getByRole("meter", { name: "CPU 使用率" }).waitFor();
  assert.equal(await temp.count(), 0);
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
  await page.setViewportSize({ width: 390, height: 844 });
  const rangeMenu = page.getByRole("menu", { name: "统计范围" });
  await card.getByRole("button", { name: "统计范围: 近90天" }).tap();
  assert.equal(await card.locator(".traffic-range").count(), 0);
  assert.equal(await rangeMenu.getByRole("menuitemradio", { name: "近90天" }).getAttribute("aria-checked"), "true");
  await rangeMenu.getByRole("menuitemradio", { name: "近3天" }).tap();
  await rangeMenu.waitFor({ state: "hidden" });
  await card.getByRole("button", { name: "统计范围: 近3天" }).waitFor();
  assert.equal(await card.locator(".traffic-bar").count(), 3);
  await refresh(history);
  await card.getByRole("button", { name: "统计范围: 近3天" }).waitFor();
  await page.setViewportSize({ width: 1280, height: 844 });
  await button("近3天").waitFor();
  assert.equal(await button("近3天").getAttribute("aria-pressed"), "true");
  await button("当天").tap();
  assert.equal(await chart.count(), 0);
  await refresh({ ...history, totals: [] });
  await card.getByText(/暂时无法读取按日统计/).waitFor();
  assert.match(await card.locator(".wan-counter").innerText(), /1 MB/);
  assert.ok(await page.getByRole("meter", { name: "CPU 使用率" }).isVisible());
});
