import { compactChoices } from "./compactChoices.ts";
import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function traffic(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 800 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "devices"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const openDetails = () => page.getByRole("button", { name: /Living-Room/ }).tap();
  return { page, button, openDetails };
}

const trafficSample = {
  mac: "02:12:34:56:78:9a", start: "2026-12-20T08:00:00+08:00",
  daily: Array.from({ length: 90 }, (_, age) => ({
    date: new Date(Date.UTC(2026, 11, 20 - age)).toISOString().slice(0, 10),
    state: "ready", upload: 1024, download: 2048,
  })),
  totals: [1, 3, 7, 30, 90].map(days => ({ download: days * 2048, upload: days * 1024 })),
};

for (const width of [320, 1280]) {
  test(`${width}px 流量存储提醒与统计和重置共存, 恢复后自动清除`, async t => {
    const { page, button, openDetails } = await traffic(t, width);
    let recovered = false;
    const storage = { overdueDays: 3, lowSpaceBytes: width === 320 ? 0 : 4 * 1024 ** 2 - 1 };
    await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: {
      ...trafficSample,
      storage: recovered ? undefined : storage,
    } }));
    await openDetails();
    const warning = page.getByRole("status").filter({ hasText: "流量存储提醒" });
    await warning.waitFor();
    assert.match(await warning.innerText(), /3 天.*待归档.*日志.*cron/);
    assert.match(await warning.innerText(), width === 320 ? /仅剩 0 B.*释放空间/ : /仅剩 3\.99 MiB.*释放空间/);
    assert.ok(await page.locator(".device-details").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.ok(await warning.evaluate(el => {
      const title = el.querySelector(".alert__title")!;
      const icon = el.querySelector("svg")!.getBoundingClientRect();
      const line = title.getBoundingClientRect().top + parseFloat(getComputedStyle(title).lineHeight) / 2;
      return Math.abs(icon.top + icon.height / 2 - line) <= 1;
    }));

    await compactChoices(page).choose("近3天");
    await page.getByText("9 KB", { exact: true }).waitFor();
    await button("重置流量统计").tap();
    await page.getByRole("dialog").getByText("取消", { exact: true }).tap();
    await page.getByRole("dialog", { name: "重置流量统计" }).waitFor({ state: "detached" });
    recovered = true;
    await warning.waitFor({ state: "detached" });
    await page.getByText("0 B/s").first().waitFor();
    await compactChoices(page).selected("近3天");
    assert.ok(await button("重置流量统计").isEnabled());
  });

  test(`${width}px 修复归档计划时保留速率和统计, 计划被修改后重新核对`, async t => {
    const { page, button, openDetails } = await traffic(t, width);
    const initial = { reason: "apply", retrying: true, revision: "a".repeat(32) };
    const edited = { reason: "conflict", retrying: false, revision: "b".repeat(32) };
    let issue: typeof initial | undefined = initial;
    let state = "idle", finish = false;
    const writes: unknown[] = [];
    await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: {
      ...trafficSample, storage: { overdueDays: 3 }, archiveIssue: issue,
    } }));
    await page.route("**/api/session/traffic-archive", route => {
      const request = route.request();
      if (request.method() === "POST") {
        writes.push(request.postDataJSON());
        state = "running";
        return route.fulfill({ status: 202, json: { state, reason: "" } });
      }
      // 首次修复失败. 用户重试前另一端改写了任务, 再次检查时任务已恢复.
      if (state === "running" && finish) {
        state = ["failed", "changed", "success"][writes.length - 1];
        if (state === "changed") issue = edited;
        if (state === "success") issue = undefined;
      }
      return route.fulfill({ json: { state, reason: state === "failed" ? "apply" : "" } });
    });
    await openDetails();
    const warning = page.getByRole("status").filter({ hasText: "流量归档计划异常" });
    const storage = page.getByRole("status").filter({ hasText: "流量存储提醒" });
    await warning.getByText(/自动重试/).first().waitFor();
    await storage.waitFor();
    await compactChoices(page).choose("近3天");
    await page.getByText("9 KB", { exact: true }).waitFor();
    await page.getByText("0 B/s").first().waitFor();
    const checkTraffic = async () => {
      assert.ok(await page.locator(".device-details").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
      await compactChoices(page).selected("近3天");
      assert.ok(await page.getByText("9 KB", { exact: true }).isVisible());
      assert.ok(await page.getByText("0 B/s").first().isVisible());
      assert.ok(await storage.isVisible());
      assert.ok(await button("重置流量统计").isEnabled());
    };
    await checkTraffic();
    assert.equal(writes.length, 0);
    await button("修复归档计划").tap();
    await warning.getByText("正在修复归档计划").waitFor();
    await checkTraffic();
    finish = true;
    await button("重试").tap();
    await button("重新检查").waitFor();
    assert.match(await warning.innerText(), /归档计划已变化.*手动修改/);
    assert.doesNotMatch(await warning.innerText(), /自动重试/);
    assert.equal(await button("修复归档计划").count(), 0);
    assert.deepEqual(writes, [{ expected: initial.revision }, { expected: initial.revision }]);
    await checkTraffic();
    await button("重新检查").tap();
    await warning.waitFor({ state: "detached" });
    assert.deepEqual(writes.at(2), { expected: edited.revision });
    assert.equal(writes.length, 3);
    await checkTraffic();
  });
}

test("服务状态已变化时刷新按钮并等待用户重新确认", async t => {
  const { page, button, openDetails } = await traffic(t, 320);
  const states = [
    [502, "启动服务", "stopped"], [424, "安装并启用", "missing"],
    [409, "切换为按天统计", "monthly"], [412, "修复配置", "mismatch"],
  ] as const;
  let current = 0, running = false;
  const writes: unknown[] = [];
  await page.route("**/api/session/device-traffic?*", route => current < states.length
    ? route.fulfill({ status: states[current][0] }) : route.fallback());
  await page.route("**/api/session/traffic-setup", route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      running = true;
      return route.fulfill({ status: 202, json: { state: "running", reason: "" } });
    }
    if (running) current++;
    running = false;
    const state = current === states.length ? "success" : current ? "changed" : "idle";
    return route.fulfill({ json: { state, reason: "" } });
  });
  await openDetails();
  for (const [index, [, label]] of states.entries()) {
    await button(label).waitFor();
    if (index) await page.getByText(/服务状态已变化.*请重新确认/).waitFor();
    assert.equal(writes.length, index);
    await button(label).tap();
  }
  await page.getByText("采样中").first().waitFor();
  assert.deepEqual(writes, states.map(([, , expected]) => ({ expected })));
});

test("运行配置不一致时单独暂停流量, 确认修复后可重试并自动重新采样", async t => {
  const { page, button, openDetails } = await traffic(t, 320);
  let reads = 0, starts = 0, polls = 0;
  await page.route("**/api/session/device-traffic?*", route =>
    ++reads === 1 ? route.fulfill({ status: 412 }) : route.fallback());
  await page.route("**/api/session/traffic-setup", route => {
    const running = { state: "running", reason: "" };
    if (route.request().method() === "POST") {
      starts++;
      polls = 0;
      return route.fulfill({ status: 202, json: running });
    }
    if (!starts) return route.fulfill({ json: { state: "idle", reason: "" } });
    if (++polls === 1) return route.fulfill({ json: running });
    return route.fulfill({ json: starts === 1
      ? { state: "failed", reason: "config" } : { state: "success", reason: "" } });
  });
  await openDetails();
  await page.getByText(/统计周期或存储目录.*保存当前统计并重启 nlbwmon/).waitFor();
  assert.ok(await page.locator(".device-details").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  assert.equal(await page.locator(".traffic-values").count(), 0);
  assert.equal(await button("切换为按天统计").count(), 0);
  await button("修改限速").tap();
  await page.getByRole("dialog").getByText("取消", { exact: true }).tap();
  assert.equal(starts, 0);
  await button("修复配置").tap();
  await page.getByText(/正在设置服务/).waitFor();
  await page.getByText(/保存流量统计.*配置失败/).waitFor();
  assert.equal(reads, 1);
  assert.equal(starts, 1);
  await button("重试").tap();
  await page.getByText("采样中").first().waitFor();
  await page.getByText("0 B/s").first().waitFor();
  assert.equal(starts, 2);
  assert.ok(reads >= 3);
});

test("确认重置时发现运行配置不一致, 修复成功后由用户重新确认重置", async t => {
  const { page, button, openDetails } = await traffic(t, 1280);
  let resets = 0, starts = 0;
  await page.route("**/api/session/traffic-reset", route => {
    resets++;
    return route.fulfill({ status: 412 });
  });
  await page.route("**/api/session/traffic-setup", route => {
    if (route.request().method() === "GET") return route.fulfill({ json: { state: "idle", reason: "" } });
    starts++;
    return route.fulfill({ status: 202, json: { state: "success", reason: "" } });
  });
  await openDetails();
  await button("重置流量统计").tap();
  await button("确认重置").tap();
  await page.getByText(/修复后请重新确认重置/).waitFor();
  assert.equal(await page.getByRole("dialog", { name: "重置流量统计" }).count(), 0);
  assert.equal(await page.locator(".traffic-values").count(), 0);
  assert.equal(starts, 0);
  await button("修复配置").tap();
  await button("重置流量统计").waitFor();
  assert.equal(starts, 1);
  assert.equal(resets, 1);
});

for (const width of [320, 390, 1280]) {
  test(width + "px 设备详情按五档切换日统计, 堆叠柱状图支持触摸和键盘选日", async t => {
    const { page, button, openDetails } = await traffic(t, width);
    await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: trafficSample }));
    await openDetails();
    const chart = page.getByRole("slider", { name: "每日流量" });
    const bars = page.locator(".traffic-daily .traffic-bar");
    const selected = () => page.locator(".traffic-daily time[datetime]").getAttribute("datetime");
    const ranges = page.locator(".traffic-range button,.traffic-range-menu-button");
    await ranges.first().waitFor();
    assert.deepEqual(await compactChoices(page).names(), ["当天", "近3天", "近7天", "近30天", "近90天"]);
    await compactChoices(page).selected("近7天");
    assert.deepEqual(await page.locator(".traffic-totals dd").allTextContents(), ["14 KB", "7 KB", "21 KB"]);
    assert.equal(await bars.count(), 7);
    for (const days of [1, 3, 7, 30, 90]) {
      const name = days === 1 ? "当天" : "近" + days + "天";
      await compactChoices(page).choose(name);
      await page.locator(".traffic-totals dd").getByText(3 * days + " KB", { exact: true }).waitFor();
      await compactChoices(page).selected(name);
      assert.equal(await chart.count(), days === 1 ? 0 : 1);
      if (days > 1) {
        assert.deepEqual(await bars.evaluateAll(items => items.map(el => el.getAttribute("data-date"))),
          trafficSample.daily.slice(0, days).reverse().map(row => row.date));
        assert.equal(await chart.getAttribute("aria-valuemax"), String(days));
        assert.equal(await chart.getAttribute("aria-valuenow"), String(days));
        assert.equal(await selected(), trafficSample.daily[0].date);
      }
      assert.ok(await page.locator(".device-dialog, .device-details, .traffic-range, .traffic-daily").evaluateAll(items =>
        items.every(el => el.scrollWidth <= el.clientWidth + 1)));
      if (width < 980) assert.ok(await ranges.evaluateAll(items => items.every(el => el.clientHeight >= 40)));
    }
    const description = await chart.getAttribute("aria-valuetext") ?? "";
    for (const value of [trafficSample.daily[0].date, "下载", "2 KB", "上传", "1 KB", "合计", "3 KB"]) {
      assert.ok(description.includes(value), description);
    }
    assert.ok(await bars.last().evaluate(el => {
      const down = el.querySelector('[data-series="download"]')!.getBoundingClientRect();
      const up = el.querySelector('[data-series="upload"]')!.getBoundingClientRect();
      // 把 SVG 末端换算到屏幕坐标, 确认折线始终落在最后一根堆叠柱的顶端中心.
      const line = el.parentElement!.querySelector<SVGPathElement>(".traffic-trend path")!;
      const end = line.getPointAtLength(line.getTotalLength()).matrixTransform(line.getScreenCTM()!);
      return Math.abs(end.x - up.x - up.width / 2) < 1 && Math.abs(end.y - up.top) < 1
        && up.width > 0 && up.height > 0 && Math.abs(down.height - 2 * up.height) <= 2
        && Math.abs(down.x - up.x) <= 1 && Math.min(Math.abs(down.top - up.bottom), Math.abs(up.top - down.bottom)) <= 2;
    }));
    await chart.press("Home");
    assert.equal(await selected(), trafficSample.daily[89].date);
    assert.ok(await button("前一天").isDisabled());
    await chart.press("ArrowRight");
    assert.equal(await selected(), trafficSample.daily[88].date);
    await chart.press("End");
    assert.ok(await button("后一天").isDisabled());
    await chart.press("ArrowLeft");
    assert.equal(await selected(), trafficSample.daily[1].date);
    await compactChoices(page).choose("近3天");
    assert.equal(await selected(), trafficSample.daily[0].date);
    await chart.tap();
    assert.equal(await selected(), trafficSample.daily[1].date);
    await button("前一天").tap();
    assert.equal(await selected(), trafficSample.daily[2].date);
    await button("后一天").tap();
    assert.equal(await selected(), trafficSample.daily[1].date);
  });
}

test("每日流量区分零流量和缺失数据, 刷新后保留选中日期并显示恢复的读数", async t => {
  const { page, openDetails } = await traffic(t, 320);
  const daily = trafficSample.daily.slice(0, 7).map(row => ({ ...row }));
  daily[1].upload = daily[1].download = 0;
  daily[2].state = "unavailable";
  daily[3].state = "incomplete";
  daily[4].state = "loading";
  await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: { ...trafficSample, daily } }));
  await openDetails();
  const chart = page.getByRole("slider", { name: "每日流量" });
  for (const expected of ["0 B", "缺少每日明细", "数据不完整", "读取中"]) {
    await chart.press("ArrowLeft");
    assert.ok((await chart.getAttribute("aria-valuetext"))?.includes(expected));
  }
  daily[4] = { ...daily[4], state: "ready", download: 4096 };
  await page.locator('[role="slider"][aria-valuetext*="5 KB"]').waitFor();
  assert.equal(await page.locator(".traffic-daily time[datetime]").getAttribute("datetime"), daily[4].date);
});

test("自然日缺档时设备保持速率采样, 旧周期仅在选中旧记录时标明", async t => {
  const { page, button, openDetails } = await traffic(t, 320);
  const legacyUntil = trafficSample.daily[2].date;
  await page.route("**/api/session/device-traffic?*", route => route.fulfill({ json: {
    ...trafficSample, start: "2026-12-20T00:00:00+08:00", legacyUntil, states: Array(5).fill("incomplete"),
  } }));
  await openDetails();
  const totals = page.locator(".traffic-totals");
  await totals.getByText(/缺少零点快照/).waitFor();
  assert.deepEqual(await totals.locator("dd").allTextContents(), ["—", "—", "—"]);
  await page.getByText("0 B/s").first().waitFor();
  await compactChoices(page).choose("近3天");
  await totals.getByText(/2026-12-18.*旧周期/).waitFor();
  const chart = page.getByRole("slider", { name: "每日流量" });
  assert.match(await chart.getAttribute("aria-valuetext") ?? "", /2026-12-20.*数据不完整/);
  assert.equal(await chart.locator(".traffic-bar").last().locator(".traffic-stack").count(), 0);
  await chart.press("Home");
  assert.match(await chart.getAttribute("aria-valuetext") ?? "", /2026-12-18.*旧周期.*3 KB/);
  await chart.press("ArrowRight");
  assert.doesNotMatch(await chart.getAttribute("aria-valuetext") ?? "", /旧周期/);
  assert.ok(await page.locator(".traffic").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
});
