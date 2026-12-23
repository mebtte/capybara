import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Locator } from "playwright";
import type { ProxyCommand } from "../../src/api/proxy.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";
import { checkSearchField } from "./searchField.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number, state = proxyState(), view = "proxy-groups") {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const writes: ProxyCommand[] = [];
  await page.route("**/api/session/proxy", route => {
    const request = route.request();
    if (request.method() === "POST") {
      const body: ProxyCommand = request.postDataJSON();
      writes.push(body);
      const revision = writes.length.toString(16).padStart(32, "0");
      if (body.action === "group-order") {
        if (body.revision !== state.groupOrderRevision) return route.fulfill({ status: 412 });
        state.groups = body.ids.map(id => state.groups.find(g => g.id === id)!);
        state.groupOrderRevision = revision;
      } else if (body.action === "subscription-order") {
        if (body.revision !== state.subscriptionOrderRevision) return route.fulfill({ status: 412 });
        state.subscriptions = body.ids.map(id => state.subscriptions.find(sub => sub.id === id)!);
        state.subscriptionOrderRevision = revision;
      } else if (body.action === "group") {
        const { id, name, members, strategy } = body;
        const group = state.groups.find(g => g.id === id);
        if (body.revision !== (group?.revision ?? "")) return route.fulfill({ status: 412 });
        if (group) Object.assign(group, { name, members, strategy, revision });
        else state.groups.push({ id: "new", name, members, strategy, revision });
      }
    }
    return route.fulfill({ json: state });
  });
  const tab = (name: string) => page.getByRole("tab", { name, exact: true });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const labels = () => page.getByRole("tab").locator("bdi").allTextContents();
  const dialog = page.locator(".modal__dialog");
  await page.evaluate(key => { location.hash = key; }, view);
  await tab("全部").waitFor();
  return { page, state, writes, button, tab, labels, dialog };
}

async function center(element: Locator) {
  const rect = (await element.boundingBox())!;
  return { x: rect.x + rect.width / 2, y: rect.y + rect.height / 2 };
}

test("鼠标跨组拖动与键盘排序保留当前标签, 按顺序版本保存并在冲突后重新确认", async t => {
  const data = proxyState();
  data.groups.push({ ...data.groups[0], id: "g2", name: "备用", members: [] });
  const { page, tab, state, writes, labels } = await open(t, 1280, data);
  const revision = state.groupOrderRevision;
  await tab("全部").dragTo(tab("备用"));
  assert.deepEqual(writes, []);
  await tab("工作").click();
  assert.equal(await tab("工作").getAttribute("aria-selected"), "true");
  await tab("备用").dragTo(tab("工作"));
  await tab("备用").locator(".chip").getByText("0").waitFor();
  await page.waitForFunction(() => document.querySelector("[data-outlet]")?.getAttribute("data-outlet") === "g2");
  assert.deepEqual(await labels(), ["全部", "备用", "工作", "已失效"]);
  assert.deepEqual(writes, [{ action: "group-order", revision, ids: ["g2", "g0", "g1"] }]);
  assert.equal(await tab("工作").getAttribute("aria-selected"), "true");
  await page.reload();
  await tab("工作").waitFor();
  assert.deepEqual(await labels(), ["全部", "备用", "工作", "已失效"]);

  // 另一端先调整顺序, 旧请求收到冲突后重读, 再次移动才覆盖新顺序.
  state.groups.reverse();
  state.groupOrderRevision = "a".repeat(32);
  await tab("工作").click();
  await tab("工作").press("Alt+ArrowRight");
  await page.getByText(/代理配置已变化/).waitFor();
  await tab("工作").waitFor();
  assert.deepEqual(await labels(), ["全部", "已失效", "工作", "备用"]);
  await tab("工作").click();
  await tab("工作").press("Alt+ArrowLeft");
  await page.waitForFunction(() => document.querySelector("[data-outlet]")?.getAttribute("data-outlet") === "g0");
  assert.deepEqual(writes.at(-1), { action: "group-order", revision: "a".repeat(32), ids: ["g0", "g1", "g2"] });
  assert.equal(await tab("工作").getAttribute("aria-selected"), "true");
});

test("拖动订阅后全部节点按新顺序显示, 刷新保留顺序, 分组保持原顺序", async t => {
  const data = proxyState();
  data.subscriptions[1].nodes.pop();
  const { page, tab, labels, writes } = await open(t, 1280, data, "proxy-subscriptions");
  const revision = data.subscriptionOrderRevision;
  await tab("订阅 B").dragTo(tab("订阅 A"));
  await page.waitForFunction(() => document.querySelector("[data-outlet]")?.getAttribute("data-outlet") === "s1");
  assert.deepEqual(writes, [{ action: "subscription-order", revision, ids: ["s1", "s0"] }]);
  assert.equal(await tab("全部").getAttribute("aria-selected"), "true");
  assert.equal(await tab("订阅 B").locator(".chip").innerText(), "1");
  const rows = page.getByRole("list", { name: "节点列表" }).locator("li");
  assert.deepEqual((await rows.allTextContents()).map(row => row.match(/订阅 [AB]/)?.[0]), ["订阅 B", "订阅 A", "订阅 A"]);
  await page.reload();
  await tab("订阅 B").waitFor();
  assert.deepEqual(await labels(), ["全部", "订阅 B", "订阅 A"]);
  await page.evaluate(() => { location.hash = "proxy-groups"; });
  await tab("工作").click();
  assert.deepEqual(await labels(), ["全部", "工作", "已失效"]);
  assert.deepEqual((await rows.allTextContents()).map(row => row.match(/订阅 [AB]/)?.[0]), ["订阅 A", "订阅 B"]);
});

for (const kind of ["分组", "订阅"]) {
  test("手机长按后拖动" + kind + ", 轻触切换, 取消拖动保留原顺序", async t => {
    const data = proxyState();
    const [first, second] = kind === "分组" ? data.groups : data.subscriptions;
    const view = kind === "分组" ? "proxy-groups" : "proxy-subscriptions";
    const { page, tab, labels, writes } = await open(t, 390, data, view);
    const touch = await page.context().newCDPSession(page);
    await tab(first.name).tap();
    const from = await center(tab(first.name)), to = await center(tab(second.name));
    for (const cancel of [true, false]) {
      await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [from] });
      await page.locator("[data-dragging]").waitFor();
      await touch.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [to] });
      await touch.send("Input.dispatchTouchEvent", { type: cancel ? "touchCancel" : "touchEnd", touchPoints: [] });
      await page.locator("[data-dragging]").waitFor({ state: "hidden" });
      if (cancel) assert.deepEqual(writes, []);
    }
    await page.waitForFunction(id => document.querySelector("[data-outlet]")?.getAttribute("data-outlet") === id, second.id);
    assert.deepEqual(await labels(), ["全部", second.name, first.name]);
    assert.equal(await tab(first.name).getAttribute("aria-selected"), "true");
    assert.equal(writes.length, 1);
    await tab(second.name).tap();
    assert.equal(await tab(second.name).getAttribute("aria-selected"), "true");
  });
}

for (const width of [320, 390, 1280]) {
  test(width + "px 分组搜索框的放大镜居中, 文字与分隔线留有间距", async t => {
    const { tab, button, dialog } = await open(t, width);
    await tab("工作").tap();
    await button("编辑").tap();
    const search = dialog.getByRole("searchbox", { name: "搜索订阅或节点" });
    await checkSearchField(search);
    await dialog.locator(".input-group__prefix").tap();
    assert.ok(await search.evaluate(input => input === document.activeElement));
  });
}

for (const width of [320, 1280]) {
  test(width + "px 整个订阅合并已选节点, 更新后按来源展开并同步标签计数", async t => {
    const { page, tab, button, dialog, writes, state } = await open(t, width);
    const count = (name: string, n: number) => tab(name).locator(".chip").getByText(String(n), { exact: true }).waitFor();
    await count("全部", 3);
    await count("工作", 2);
    await tab("工作").tap();
    await button("编辑").tap();
    const all = dialog.getByRole("checkbox", { name: "订阅 A · 全部节点", exact: true });
    await dialog.getByText("订阅 A · 全部节点", { exact: true }).tap();
    assert.ok(await all.isChecked());
    await dialog.getByText("已选成员 · 2 / 256").waitFor();
    await button("上移 订阅 B · 香港 01").tap();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await count("工作", 3);
    await count("全部", 4);
    assert.deepEqual(writes, [{ action: "group", revision: "3".repeat(32), id: "g0", name: "工作", strategy: "fallback",
      members: [{ subscription: "s1", node: "香港 01" }, { subscription: "s0", all: true }] }]);
    const rows = page.getByRole("list", { name: "节点列表" }).locator("li");
    assert.deepEqual(await rows.evaluateAll(items => items.map(item => item.querySelector("bdi")?.textContent)),
      ["香港 01", "香港 01", "东京"]);
    state.subscriptions[0].nodes = [{ name: "新加坡", alive: true, delay: 12 }];
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await rows.getByText("新加坡", { exact: true }).waitFor();
    await count("工作", 2);
    await count("全部", 3);
    assert.equal(writes.length, 1);
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
    await button("编辑").tap();
    assert.ok(await all.isChecked());
    await button("移除 订阅 A · 全部节点").tap();
    await dialog.getByText("订阅 A · 新加坡", { exact: true }).tap();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(state.groups[0].members[1], { subscription: "s0", node: "新加坡" });
  });
}

test("服务停用时添加整个订阅, 启动后显示节点, 被分组引用的订阅保留删除保护", async t => {
  const data = proxyState();
  data.groups = [];
  data.service.running = data.service.enabled = false;
  data.subscriptions.forEach(sub => sub.nodes = []);
  const { page, tab, button, dialog, state } = await open(t, 320, data);
  await button("添加分组").tap();
  await dialog.getByLabel("分组名称").fill("同步");
  await dialog.getByText("订阅 A · 全部节点", { exact: true }).tap();
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await tab("同步").tap();
  await page.getByText("订阅 A (待核对)").waitFor();
  assert.equal(await tab("同步").locator(".chip").innerText(), "0");
  assert.equal(await page.getByText(/分组为空, 当前使用直连/).count(), 0);
  state.service.running = state.service.enabled = true;
  state.subscriptions[0].nodes = proxyState().subscriptions[0].nodes;
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await tab("同步").locator(".chip").getByText("2").waitFor();
  await page.evaluate(() => { location.hash = "proxy-subscriptions"; });
  await tab("订阅 A").tap();
  assert.equal(await tab("订阅 A").locator(".chip").innerText(), "2");
  assert.equal(await tab("全部").locator(".chip").innerText(), "2");
  await button("删除").tap();
  await dialog.getByText(/请先在以下分组.*同步/).waitFor();
  assert.ok(await dialog.getByRole("button", { name: "删除", exact: true }).isDisabled());
});

test("分组达到 256 项时可用整个订阅替换同来源的单节点", async t => {
  const data = proxyState();
  const sub = data.subscriptions[0];
  sub.nodes = Array.from({ length: 256 }, (_, i) => ({ name: "节点" + i, delay: 1, alive: true }));
  data.groups[0].members = sub.nodes.map(node => ({ subscription: sub.id, node: node.name }));
  const { tab, dialog, button, state } = await open(t, 1280, data);
  await tab("工作").click();
  await button("编辑").click();
  const other = dialog.getByRole("checkbox", { name: "订阅 B · 全部节点", exact: true });
  assert.ok(await other.isDisabled());
  await dialog.getByText("订阅 A · 全部节点", { exact: true }).click();
  await dialog.getByText("已选成员 · 1 / 256").waitFor();
  assert.ok(await other.isEnabled());
  await button("保存").click();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(state.groups[0].members, [{ subscription: sub.id, all: true }]);
  assert.equal(await tab("工作").locator(".chip").innerText(), "256");
});

test("标签溢出时横滑滚动, 拖到边缘自动滚动, 保存失败后恢复原顺序", async t => {
  const data = proxyState();
  for (let i = 2; i < 8; i++) data.groups.push({ ...data.groups[0], id: "g" + i, name: "分组 " + i });
  const { page, labels, tab, writes } = await open(t, 390, data);
  const original = await labels();
  const touch = await page.context().newCDPSession(page);
  const from = await center(tab("已失效"));
  await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [from] });
  await touch.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: from.x - 110, y: from.y }] });
  await touch.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await page.waitForFunction(() => document.querySelector(".tabs__list-container__scroller")!.scrollLeft > 0);
  assert.deepEqual(writes, []);
  assert.equal(await tab("全部").getAttribute("aria-selected"), "true");
  // 重新进入页面, 等待标签栏复位后再用鼠标拖动.
  await page.reload();
  await tab("工作").hover();

  // 拦住保存请求, 等待本地预览落位后再模拟服务端失败.
  let release!: () => void;
  const pending = new Promise<void>(resolve => { release = resolve; });
  await page.route("**/api/session/proxy", async route => {
    if (route.request().method() !== "POST") return route.fallback();
    await pending;
    await route.fulfill({ status: 503 });
  });
  const start = await center(tab("工作"));
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await page.mouse.move(355, start.y);
  assert.equal(await tab("工作").getAttribute("data-dragging"), "true");
  await page.waitForFunction(() => {
    const el = document.querySelector(".tabs__list-container__scroller")!;
    return el.scrollLeft + el.clientWidth >= el.scrollWidth - 1;
  });
  const request = page.waitForRequest(req => req.method() === "POST" && req.url().endsWith("/proxy"));
  await page.mouse.up();
  try {
    assert.equal((await request).postDataJSON().ids.at(-1), "g0");
    assert.equal((await labels()).at(-1), "工作");
  } finally {
    release();
  }
  await page.getByRole("alert").filter({ hasText: /代理服务暂时不可用/ }).waitFor();
  assert.deepEqual(await labels(), original);
});
