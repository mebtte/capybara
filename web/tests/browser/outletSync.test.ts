import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { SyncCommand, SyncStatus } from "../../src/api/webdav.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter, syncStatus } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const revision = "a".repeat(32);
const changed = "b".repeat(32);
const lastAt = Date.parse("2026-12-21T20:43:00+08:00") / 1000;

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({ viewport: { width, height: width === 320 ? 568 : 840 },
    isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce" });
  t.after(() => page.close());
  page.setDefaultTimeout(7000);
  await openRouter(page);
  const state: SyncStatus = syncStatus("00:09", true);
  const proxy = proxyState();
  const writes: SyncCommand[] = [];
  await page.route("**/api/session/webdav", route => route.fulfill({ json: {
    revision, address: "https://nas.lan/", username: "", hasPassword: false,
  } }));
  await page.route("**/api/session/proxy", route => route.fulfill({ json: proxy }));
  await page.route("**/api/session/proxy/outlets-sync", route => {
    if (route.request().method() === "POST") {
      const cmd: SyncCommand = route.request().postDataJSON();
      writes.push(cmd);
      if (cmd.action === "enable") Object.assign(state, { enabled: true, nextAt: lastAt + 86400, revision: changed });
      if (cmd.action === "disable") Object.assign(state, { enabled: false, nextAt: 0, revision });
      else Object.assign(state, { running: true, conflicts: undefined });
    } else if (state.running) {
      state.running = false;
      state.lastAt = lastAt;
      proxy.subscriptions[0].name = "新订阅";
      proxy.groups[0].name = "新分组";
    }
    return route.fulfill({ json: state });
  });
  const panel = page.getByRole("region", { name: "WebDAV 同步" });
  const row = page.getByRole("region", { name: "代理订阅与分组", exact: true });
  const dialog = page.getByRole("dialog");
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const visit = (key: string) => page.evaluate(k => { location.hash = k; }, key);
  async function layout() {
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(
      ".sync-row,.proxy-card,.modal__dialog,.modal__body,.radio__content",
    )].every(el => el.scrollWidth <= el.clientWidth + 1)));
  }
  return { page, panel, row, dialog, button, state, writes, visit, layout };
}

for (const width of [320, 1280]) {
  test(width + "px 代理订阅和分组共用同步任务, 手动与自动执行前均提示凭据共享", async t => {
    const { page, panel, row, dialog, button, writes, visit, layout } = await open(t, width);
    await visit("proxy-subscriptions");
    await panel.getByText(/订阅与分组.*上次同步/).waitFor();
    await button("立即同步").tap();
    await dialog.getByText(/完整订阅地址.*明文.*私有目录/).waitFor();
    await layout();
    assert.deepEqual(writes, []);
    await button("确认同步").tap();
    await panel.getByText(/20:43/).waitFor();
    await page.getByRole("tab", { name: "新订阅" }).waitFor();
    await layout();
    await visit("proxy-groups");
    await page.getByRole("tab", { name: "新分组" }).waitFor();
    await panel.getByText(/20:43/).waitFor();
    await panel.getByRole("link", { name: "更多配置" }).tap();
    await row.getByText("每天 00:09").waitFor();
    assert.equal(await row.getAttribute("data-active"), "true");
    assert.equal(new URL(page.url()).hash, "#sync?task=outlets");
    const toggle = row.locator(".switch__content");
    await toggle.tap();
    await dialog.getByText(/明文/).waitFor();
    await dialog.getByText(/每天 00:09/).waitFor();
    await layout();
    assert.equal(writes.length, 1);
    await button("确认开启").tap();
    await row.getByText(/2026-12-22/).waitFor();
    await toggle.tap();
    await row.getByText("仅手动").waitFor();
    await page.goBack();
    await button("立即同步").tap();
    await button("立即同步").waitFor();
    assert.deepEqual(writes.map(w => [w.action, w.revision]), [
      ["sync", revision], ["enable", revision], ["disable", changed], ["sync", revision],
    ]);
  });
}

test("代理冲突核对地址版本, 分组成员和故障转移顺序, 确认后刷新本机列表", async t => {
  const { page, panel, dialog, button, writes, visit, layout, state } = await open(t, 320);
  const sub = { id: "s" + "1".repeat(16), name: "来源", updateHours: 24 as const, autoUpdate: true, addressRevision: revision };
  const member = { subscription: sub.id, subscriptionName: sub.name, all: true as const };
  const node = { subscription: "s" + "2".repeat(16), subscriptionName: "备用来源", node: "节点" + "x".repeat(130) };
  const group = { id: "g" + "3".repeat(16), name: "新分组", strategy: "fallback" as const, members: [member, node] };
  const order = [{ id: group.id, name: group.name }, { id: "g" + "4".repeat(16), name: "备用分组" }];
  const id = "d".repeat(32);
  state.conflicts = [
    { id: revision, local: { proxySubscription: sub }, remote: { proxySubscription: { ...sub, addressRevision: changed } } },
    { id: changed, remote: { proxyGroup: group } },
    { id, local: { order }, remote: { order: order.toReversed() } },
  ];
  await visit("proxy-groups");
  await panel.getByRole("button", { name: "处理冲突" }).tap();
  await dialog.getByText(/地址版本 aaaaaaaa/).waitFor();
  await dialog.getByText(/地址版本 bbbbbbbb/).waitFor();
  await dialog.getByText(/本地.*无此项/).waitFor();
  await dialog.getByText(/故障转移/).waitFor();
  await dialog.getByText("全部节点").waitFor();
  await dialog.getByText(node.node).waitFor();
  await dialog.getByText(/远端.*分组顺序/).waitFor();
  await layout();
  const remote = dialog.locator(".radio__content").filter({ hasText: "远端" });
  for (const choice of await remote.all()) {
    assert.ok(await button("确认同步").isDisabled());
    await choice.locator(".radio__control").tap();
  }
  await button("确认同步").tap();
  await page.getByRole("tab", { name: "新分组" }).waitFor();
  assert.deepEqual(writes, [{ action: "resolve", revision, choices: { [revision]: "remote", [changed]: "remote", [id]: "remote" } }]);
});

test("同名出口和分组引用在核对时提示, 修改选择后保留其他选项", async t => {
  const { panel, dialog, button, writes, visit, state } = await open(t, 320);
  const sub = { id: "s" + "1".repeat(16), name: "工作", updateHours: 12 as const, autoUpdate: true, addressRevision: revision };
  const other = { ...sub, id: "s" + "2".repeat(16) };
  const group = { id: "g" + "3".repeat(16), name: "日常", strategy: "url-test" as const,
    members: [{ subscription: sub.id, subscriptionName: sub.name, all: true as const }] };
  const id = "d".repeat(32);
  state.conflicts = [
    { id: revision, local: { proxySubscription: sub } },
    { id: changed, remote: { proxySubscription: other } },
    { id, local: { proxyGroup: group } },
  ];
  await visit("proxy-subscriptions");
  await panel.getByRole("button", { name: "处理冲突" }).tap();
  const select = (i: number, side: string) => dialog.getByRole("radiogroup", { name: "冲突 " + i })
    .locator(".radio__content").filter({ hasText: side }).tap();
  const confirm = button("确认同步");
  await select(1, "本地");
  await select(2, "远端");
  await select(3, "本地");
  await dialog.getByRole("alert").filter({ hasText: "请保留其中一项" }).waitFor();
  assert.ok(await confirm.isDisabled());
  await select(1, "远端");
  await dialog.getByRole("alert").filter({ hasText: "请同时保留该订阅" }).waitFor();
  assert.ok(await confirm.isDisabled());
  assert.deepEqual(writes, []);
  await select(1, "本地");
  await select(2, "本地");
  await confirm.tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ action: "resolve", revision, choices: { [revision]: "local", [changed]: "local", [id]: "local" } }]);
});
