import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Page } from "playwright";
import { deviceDetails } from "./deviceActions.ts";
import { openRouter, session } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function phone(t: TestContext, width: number, height: number, signedIn = true) {
  const page = await browser.newPage({
    viewport: { width, height }, isMobile: true, hasTouch: true, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page, signedIn);
  return page;
}

function button(page: Page, name: string) {
  return page.getByRole("button", { name, exact: true });
}

test("状态页刷新公网速率和网络数量, 离线和读数缺失时保留其它有效指标", async t => {
  const page = await phone(t, 320, 844);
  const metrics = page.locator(".network-metrics");
  await metrics.first().waitFor();
  await page.getByText("自动刷新", { exact: true }).tap();
  assert.deepEqual(await metrics.locator("dt").allTextContents(), ["实时下载", "实时上传", "WiFi 网络", "连接设备"]);
  const values = metrics.locator("dd");
  assert.deepEqual(await values.allTextContents(), ["12.5 MB/s", "640 KB/s", "2 个", "2 台"]);

  // 只刷新状态接口, 分别覆盖空闲读数, 接口断开和较长的速率文本.
  const { system } = session;
  async function refresh(wan: typeof system.wan, wifiCount?: number, deviceCount?: number) {
    await page.route("**/api/session", route => route.fulfill({ json: {
      ...session, system: { ...system, wan, wifiCount, deviceCount },
    } }), { times: 1 });
    await button(page, "刷新").tap();
  }
  await refresh({ ...system.wan, rate: { download: 0, upload: -1 } }, 0);
  await metrics.getByText("0 B/s").waitFor();
  assert.deepEqual(await values.allTextContents(), ["0 B/s", "—", "0 个", "—"]);
  await refresh({ ...system.wan, up: false }, -1, 0);
  await metrics.getByText("0 台").waitFor();
  assert.deepEqual(await values.allTextContents(), ["—", "—", "—", "0 台"]);
  await refresh({ ...system.wan, rate: { download: 1023.75 * 1024 ** 2, upload: 1024 } }, 12, 123);
  await metrics.getByText("123 台").waitFor();
  assert.deepEqual(await values.allTextContents(), ["1023.75 MB/s", "1 KB/s", "12 个", "123 台"]);
  for (const width of [320, 390, 741, 981, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await checkAlignment(page, ".status-card", ".card__title", ".card__title svg");
    await checkAlignment(page, ".network-metrics > div", "dt", "dt svg");
    assert.ok(await page.locator(".wan-rates").evaluate(el => ["dt", "dd"].every(tag => {
      const [download, upload] = el.querySelectorAll(tag);
      return Math.abs(download.getBoundingClientRect().top - upload.getBoundingClientRect().top) <= 1;
    })), `${width}px 上下行速率错行`);
    assert.ok(await page.locator(".status-trend").evaluateAll(charts => charts.length === 3 && charts.every(chart => {
      const graph = chart.getBoundingClientRect();
      const card = chart.closest(".card")!.getBoundingClientRect();
      return graph.width > 100 && graph.left >= card.left && graph.right <= card.right;
    })), `${width}px 趋势图宽度不足或溢出`);
    assert.ok(await values.evaluateAll(items => items.every(item =>
      item.scrollWidth <= item.clientWidth + 1 && item.clientHeight <= parseFloat(getComputedStyle(item).lineHeight) + 1
    )), `${width}px 网络指标换行或溢出`);
  }
});

test("CPU 使用率与在线核心数随状态刷新, 区分采样失败和空闲", async t => {
  const page = await phone(t, 320, 844);
  const cpu = page.getByRole("meter", { name: "CPU 使用率" });
  await cpu.getByText("12.5%").waitFor();
  await cpu.getByText("2 核", { exact: true }).waitFor();
  assert.equal(await cpu.getAttribute("aria-valuemax"), "100");
  assert.equal(await cpu.getAttribute("aria-valuenow"), "12.5");
  assert.equal(await page.getByText("平均负载").count(), 0);

  await page.getByText("自动刷新", { exact: true }).tap();
  let cpuUsage: number | undefined;
  let cpuCores: number | undefined;
  await page.route("**/api/session", route => route.fulfill({ json: {
    ...session, system: { ...session.system, cpuUsage, cpuCores },
  } }));
  await button(page, "刷新").tap();
  await page.locator(".resources").getByText("暂不可用").waitFor();
  assert.equal(await cpu.count(), 0);
  assert.equal(await page.getByRole("meter").count(), 2);
  cpuUsage = 0;
  await button(page, "刷新").tap();
  await cpu.getByText("0%", { exact: true }).waitFor();
  assert.doesNotMatch(await cpu.innerText(), /核/);
  cpuUsage = 100;
  cpuCores = 4;
  await button(page, "刷新").tap();
  await cpu.getByText("100%", { exact: true }).waitFor();
  await cpu.getByText("4 核", { exact: true }).waitFor();
});

test("状态页在手机和桌面展示硬盘使用率, 刷新时独立处理缺失和满盘读数", async t => {
  const page = await phone(t, 320, 844);
  const disk = page.getByRole("meter", { name: "硬盘使用率" });
  const memory = page.getByRole("meter", { name: "内存使用率" });
  await disk.getByText("43.05 MiB / 880.13 MiB").waitFor();
  assert.equal(await disk.evaluate(el => el.classList.contains("meter--danger")), false);
  assert.equal(await disk.getAttribute("aria-valuetext"), "5%");
  assert.equal(await disk.getAttribute("aria-valuenow"), String(session.system.disk.used));
  assert.equal(await disk.getAttribute("aria-valuemax"), String(session.system.disk.total));
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    assert.ok(await page.locator(".resources").evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.equal((await disk.boundingBox())?.width, (await memory.boundingBox())?.width);
    assert.equal((await page.getByRole("meter", { name: "CPU 使用率" }).boundingBox())?.width, (await memory.boundingBox())?.width);
  }

  // 用手动刷新模拟设备先缺少统计, 随后恢复上报.
  await page.getByText("自动刷新", { exact: true }).tap();
  let usage: { used: number | null; total: number } | undefined;
  await page.route("**/api/session", route => route.fulfill({ json: {
    ...session, system: { ...session.system, disk: usage },
  } }));
  await button(page, "刷新").tap();
  await page.locator(".resources").getByText("暂不可用").waitFor();
  assert.equal(await disk.count(), 0);
  assert.equal(await memory.getAttribute("aria-valuetext"), "28%");
  usage = { used: 900, total: 1000 };
  await button(page, "刷新").tap();
  await disk.getByText("90%").waitFor();
  assert.ok(await disk.evaluate(el => el.classList.contains("meter--danger")));
  usage = { used: null, total: 2 ** 30 };
  await button(page, "刷新").tap();
  await page.locator(".resources").getByText("暂不可用").waitFor();
  assert.equal(await disk.count(), 0);
  usage = { used: 2 ** 30, total: 2 ** 30 };
  await button(page, "刷新").tap();
  await disk.getByText("1 GiB / 1 GiB").waitFor();
  assert.equal(await disk.getAttribute("aria-valuetext"), "100%");
});

async function navigate(page: Page, name: string) {
  await button(page, "打开主菜单").tap();
  const menu = page.getByRole("navigation", { name: "主菜单" });
  if (["DNS 概览", "加密 DNS", "域名规则"].includes(name)) {
    const dns = menu.getByRole("button", { name: "DNS", exact: true });
    if (await dns.getAttribute("aria-expanded") !== "true") await dns.tap();
    await menu.getByRole("group", { name: "DNS" }).getByRole("button", { name: name === "DNS 概览" ? "概览" : name }).tap();
  } else await menu.getByRole("button", { name, exact: true }).tap();
  await menu.waitFor({ state: "hidden" });
  await page.getByRole("heading", { name, level: 1, exact: true }).waitFor();
}

// 用首行的行框作基准, 同时覆盖短标题和折行的设备名, 允许亚像素取整.
async function checkAlignment(page: Page, rows: string, label: string, ...items: string[]) {
  const list = page.locator(rows);
  await list.first().waitFor();
  const offsets = await list.evaluateAll((elements, { label, items }) => elements.flatMap(row => {
    const title = row.querySelector(label)!;
    const style = getComputedStyle(title);
    const center = title.getBoundingClientRect().top + parseFloat(style.paddingTop) + parseFloat(style.lineHeight) / 2;
    return items.map(selector => {
      const box = row.querySelector(selector)!.getBoundingClientRect();
      return { selector, offset: box.top + box.height / 2 - center };
    });
  }), { label, items });
  for (const { selector, offset } of offsets) {
    assert.ok(Math.abs(offset) <= 1, `${label} 和 ${selector} 相差 ${offset}px`);
  }
}

test("设备, 无线网卡和测速图标对齐主文案, 名称换行时保持首行对齐", async t => {
  const page = await phone(t, 390, 844);
  await navigate(page, "设备管理");
  for (const width of [320, 390, 481, 640, 641, 751, 981, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await checkAlignment(page, ".device-summary", ".device-identity strong", ".chevron", ".device-link svg");
    const overflow = await page.locator(".device-summary").evaluateAll(rows => rows.map(row => row.scrollWidth - row.clientWidth));
    assert.ok(overflow.every(px => px <= 1), `${width}px 设备行溢出 ${overflow}px`);
    assert.ok(await page.locator(".device-summary").evaluateAll(rows => rows.every(row =>
      row.clientHeight >= 40 && row.clientWidth === row.parentElement!.clientWidth)));
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await navigate(page, "WiFi");
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 844 });
    await checkAlignment(page, ".radio-identity", "strong", "svg");
    await checkAlignment(page, ".wifi-band", "span", ".chip");
    await checkAlignment(page, ".wifi-network", ".wifi-name", ".wifi-identity .chip");
    if (width <= 390) await checkAlignment(page, ".wifi-network", ".wifi-name", ".wifi-edit svg");
  }
  await page.setViewportSize({ width: 390, height: 844 });
  await navigate(page, "测速");
  await checkAlignment(page, ".speed-metrics > div", "dt", "dt svg", "dd strong", "dd span");
});

test("设备行打开详情后加载流量和限速, 键盘逐层关闭弹窗后焦点回到原设备", async t => {
  const page = await phone(t, 320, 844);
  const requests = new Set<string>();
  page.on("request", request => {
    const path = new URL(request.url()).pathname.split("/").at(-1)!;
    if (["device-traffic", "device-limits", "proxy"].includes(path)) requests.add(path);
  });
  await navigate(page, "设备管理");
  const row = button(page, "Living-Room");
  await row.waitFor();
  assert.equal(await page.locator(".device-details,.device-actions").count(), 0);
  assert.equal(await row.getByRole("button").count(), 0);
  assert.doesNotMatch(await row.innerText(), /02:12|2001:db8|phy1|dBm|修改|拉黑/);
  assert.equal(requests.size, 0);
  await row.press("Enter");
  const details = deviceDetails(page);
  await details.getByText("02:12:34:56:78:9A").waitFor();
  await details.getByText("-54 dBm").waitFor();
  await details.getByText("2001:db8:1234:5678:abcd:abcd:abcd:abcd").waitFor();
  await details.getByText("流量统计", { exact: true }).waitFor();
  await button(page, "修改限速").waitFor();
  await button(page, "设置代理").waitFor();
  assert.equal(requests.size, 3);
  const actions = details.getByRole("group", { name: "设备操作" }).getByRole("button");
  assert.deepEqual(await actions.allTextContents(), ["设置设备别名", "修改设备名", "设置固定 IP", "拉黑"]);
  assert.ok(await actions.evaluateAll(items => items.every(item => item.clientHeight >= 40)));
  const block = details.getByRole("button", { name: "拉黑", exact: true });
  await block.press("Enter");
  await page.getByRole("dialog", { name: "拉黑设备" }).getByText("02:12:34:56:78:9A").waitFor();
  await page.keyboard.press("Escape");
  await block.and(page.locator(":focus")).waitFor();
  await page.keyboard.press("Escape");
  await row.and(page.locator(":focus")).waitFor();
  assert.equal(await page.locator(".device-details").count(), 0);
});

test("限速保存和取消待确认时关闭旧表单, 重新加载后按最新配置编辑", async t => {
  const page = await phone(t, 320, 568);
  await navigate(page, "设备管理");
  await page.getByRole("button", { name: /Living-Room/ }).tap();
  await button(page, "修改限速").tap();
  const dialog = page.getByRole("dialog", { name: "修改限速" });
  await dialog.getByLabel("下载限速").fill("60");
  let attempts = 0;
  let cleared = false;
  await page.route("**/api/session/device-limits", route => {
    if (route.request().method() === "PUT") return route.fulfill({ status: ++attempts === 1 ? 424 : 409 });
    if (attempts === 2) return route.fallback();
    return route.fulfill({ json: { limits: [], active: cleared, offloading: false } });
  });
  await button(page, "保存").tap();
  await dialog.getByText(/nftables/).waitFor();
  await button(page, "保存").tap();
  const panel = page.locator(".device-limits");
  await panel.getByText(/自动重试/).waitFor();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(await panel.locator(".limit-actions").count(), 0);
  assert.equal(await panel.locator(".limit-values").count(), 0);
  await button(page, "重新加载").tap();
  await button(page, "取消限速").tap();
  await panel.getByText(/自动重试/).waitFor();
  assert.equal(await panel.locator(".limit-actions").count(), 0);
  await button(page, "重新加载").tap();
  await panel.getByText("限速状态待确认").waitFor();
  assert.equal(await panel.locator(".limit-values").count(), 0);
  cleared = true;
  await button(page, "重新加载").tap();
  await button(page, "设置限速").waitFor();
  assert.equal(attempts, 3);
});

test("流量计数保存失败可再次确认, 受理重置后仅重新读取统计", async t => {
  const page = await phone(t, 390, 844);
  await navigate(page, "设备管理");
  await page.getByRole("button", { name: /Living-Room/ }).tap();
  let resets = 0;
  await page.route("**/api/session/traffic-reset", route => route.fulfill({ status: ++resets === 1 ? 507 : 202 }));
  const reset = button(page, "重置流量统计");
  await reset.tap();
  const dialog = page.getByRole("dialog", { name: "重置流量统计" });
  await button(page, "确认重置").tap();
  await dialog.getByText(/nlbwmon.*原统计已保留/).waitFor();
  assert.equal(resets, 1);
  await button(page, "确认重置").tap();
  await dialog.getByText(/下一次有效采样/).waitFor();
  await page.route("**/api/session/device-traffic?*", route => route.fulfill({ status: 507 }), { times: 1 });
  await button(page, "完成").tap();
  await page.getByText(/流量重置待确认/).waitFor();
  assert.equal(await reset.count(), 0);
  assert.equal(await button(page, "安装并启用").count(), 0);
  await button(page, "重新加载").tap();
  await reset.waitFor();
  assert.equal(resets, 2);
});

test("设备重置确认过期时刷新统计, 重新打开后才允许再次重置", async t => {
  const page = await phone(t, 390, 844);
  await navigate(page, "设备管理");
  await page.getByRole("button", { name: /Living-Room/ }).tap();
  const writes: string[] = [];
  let reads = 0;
  await page.route("**/api/session/traffic-reset?*", route =>
    route.fulfill({ json: { revision: (++reads === 1 ? "a" : "b").repeat(32) } }));
  await page.route("**/api/session/traffic-reset", route => {
    writes.push(route.request().postDataJSON().revision);
    return writes.length === 1
      ? route.fulfill({ status: 412, headers: { "X-Capybara-Reset-Changed": "1" } })
      : route.fulfill({ status: 204 });
  });
  const open = button(page, "重置流量统计");
  await open.tap();
  await button(page, "确认重置").tap();
  const dialog = page.getByRole("dialog", { name: "重置流量统计" });
  await dialog.getByRole("alert").getByText(/重置记录已变化/).waitFor();
  assert.equal(await button(page, "确认重置").count(), 0);
  await dialog.getByRole("button", { name: "重新加载", exact: true }).tap();
  await open.waitFor();
  assert.equal(writes.length, 1);
  await open.tap();
  await button(page, "确认重置").tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, ["a".repeat(32), "b".repeat(32)]);
});

test("旧重启计划入口转到定时任务, 返回系统页可单独确认立即重启", async t => {
  const page = await phone(t, 1280, 800);
  await button(page, "系统").click();
  const reboot = page.locator(".page-header").getByRole("button", { name: "立即重启" });
  await reboot.waitFor();
  await page.evaluate(() => { location.hash = "reboot-plan"; });
  await page.waitForURL("**/#tasks");
  await button(page, "新建任务").waitFor();
  assert.equal(await button(page, "定时任务").getAttribute("aria-current"), "page");
  assert.equal(await button(page, "重启计划").count(), 0);
  assert.equal(await reboot.count(), 0);
  await page.goBack();
  await page.waitForURL("**/#system");
  const requests: string[] = [];
  await page.route("**/api/session/reboot", route => {
    requests.push(route.request().method());
    return route.fulfill({ status: 423 });
  });
  await reboot.click();
  await page.getByRole("dialog").getByText("取消", { exact: true }).click();
  assert.deepEqual(requests, []);
  await reboot.click();
  await button(page, "确认重启").click();
  await page.getByText(/系统忙/).waitFor();
  assert.deepEqual(requests, ["POST"]);

  // 首次从旧书签打开时同样替换地址.
  await page.goto("http://capybara.test/?bookmark#reboot-plan");
  await page.waitForURL("**/?bookmark#tasks");
  await page.getByRole("heading", { name: "定时任务", level: 1 }).waitFor();
});

test("从日志按需打开开关机记录, 加载失败可重试, 当前时长跟随路由器时钟", async t => {
  const page = await phone(t, 320, 568);
  await page.clock.install();
  const history = [
    { started: "2026-12-20T08:10:11+08:00", stopped: null, current: true },
    ...Array.from({ length: 9 }, (_, i) => ({
      started: `2026-12-${19 - i}T08:10:11+08:00`, stopped: `2026-12-${19 - i}T09:10:11+08:00`, current: false,
    })),
  ];
  let reads = 0;
  await page.route("**/api/session/power-history", route => ++reads === 1
    ? route.fulfill({ status: 503 }) : route.fulfill({ json: { history } }));
  await navigate(page, "系统");
  const row = page.locator(".system-row").filter({ hasText: "路由器时间" });
  await row.getByText(/09:10:/).waitFor();
  const open = button(page, "开关机记录");
  assert.equal(await open.count(), 0);
  await navigate(page, "日志");
  await page.getByText("已加载连接设备", { exact: true }).waitFor();
  const [historyBox, exportBox] = await Promise.all([open.boundingBox(), button(page, "导出日志").boundingBox()]);
  assert.ok(historyBox && exportBox && Math.abs(historyBox.y - exportBox.y) <= 1);
  assert.ok(historyBox.height >= 40 && exportBox.height >= 40);
  await page.getByText("自动刷新", { exact: true }).tap();
  assert.equal(reads, 0);
  await page.clock.fastForward(60_000);
  await open.tap();
  const dialog = page.getByRole("dialog", { name: "开关机记录" });
  await dialog.getByRole("button", { name: "重新加载" }).tap();
  await dialog.getByText(/^01:01:/).waitFor();
  await page.clock.fastForward(60_000);
  await dialog.getByText(/^01:02:/).waitFor();
  assert.equal(await dialog.locator("tbody tr").count(), 10);
  for (const [width, height] of [[320, 568], [740, 320], [1280, 800]]) {
    await page.setViewportSize({ width, height });
    await dialog.locator("tbody tr").last().scrollIntoViewIfNeeded();
    assert.ok(await dialog.evaluate(el => {
      const box = el.getBoundingClientRect();
      const close = el.querySelector("button[aria-label='关闭']")!.getBoundingClientRect();
      const last = el.querySelector("tbody tr:last-child")!.getBoundingClientRect();
      return close.top >= box.top && last.bottom <= box.bottom + 1 && [el, ...el.querySelectorAll(".modal__body,tr")]
        .every(part => part.scrollWidth <= part.clientWidth + 1);
    }), `${width}px 开关机记录布局溢出`);
  }
  await button(page, "关闭").tap();
  await dialog.waitFor({ state: "hidden" });
  await open.tap();
  await dialog.getByText("本次开机").waitFor();
  assert.equal(reads, 3);
});

test("服务日志加载失败后仍可打开开关机记录", async t => {
  const page = await phone(t, 320, 568);
  await page.route("**/api/session/logs", route => route.fulfill({ status: 503 }));
  await navigate(page, "日志");
  await page.getByText(/日志服务暂时不可用/).waitFor();
  await button(page, "开关机记录").tap();
  const dialog = page.getByRole("dialog", { name: "开关机记录" });
  await dialog.getByText("本次开机").waitFor();
  assert.equal(await dialog.locator('td[data-label="运行时长"]').textContent(), "-");
});

test("时区保存待确认或已回滚时保留所选时区, 手动重试成功后显示最新设置", async t => {
  const page = await phone(t, 390, 844);
  await navigate(page, "系统");
  await button(page, "编辑系统时区").tap();
  const dialog = page.getByRole("dialog");
  const zone = dialog.getByRole("combobox");
  await zone.fill("Asia/Tokyo");
  await page.getByRole("option", { name: "Asia/Tokyo" }).tap();
  const writes: unknown[] = [];
  await page.route("**/api/session/timezone", route => {
    if (route.request().method() !== "PUT") return route.fallback();
    writes.push(route.request().postDataJSON());
    if (writes.length < 3) return route.fulfill({ status: writes.length === 1 ? 409 : 502 });
    return route.fulfill({ json: {
      routerTime: "2026-12-20T10:10:11+09:00", current: "Asia/Tokyo", zones: ["Asia/Shanghai", "Asia/Tokyo"], revision: "b".repeat(32),
    } });
  });
  for (const hint of [/自动重试.*系统日志/, /已恢复原时区和 cron 服务状态/]) {
    await button(page, "保存").tap();
    await dialog.getByText(hint).waitFor();
    assert.equal(await zone.inputValue(), "Asia/Tokyo");
  }
  await button(page, "保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".system-settings").getByText("Asia/Tokyo", { exact: true }).waitFor();
  assert.deepEqual(writes, Array(3).fill({ zone: "Asia/Tokyo", revision: "a".repeat(32) }));
});

test("手机上开关与标签横向并排, 长标签保持单行", async t => {
  const page = await phone(t, 320, 844);
  async function checkSwitches(scope: string) {
    const rows = scope + " .switch__content";
    for (const width of [320, 375, 430, 600]) {
      await page.setViewportSize({ width, height: 844 });
      await checkAlignment(page, rows, ".label", ".switch__control");
      assert.ok(await page.locator(rows).evaluateAll(items => items.every(item => {
        const label = item.querySelector(".label")!;
        const text = label.getBoundingClientRect();
        const control = item.querySelector(".switch__control")!.getBoundingClientRect();
        return text.width > 0 && text.height <= parseFloat(getComputedStyle(label).lineHeight) + 1 &&
          text.right <= control.left && label.scrollWidth <= label.clientWidth + 1;
      })), `${width}px ${scope}`);
    }
  }

  await checkSwitches(".status-actions");
  await navigate(page, "日志");
  await checkSwitches(".log-list");
  await checkSwitches(".status-actions");
  await navigate(page, "WiFi");
  await button(page, "客厅 编辑 WiFi").tap();
  await checkSwitches(".wifi-switches");
  await page.getByRole("dialog").getByText("取消", { exact: true }).tap();
  await button(page, "添加 WiFi").tap();
  await checkSwitches(".wifi-switches");
});

test("横屏首屏可以登录, 菜单能滚动到退出登录并在确认后退出", async t => {
  const page = await phone(t, 740, 320, false);
  const login = button(page, "登录");
  const box = await login.boundingBox();
  assert.ok(box && box.y >= 0 && box.y + box.height <= 320);
  await page.getByPlaceholder("请输入密码").fill("test");
  await login.tap();
  await button(page, "打开主菜单").tap();
  assert.ok(await page.locator(".sidebar-item").evaluateAll(items =>
    items.length > 1 && items.every(item => item.clientHeight >= 44)));
  const logout = button(page, "退出登录");
  await logout.tap();
  const dialog = page.getByRole("dialog", { name: "退出登录" });
  await dialog.getByRole("button", { name: "取消" }).tap();
  await dialog.waitFor({ state: "hidden" });
  await logout.tap();
  await dialog.getByRole("button", { name: "确认退出" }).tap();
  await login.waitFor();
});

test("退出失败时收起菜单并展示页顶错误", async t => {
  const page = await phone(t, 375, 667);
  await page.route("**/api/session", route => route.request().method() === "DELETE"
    ? route.fulfill({ status: 503 }) : route.fallback());
  await page.locator(".network").last().scrollIntoViewIfNeeded();
  await button(page, "打开主菜单").tap();
  await button(page, "退出登录").tap();
  await button(page, "确认退出").tap();
  await page.getByRole("alert").waitFor();
  assert.equal(await page.evaluate(() => window.scrollY), 0);
});

test("菜单支持遮罩, Esc 和关闭按钮, 返回宽屏保留折叠状态", async t => {
  const page = await phone(t, 1280, 800);
  await button(page, "收起侧边栏").tap();
  await page.setViewportSize({ width: 390, height: 844 });
  const open = button(page, "打开主菜单");
  const drawer = page.getByRole("dialog", { name: "主菜单" });
  await open.tap();
  assert.equal(await drawer.locator('[aria-current="page"]').innerText(), "状态");
  await page.touchscreen.tap(370, 150);
  await drawer.waitFor({ state: "hidden" });
  await open.press("Enter");
  await drawer.waitFor();
  await page.keyboard.press("Escape");
  await drawer.waitFor({ state: "hidden" });
  await page.waitForFunction(() => document.activeElement?.getAttribute("aria-label") === "打开主菜单");
  await open.tap();
  await button(page, "关闭主菜单").tap();
  await open.tap();
  await drawer.waitFor();
  await page.setViewportSize({ width: 1280, height: 800 });
  await drawer.waitFor({ state: "hidden" });
  await button(page, "展开侧边栏").tap();
  await button(page, "收起侧边栏").waitFor();
});

const pages = {
  "状态": ".network",
  "设备管理": ".device-summary",
  "WiFi": ".wifi-network",
  "DNS 概览": ".dns-summary",
  "加密 DNS": ".doh-card .chip",
  "域名规则": ".host-actions",
  "定时任务": ".task-page .card",
  "同步与备份": ".sync-row",
  "测速": ".speed-metrics",
  "日志": ".log-row",
  "系统": ".system-row:nth-child(3)",
  "设置": ".update-actions",
};

for (const [width, height] of [[320, 568], [390, 844], [844, 390]]) {
  test(`${width}x${height} 各页使用完整宽度, 列表和详情适配视口`, async t => {
    const page = await phone(t, width, height);
    for (const [title, content] of Object.entries(pages)) {
      await navigate(page, title);
      await page.locator(content).first().waitFor();
      if (title === "设备管理") {
        await page.getByRole("button", { name: /Living-Room/ }).tap();
        await page.locator(".traffic-values").first().waitFor();
        await button(page, "修改限速").waitFor();
      }
      if (title === "日志") {
        await page.locator(".log-row").tap();
        await button(page, "复制日志").waitFor();
      }
      const fits = await page.evaluate(() => {
        const viewport = document.documentElement.clientWidth;
        return document.querySelector("main")?.clientWidth === viewport &&
          [document.documentElement, ...document.querySelectorAll(".card,.page-header,.device-details,.log-details")]
            .every(el => el.scrollWidth <= el.clientWidth + 1);
      });
      assert.ok(fits, title);
      if (title === "设备管理") await deviceDetails(page).getByRole("button", { name: "关闭" }).tap();
    }
  });
}

test("短屏编辑表单可滚动到末尾并操作, 关闭后继续浏览", async t => {
  const page = await phone(t, 740, 320);
  for (const [title, trigger] of [
    ["域名规则", "添加规则"], ["WiFi", "添加 WiFi"], ["WiFi", "客厅 编辑 WiFi"], ["WiFi", "radio0 编辑网卡"],
    ["同步与备份", "配置 WebDAV"], ["系统", "编辑系统时区"], ["设置", "编辑运行端口"],
  ]) {
    await navigate(page, title);
    await button(page, trigger).tap();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    if (trigger === "添加 WiFi") await dialog.getByText("允许访问管理页", { exact: true }).tap();
    // 验证操作区可以实际滚入弹窗, 避免只检查 DOM 中是否存在按钮.
    const cancel = dialog.getByText("取消", { exact: true });
    await cancel.scrollIntoViewIfNeeded();
    assert.ok(await dialog.evaluate(el => {
      const bounds = el.getBoundingClientRect();
      const footer = el.querySelector(".modal__footer")!.getBoundingClientRect();
      return bounds.top >= 0 && bounds.bottom <= innerHeight && footer.bottom <= bounds.bottom + 1 &&
        el.scrollWidth <= el.clientWidth + 1;
    }), trigger);
    await cancel.tap();
    await dialog.waitFor({ state: "hidden" });
  }
});

test("编辑时可用高度缩小, 保留输入并可操作表单末尾的开关", async t => {
  const page = await phone(t, 320, 568);
  await navigate(page, "WiFi");
  await button(page, "添加 WiFi").tap();
  const dialog = page.getByRole("dialog");
  const name = dialog.getByPlaceholder("最多 32 个 UTF-8 字节");
  await name.fill("Guest");
  await page.setViewportSize({ width: 320, height: 280 });
  assert.equal(await name.inputValue(), "Guest");
  assert.ok(await name.evaluate(el => parseFloat(getComputedStyle(el).fontSize) >= 16));
  await dialog.getByText("允许访问管理页", { exact: true }).tap();
  await dialog.getByText("取消", { exact: true }).tap();
  await dialog.waitFor({ state: "hidden" });
  await button(page, "radio0 编辑网卡").tap();
  await page.setViewportSize({ width: 320, height: 568 });
  const fields = dialog.locator(".radio-fields");
  await fields.waitFor();
  assert.ok(await fields.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  await dialog.getByText("取消", { exact: true }).tap();
});
