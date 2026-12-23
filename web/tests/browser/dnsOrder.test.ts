import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Locator } from "playwright";
import type { DnsCommand } from "../../src/api/dnsRules.ts";
import { dnsState, feed, preset } from "../dnsFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const projects = [
  ["anti-ad", "anti-AD", "privacy-protection-tools/anti-AD"],
  ["adrules", "AdRules", "Cats-Team/AdRules"],
  ["hagezi-light", "HaGeZi Light", "hagezi/dns-blocklists"],
  ["adguard-dns", "AdGuard DNS Filter", "AdguardTeam/AdGuardSDNSFilter"],
  ["adblock-dns-lite", "AdBlock DNS Lite", "217heidai/adblockfilters"],
  ["oisd-small", "oisd Small", "sjhgvr/oisd"],
  ["hagezi-pro", "HaGeZi Pro", "hagezi/dns-blocklists"],
];
const custom = [feed, { ...feed, name: "补充名单", id: "d".repeat(32) }, { ...feed, name: "工作", id: "e".repeat(32) }];
const presets = projects.map(([id, name]) => ({ ...preset, id, name }));

async function open(t: TestContext, width: number, count?: number) {
  const page = await browser.newPage({
    viewport: { width, height: width < 980 ? 568 : 900 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(4000);
  await openRouter(page);
  const state = dnsState();
  state.subscriptions = count
    ? [...presets, feed, ...Array.from({ length: count - 1 }, (_, i) => ({ ...feed, id: i.toString(16).padStart(32, "0"), name: "名单 " + i }))]
    : [...presets, { ...preset, id: "unknown", name: "其它来源", error: "服务器暂时不可用, 请稍后重试".repeat(5) }, ...custom];
  state.customRevision = "1".repeat(32);
  state.presetRevision = "2".repeat(32);
  const writes: DnsCommand[] = [];
  await page.route("**/api/session/dns-rules", route => {
    if (route.request().method() === "POST") {
      const cmd = route.request().postDataJSON() as DnsCommand;
      writes.push(cmd);
      assert.equal(cmd.action, "reorder");
      const key = cmd.preset ? "presetRevision" : "customRevision";
      if (cmd.revision !== state[key]) return route.fulfill({ status: 412 });
      state[key] = (writes.length + 2).toString(16).padStart(32, "0");
      const group = state.subscriptions.filter(s => s.preset === cmd.preset);
      assert.deepEqual(new Set(group.map(s => s.id)), new Set(cmd.ids));
      const ordered = cmd.ids.map(id => group.find(s => s.id === id)!);
      state.subscriptions = [...ordered, ...state.subscriptions.filter(s => s.preset !== cmd.preset)];
    }
    return route.fulfill({ json: state });
  });
  await page.evaluate(() => { location.hash = "hosts"; });
  const card = page.locator(".host-list");
  await card.getByRole("tab", { name: "订阅" }).tap();
  const rows = card.getByRole("list", { name: "自定义订阅" }).getByRole("listitem");
  const defaults = card.getByRole("list", { name: "预置订阅" }).getByRole("listitem");
  const grip = (name: string) => card.getByRole("button", { name: "调整顺序 " + name, exact: true });
  await grip(feed.name).waitFor();
  return { page, state, writes, card, rows, defaults, grip };
}

async function center(locator: Locator) {
  const box = (await locator.boundingBox())!;
  assert.ok(box.width >= 40 && box.height >= 40);
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

test("7 个预置订阅独立于 32 个自定义订阅的上限", async t => {
  for (const count of [31, 32]) {
    const { card, rows, defaults } = await open(t, 320, count);
    assert.equal(await rows.count(), count);
    assert.equal(await defaults.count(), 7);
    assert.equal(await card.getByRole("button", { name: "添加订阅" }).isDisabled(), count === 32);
  }
});

for (const width of [320, 1280]) {
  test(width + "px 自定义订阅在前, 预置标题打开对应的 GitHub 项目", async t => {
    const { card, rows, defaults, writes, page } = await open(t, width);
    assert.ok((await rows.first().boundingBox())!.y < (await defaults.first().boundingBox())!.y);
    assert.ok(await card.locator(".host-row").evaluateAll(els => els.every(el => el.scrollWidth <= el.clientWidth)));
    assert.ok(await card.locator(".host-row").evaluateAll(els => els.every(el => {
      const grip = el.querySelector(".grip")!.getBoundingClientRect();
      const title = el.querySelector("strong,a")!.getBoundingClientRect();
      return Math.abs(grip.y + grip.height / 2 - title.y - title.height / 2) <= 1;
    })));
    assert.equal(await rows.getByRole("link").count(), 0);
    assert.equal(await defaults.last().getByRole("link").count(), 0);
    for (const [, name, repo] of projects) {
      const link = defaults.getByRole("link", { name, exact: true });
      assert.equal(await link.getAttribute("href"), "https://github.com/" + repo);
      assert.equal(await link.getAttribute("target"), "_blank");
      assert.equal(await link.getAttribute("rel"), "noopener noreferrer");
      const icon = (await link.locator("svg").boundingBox())!, title = (await link.boundingBox())!;
      assert.ok(Math.abs(icon.y + icon.height / 2 - title.y - title.height / 2) <= 1);
    }
    await page.context().route("https://github.com/**", route => route.fulfill({ body: "project" }));
    const popup = page.waitForEvent("popup");
    await defaults.first().getByRole("link").tap();
    const project = await popup;
    assert.equal(project.url(), "https://github.com/privacy-protection-tools/anti-AD");
    assert.equal(await project.evaluate(() => window.opener), null);
    await project.close();
    assert.deepEqual(writes, []);
  });

  test(width + "px 拖动自定义和预置订阅, 取消时保留顺序, 按组提交完整 ID", async t => {
    const { card, page, state, writes, grip, rows, defaults } = await open(t, width);
    for (const [from, to, group, isPreset] of [
      ["去广告", "补充名单", rows, false], ["anti-AD", "AdRules", defaults, true],
    ] as const) {
      const start = grip(from), target = grip(to);
      const revision = isPreset ? state.presetRevision : state.customRevision;
      const ids = state.subscriptions.filter(s => s.preset === isPreset).map(s => s.id);
      [ids[0], ids[1]] = [ids[1], ids[0]];
      const before = writes.length;
      await group.first().evaluate(el => el.scrollIntoView({ block: "center" }));
      if (width === 320) {
        const touch = await page.context().newCDPSession(page);
        for (const cancel of [true, false]) {
          await touch.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [await center(start)] });
          await touch.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [await center(target)] });
          await card.locator("[data-dragging]").waitFor();
          await touch.send("Input.dispatchTouchEvent", { type: cancel ? "touchCancel" : "touchEnd", touchPoints: [] });
          await card.locator("[data-dragging]").waitFor({ state: "hidden" });
          if (cancel) assert.equal(writes.length, before);
        }
        await touch.detach();
      } else {
        const a = await center(start), b = await center(target);
        await page.mouse.move(a.x, a.y);
        await page.mouse.down();
        await page.mouse.move(b.x, b.y);
        await page.keyboard.press("Escape");
        await page.mouse.up();
        assert.equal(writes.length, before);
        await start.dragTo(target);
      }
      await group.first().getByText(to, { exact: true }).waitFor();
      assert.deepEqual(writes.slice(before), [{ action: "reorder", preset: isPreset, ids, revision }]);
      assert.equal(page.context().pages().length, 1);
    }
  });
}

test("键盘排序遇到另一端修改, 显示最新顺序, 核对后使用新版本再次提交", async t => {
  const { grip, card, state, rows, writes } = await open(t, 1280);
  state.customRevision = "f".repeat(32);
  state.subscriptions = [...custom.slice().reverse(), ...presets];
  await grip("去广告").press("ArrowDown");
  await card.getByRole("alert").filter({ hasText: "最新顺序" }).waitFor();
  await rows.first().getByText("工作", { exact: true }).waitFor();
  await grip("工作").press("ArrowDown");
  await rows.first().getByText("补充名单", { exact: true }).waitFor();
  assert.deepEqual(writes.map(w => w.revision), ["1".repeat(32), "f".repeat(32)]);
  assert.equal(await card.getByRole("alert").count(), 0);
  await grip("工作").and(card.locator(":focus")).waitFor();
});

test("手机轻触手柄可逐项移动, 拖出当前组时取消", async t => {
  const { page, rows, defaults, grip, writes } = await open(t, 390);
  await rows.last().evaluate(el => el.scrollIntoView({ block: "center" }));
  await grip("工作").dragTo(defaults.first());
  assert.deepEqual(writes, []);
  await grip("工作").tap();
  await page.getByRole("menuitem", { name: "上移" }).tap();
  await rows.nth(1).getByText("工作", { exact: true }).waitFor();
  assert.equal(writes.length, 1);
});
