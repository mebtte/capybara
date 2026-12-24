import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { SyncCommand, SyncResource } from "../../src/api/webdav.ts";
import { openRouter, syncStatus } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const jobs = [
  ["rules", "代理分流规则", "proxy/rules-sync", "00:00"],
  ["outlets", "代理订阅与分组", "proxy/outlets-sync", "00:09"],
  ["hosts", "DNS 自定义规则", "hosts/sync", "00:03"],
  ["subscriptions", "DNS 自定义订阅", "dns-subscriptions/sync", "00:05"],
  ["tasks", "定时任务", "tasks/backup", "00:07"],
] as const;
const revision = "a".repeat(32);
const changed = "b".repeat(32);
const lastAt = Date.parse("2026-12-21T20:43:00+08:00") / 1000;
const now = Date.parse("2026-12-21T23:52:00+08:00") / 1000;

async function open(t: TestContext, width: number) {
  // 浏览器和路由器分属不同时区. 预览和上次执行时间均以路由器为准.
  const page = await browser.newPage({ viewport: { width, height: width === 320 ? 568 : 840 },
    isMobile: width < 980, hasTouch: true, locale: "zh-CN", timezoneId: "UTC", reducedMotion: "reduce" });
  t.after(() => page.close());
  page.setDefaultTimeout(7000);
  await openRouter(page);
  await page.route("**/api/session/webdav", route => route.fulfill({ json: {
    revision, address: "https://nas.lan/", username: "", hasPassword: false,
  } }));
  const writes: [SyncResource, SyncCommand][] = [];
  const state = Object.fromEntries(jobs.map(([key, , , time]) => [key, syncStatus(time, true)]));
  for (const [key, , endpoint] of jobs) {
    await page.route("**/api/session/" + endpoint, route => {
      const job = state[key];
      if (route.request().method() === "POST") {
        const cmd = route.request().postDataJSON();
        writes.push([key, cmd]);
        if (cmd.revision !== job.revision) return route.fulfill({ status: 412 });
        if (cmd.action === "schedule") Object.assign(job, { revision: changed, plan: cmd.plan });
        if (cmd.action === "sync") job.lastAt = lastAt;
      }
      return route.fulfill({ json: job });
    });
  }
  const previews: string[] = [];
  await page.route("**/api/session/tasks/preview", route => {
    const [plan] = route.request().postDataJSON().plans;
    previews.push(plan.cron);
    const [minute, hour, , , day] = plan.cron.split(" ");
    const next = Date.UTC(2026, 11, day === "0" ? 27 : 22, hour === "*" ? 0 : +hour, +minute) / 1000 - 8 * 3600;
    return route.fulfill({ json: { time: now, timezone: "Asia/Shanghai", next: [next] } });
  });
  const row = (key: SyncResource) => page.getByRole("region", { name: jobs.find(j => j[0] === key)![1], exact: true });
  // HeroUI 的周期下拉层也使用 dialog, 编辑框按标题单独定位.
  const dialog = page.getByRole("dialog", { name: /编辑(同步|备份)周期/ });
  const time = dialog.getByLabel("执行时间");
  const edit = (key: SyncResource) => row(key).getByRole("button", { name: /编辑/ }).tap();
  async function save(cron: string, next: string) {
    await dialog.getByText(next, { exact: false }).waitFor();
    assert.equal(previews.at(-1), cron);
    await dialog.getByRole("button", { name: "保存" }).tap();
    await dialog.waitFor({ state: "hidden" });
  }
  const option = (name: string) => page.getByRole("option", { name, exact: true }).tap();
  async function visit() {
    if (width < 980) await page.getByRole("button", { name: "打开主菜单" }).tap();
    await page.getByRole("button", { name: "同步与备份" }).tap();
    await page.getByRole("heading", { name: "同步与备份" }).waitFor();
    for (const [key] of jobs) await row(key).locator(".switch__content").waitFor();
  }
  return { page, visit, dialog, time, state, writes, row, edit, save, option };
}

for (const width of [320, 1280]) {
  test(width + "px 同步与备份逐项设置每小时、每天或每周, 仅修改周期保持手动模式", async t => {
    const { page, visit, dialog, time, state, writes, row, edit, save, option } = await open(t, width);
    await visit();
    for (const [key, , , start] of jobs) await row(key).getByText("每天 " + start).waitFor();
    assert.equal(await page.locator(".sync-row").count(), jobs.length);
    await edit("rules");
    assert.equal(await time.inputValue(), "00:00");
    const choices = dialog.locator(".select__trigger");
    await choices.first().tap();
    const options = page.getByRole("option");
    await options.first().waitFor();
    assert.deepEqual((await options.allInnerTexts()).sort(), ["每小时", "每天", "每周"].sort());
    await option("每小时");
    await choices.last().tap();
    await option("第 26 分");
    await save("26 * * * *", "2026-12-22 00:26");
    await edit("tasks");
    assert.equal(await time.inputValue(), "00:07");
    await time.fill("02:12");
    await save("12 2 * * *", "2026-12-22 02:12");
    await edit("hosts");
    await choices.first().tap();
    await option("每周");
    await choices.last().tap();
    await option("周日");
    await time.fill("23:47");
    assert.equal(await dialog.locator(".switch__content").count(), 0);
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await save("47 23 * * 0", "2026-12-27 23:47");
    assert.deepEqual(writes, [
      ["rules", { action: "schedule", revision, choices: {}, plan: { kind: "hour", time: "00:26", day: 0 } }],
      ["tasks", { action: "schedule", revision, plan: { kind: "daily", time: "02:12", day: 0 } }],
      ["hosts", { action: "schedule", revision, choices: {}, plan: { kind: "week", time: "23:47", day: 0 } }],
    ]);
    assert.ok(Object.values(state).every(job => !job.enabled));
    await page.reload();
    await row("rules").getByText(/每小时.*26/).waitFor();
    await row("hosts").getByText(/周日.*23:47/).waitFor();
    await row("tasks").getByText(/每天 02:12/).waitFor();
    await row("subscriptions").getByText(/每天 00:05/).waitFor();
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".card,.sync-row")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)));
  });
}

test("另一端调整相同计划时重新核对并保存, 其他同步配置独立", async t => {
  const { visit, time, state, writes, row, edit, save } = await open(t, 390);
  await visit();
  await edit("hosts");
  await time.fill("13:25");
  state.hosts.revision = changed;
  state.hosts.plan.time = "11:57";
  await save("25 13 * * *", "2026-12-22 13:25");
  await row("hosts").getByText(/已变化/).waitFor();
  await row("hosts").getByText(/每天 11:57/).waitFor();
  await edit("hosts");
  assert.equal(await time.inputValue(), "11:57");
  await time.fill("13:25");
  state.tasks.revision = "c".repeat(32);
  await save("25 13 * * *", "2026-12-22 13:25");
  await row("hosts").getByText(/每天 13:25/).waitFor();
  assert.deepEqual(writes.map(([key, cmd]) => [key, cmd.revision]), [["hosts", revision], ["hosts", changed]]);
});

test("单项状态加载失败时独立重试, 缺少 cron 时可手动同步", async t => {
  const { page, state, row, writes } = await open(t, 1280);
  state.rules.cron = "missing";
  state.subscriptions.plan.kind = "hour";
  state.subscriptions.plan.time = "00:00";
  await page.route("**/api/session/hosts/sync", route => route.fulfill({ status: 503 }), { times: 1 });
  await page.getByRole("button", { name: "同步与备份" }).tap();
  const retry = row("hosts").getByRole("button", { name: "重新加载" });
  await retry.waitFor();
  await row("subscriptions").getByText("每小时整点").waitFor();
  await row("rules").getByRole("button", { name: "立即同步" }).tap();
  await row("rules").getByText(/20:43/).waitFor();
  await retry.tap();
  await row("hosts").getByText("每天 00:03").waitFor();
  assert.deepEqual(writes, [["rules", { action: "sync", revision, choices: {} }]]);
});

test("订阅页首次手动同步提示令牌共享, 直达对应任务并展示上次成功时间", async t => {
  const { page, row, writes } = await open(t, 320);
  const dialog = page.getByRole("dialog", { name: /立即同步/ });
  await page.evaluate(() => { location.hash = "hosts"; });
  await page.getByRole("tab", { name: "订阅" }).tap();
  const panel = page.getByRole("region", { name: "WebDAV 同步" });
  await panel.getByRole("button", { name: "立即同步" }).tap();
  await dialog.getByText(/令牌/).waitFor();
  assert.deepEqual(writes, []);
  await dialog.getByRole("button", { name: "确认同步" }).tap();
  await panel.getByText(/20:43/).waitFor();
  assert.equal(await panel.getByText(/下次同步/).count(), 0);
  await panel.getByRole("link", { name: "更多配置" }).tap();
  await row("subscriptions").getByText(/20:43/).waitFor();
  assert.equal(new URL(page.url()).hash, "#sync?task=subscriptions");
  assert.equal(await row("subscriptions").getAttribute("data-active"), "true");
  assert.deepEqual(writes, [["subscriptions", { action: "sync", revision, choices: {} }]]);
});
