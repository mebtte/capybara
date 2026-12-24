import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const row = page.locator(".system-row").filter({ hasText: "版本更新" });
  const visit = () => page.evaluate(() => { location.hash = "settings"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.locator(".modal__dialog");
  const state = proxyState();
  const writes: unknown[] = [];
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() === "POST") {
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.revision !== state.programUpdateRevision) return route.fulfill({ status: 412 });
      state.programUpdateTarget = body.target;
      state.programUpdateRevision = writes.length.toString(16).padStart(32, "0");
    }
    return route.fulfill({ json: state });
  });
  async function choose(name: string) {
    await dialog.getByRole("button", { name: /更新出口/ }).tap();
    await page.getByRole("option", { name, exact: true }).tap();
  }
  async function layout() {
    assert.ok(await page.locator(".system-row, .program-outlet, .modal__dialog, .modal__body").evaluateAll(
      rows => rows.every(el => el.scrollWidth <= el.clientWidth + 1)));
    assert.ok(await row.getByRole("button").evaluateAll(items => items.every(b => b.clientHeight >= (innerWidth < 980 ? 40 : 30))));
  }
  return { page, row, visit, button, dialog, state, writes, choose, layout };
}

for (const width of [320, 1280]) {
  test(`${width}px 版本不兼容时显示升级范围, 仅可重新检查`, async t => {
    const { page, row, visit, writes, layout } = await open(t, width);
    const idle = { current: "1.0.0", supported: true, state: "idle" };
    await page.route("**/api/session/update", route => {
      if (route.request().method() === "GET") return route.fulfill({ json: idle });
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 202, json: { ...idle, latest: "1.0.31", state: "failed", reason: "incompatible" } });
    });
    await visit();
    await row.getByRole("button", { name: "检查更新" }).tap();
    await row.getByRole("button", { name: "重新检查" }).waitFor();
    assert.match(await row.getByRole("status").innerText(), /1\.0\.0\s*版本不兼容.*1\.0\.31.*最近 30 个正式版.*中间版本/);
    assert.equal(await row.getByRole("button", { name: /下载更新|重启更新/ }).count(), 0);
    assert.deepEqual(writes, [{ action: "check" }]);
    await layout();
  });

  test(`${width}px 开发版保留更新出口设置, 正式版可打开重启确认框`, async t => {
    const { page, row, visit } = await open(t, width);
    const methods: string[] = [];
    const endpoint = "**/api/session/update";
    await visit();
    await row.getByRole("button", { name: "重启更新" }).tap();
    await page.getByRole("dialog").getByText(/确认安装 1\.0\.1/).waitFor();

    // 旧服务可能已经检查或下载过正式版, 也可能在重启后回退到开发版.
    for (const json of [
      { current: "", state: "idle", supported: false },
      { current: "", state: "available", supported: true, latest: "1.0.1" },
      { current: "", state: "ready", supported: true, latest: "1.0.1" },
      { current: "", state: "failed", supported: false, reason: "rollback" },
    ]) {
      await page.route(endpoint, route => {
        methods.push(route.request().method());
        return route.fulfill({ json });
      });
      await page.reload();
      const status = row.getByRole("status").filter({ hasText: "开发版" });
      await status.waitFor();
      assert.match(await status.innerText(), /在线更新仅适用于正式版/);
      if (json.reason === "rollback") assert.match(await status.innerText(), /已自动恢复原版本$/);
      await row.getByRole("button", { name: "更换出口" }).waitFor();
      assert.equal(await row.getByRole("button").count(), 1);
      assert.equal(await row.getByRole("link").count(), 0);
      assert.ok(await row.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
      await page.unroute(endpoint);
    }
    assert.deepEqual(methods, ["GET", "GET", "GET", "GET"]);
  });

  test(`${width}px 独立选择卡皮巴拉更新出口, 下载前核对另一端的修改, 保护使用中的分组`, async t => {
    const { page, row, visit, button, dialog, state, writes, choose, layout } = await open(t, width);
    const revision = state.programUpdateRevision;
    state.rules.updateTarget = "s1";
    state.subscriptions[1].nodes = [];
    const status = { current: "1.0.0", supported: true, latest: "1.0.1", state: "idle" };
    await page.route("**/api/session/update", route => {
      if (route.request().method() === "GET") return route.fulfill({ json: status });
      const body = route.request().postDataJSON();
      writes.push(body);
      if (body.target !== state.programUpdateTarget) return route.fulfill({ status: 409 });
      status.state = body.action === "check" ? "available" : "ready";
      return route.fulfill({ status: 202, json: status });
    });
    await visit();
    await row.getByText("直连", { exact: true }).waitFor();
    await button("更换出口").tap();
    assert.ok(await button("保存").isDisabled());
    await choose("分组 · 已失效");
    await dialog.getByText(/分组为空/).waitFor();
    await choose("订阅 · 订阅 B");
    await dialog.getByText(/订阅暂无节点/).waitFor();
    await choose("订阅 · 订阅 A");
    await layout();
    assert.deepEqual(writes, []);
    await button("保存").tap();
    await row.getByText("订阅 · 订阅 A").waitFor();
    await button("检查更新").tap();
    await button("下载更新").waitFor();
    state.programUpdateTarget = "g0";
    state.programUpdateRevision = "a".repeat(32);
    await button("下载更新").tap();
    await row.getByText(/更新状态已变更/).waitFor();
    await row.getByText("分组 · 工作").waitFor();
    await layout();
    await button("下载更新").tap();
    await button("重启更新").waitFor();
    assert.deepEqual(writes, [
      { action: "program-update-target", revision, target: "s0" },
      { action: "check", target: "s0" },
      { action: "download", version: "1.0.1", target: "s0" },
      { action: "download", version: "1.0.1", target: "g0" },
    ]);
    await page.evaluate(() => { location.hash = "proxy-groups"; });
    await page.getByRole("tab", { name: "工作", exact: true }).tap();
    await button("删除").tap();
    await dialog.getByText(/卡皮巴拉版本更新正在使用/).waitFor();
    assert.ok(await dialog.getByRole("button", { name: "删除" }).isDisabled());
  });
}

test("另一端检查到不兼容的新版时, 旧页面下载冲突后显示最新版本和升级建议", async t => {
  const { page, row, visit, writes } = await open(t, 390);
  const available = { current: "1.0.0", supported: true, state: "available", latest: "1.0.30" };
  await page.route("**/api/session/update", route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 409 });
    }
    return route.fulfill({ json: writes.length === 0 ? available :
      { ...available, state: "failed", reason: "incompatible", latest: "1.0.31" } });
  });
  await visit();
  await row.getByRole("button", { name: "下载更新" }).tap();
  await row.getByRole("alert").filter({ hasText: /版本不兼容.*1\.0\.31.*中间版本/ }).waitFor();
  assert.equal(await row.getByRole("button", { name: /下载更新|重启更新/ }).count(), 0);
  assert.deepEqual(writes, [{ action: "download", version: "1.0.30" }]);
});

test("开发版可保存更新出口, 过期配置回读后可切换为直连", async t => {
  const { page, row, visit, button, state, writes, choose, layout } = await open(t, 320);
  const revision = state.programUpdateRevision;
  await page.route("**/api/session/update", route => route.fulfill({ json: { current: "", supported: false, state: "idle" } }));
  await visit();
  await button("更换出口").tap();
  await choose("分组 · 工作");
  state.service.running = false;
  state.programUpdateTarget = "s1";
  state.programUpdateRevision = "b".repeat(32);
  await button("保存").tap();
  await row.getByText(/代理配置已变化/).waitFor();
  await row.getByText("订阅 · 订阅 B").waitFor();
  await row.getByText(/Mihomo 未运行/).waitFor();
  await layout();
  await button("更换出口").tap();
  await choose("直连");
  await button("保存").tap();
  await row.getByText("直连", { exact: true }).waitFor();
  assert.deepEqual(writes, [
    { action: "program-update-target", revision, target: "g0" },
    { action: "program-update-target", revision: "b".repeat(32), target: "" },
  ]);
});

test("开发版无代理出口时引导添加订阅, 代理读取失败时仍可直连检查更新", async t => {
  const { page, row, visit, button, state, writes, layout } = await open(t, 320);
  state.groups = [];
  state.subscriptions = [];
  await page.route("**/api/session/update", route => route.fulfill({ json: { current: "", supported: false, state: "idle" } }));
  await visit();
  await row.getByText(/在线更新仅适用于正式版/).waitFor();
  await row.getByText("直连", { exact: true }).waitFor();
  assert.equal(await row.getByRole("link", { name: "添加订阅" }).getAttribute("href"), "#proxy-subscriptions");
  await layout();
  await page.route("**/api/session/proxy", route => route.fulfill({ status: 503 }));
  await page.route("**/api/session/update", route => {
    const check = route.request().method() === "POST";
    if (check) writes.push(route.request().postDataJSON());
    return route.fulfill({ status: check ? 202 : 200, json: { current: "1.0.1", state: check ? "latest" : "idle", supported: true } });
  });
  await page.reload();
  await row.getByText(/读取更新出口失败/).waitFor();
  await button("检查更新").tap();
  await row.getByText("已是最新版本").waitFor();
  assert.deepEqual(writes, [{ action: "check" }]);
});

test("检查更新遇到代理停用时回读状态, 已保存的出口可切回直连", async t => {
  const { page, row, visit, button, state, writes, choose } = await open(t, 390);
  state.programUpdateTarget = "s0";
  await page.route("**/api/session/update", route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      state.service.running = false;
      return route.fulfill({ status: 424 });
    }
    return route.fulfill({ json: { current: "1.0.0", supported: true, state: "idle" } });
  });
  await visit();
  await button("检查更新").tap();
  await row.getByText(/更新出口不可用/).waitFor();
  await row.getByText(/Mihomo 未运行/).waitFor();
  assert.deepEqual(writes, [{ action: "check", target: "s0" }]);
  await button("更换出口").tap();
  await choose("直连");
  await button("保存").tap();
  await row.getByText("直连", { exact: true }).waitFor();
});
