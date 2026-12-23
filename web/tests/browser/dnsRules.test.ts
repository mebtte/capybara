import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DnsCommand } from "../../src/api/dnsRules.ts";
import { dnsState, feed, mapped, preset } from "../dnsFixture.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: width < 980 ? 568 : 810 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  const state = dnsState([mapped("nas.lan", "192.168.1.1", "fd00::1")]);
  const writes: DnsCommand[] = [];
  const proxy = proxyState();
  proxy.groups[0].id = "g1234567890abcdef";
  await page.route("**/api/session/proxy", route => route.fulfill({ json: proxy }));
  await page.route("**/api/session/dns-rules", route => {
    const req = route.request();
    if (req.method() === "POST") {
      const cmd = req.postDataJSON() as DnsCommand;
      writes.push(cmd);
      const revision = writes.length.toString(16).padStart(32, "0");
      if (cmd.action === "rules") {
        assert.equal(cmd.revision, state.revision);
        state.rules = cmd.rules;
        state.revision = revision;
      } else {
        if (cmd.revision !== state.subscriptionsRevision) return route.fulfill({ status: 412 });
        if (cmd.action === "save") {
          const entry = cmd.subscription;
          if (entry.id === "") state.subscriptions.push({ ...entry, id: feed.id });
          else Object.assign(state.subscriptions.find(s => s.id === entry.id)!, entry);
        }
        if (cmd.action === "delete") state.subscriptions = state.subscriptions.filter(s => s.id !== cmd.id);
        if (cmd.action === "update") {
          state.running = true;
          for (const sub of state.subscriptions) sub.updating = !cmd.id || sub.id === cmd.id;
        }
        state.subscriptionsRevision = revision;
      }
    } else if (state.running) {
      state.running = false;
      for (const sub of state.subscriptions) {
        if (sub.updating) Object.assign(sub, { updating: false, count: 99, ignored: 2, updatedAt: 1800000000, error: "" });
      }
    }
    return route.fulfill({ json: state });
  });
  await page.evaluate(() => { location.hash = "hosts"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const card = page.locator(".host-list");
  const dialog = page.locator(".modal__dialog");
  const switchTab = () => card.getByRole("tab", { name: "订阅" }).tap();
  async function select(label: string, value: string) {
    await dialog.locator(".select").filter({ hasText: label }).locator(".select__trigger").tap();
    await page.getByRole("option", { name: value, exact: true }).tap();
  }
  async function fit() {
    assert.ok(await page.locator(".host-list,.host-row,.modal__body,.modal__dialog").evaluateAll(els =>
      els.every(el => el.scrollWidth <= el.clientWidth + 1)));
    assert.ok(await card.locator(".tabs__tab,.host-actions .button,.host-actions .switch__content").evaluateAll(els =>
      els.every(el => el.clientWidth >= 40 && el.clientHeight >= 40 && el.scrollHeight <= el.clientHeight + 1)));
  }
  await button("添加规则").waitFor();
  return { page, state, button, card, dialog, writes, switchTab, select, fit };
}

for (const width of [320, 1280]) {
  test(width + "px 按范围拦截域名, 按备注筛选, 查询命中来源和停用", async t => {
    const { page, button, card, dialog, state, fit, select } = await open(t, width);
    await fit();
    await button("添加规则").tap();
    await dialog.getByLabel("域名", { exact: true }).fill("Ads.Example.ORG");
    await dialog.getByLabel("IPv4 地址").fill("192.168.1.1");
    await select("匹配方式", "域名及子域名");
    await select("处理方式", "域名拦截");
    await dialog.getByText(/NXDOMAIN/).waitFor();
    assert.equal(await dialog.getByLabel("IPv4 地址").count(), 0);
    await dialog.getByLabel("备注").fill("开屏");
    await fit();
    await button("保存并应用").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(state.rules[1], { name: "ads.example.org", match: "suffix", action: "block",
      enabled: true, ipv4: "", ipv6: "", remark: "开屏" });
    await card.getByPlaceholder("域名或备注").fill("开屏");
    await card.locator(".select__trigger").tap();
    await page.getByRole("option", { name: "域名拦截" }).tap();
    assert.deepEqual(await card.locator(".host-row strong").allTextContents(), ["ads.example.org"]);
    await page.route("**/api/session/dns-rules/lookup?*", route => route.fulfill({ json: { ...state.rules[1], source: "自定义规则" } }));
    await button("查询规则").tap();
    await dialog.getByLabel("域名", { exact: true }).fill("img.ads.example.org");
    await button("查询").tap();
    await dialog.getByText("自定义规则", { exact: true }).waitFor();
    await button("关闭").tap();
    const posted = page.waitForResponse(r => r.request().method() === "POST");
    await card.locator(".host-actions .switch__content").tap();
    await posted;
    assert.equal(state.rules[1].enabled, false);
  });

  test(width + "px 启用预置订阅, 自定义订阅选择代理和周期, 更新后显示统计并删除", async t => {
    const { page, button, card, dialog, state, fit, writes, switchTab, select } = await open(t, width);
    await switchTab();
    await card.getByText("anti-AD", { exact: true }).waitFor();
    await fit();
    assert.equal(await button("删除 anti-AD").count(), 0);
    await card.locator(".host-actions .switch__content").tap();
    await button("更新 anti-AD").waitFor();
    await button("编辑 anti-AD").tap();
    assert.equal(await dialog.getByLabel("订阅地址").count(), 0);
    assert.deepEqual(writes[0], { action: "save", revision: "b".repeat(32), subscription: { ...preset, enabled: true, target: "" } });
    await dialog.getByText("取消", { exact: true }).tap();
    await button("添加订阅").tap();
    await dialog.getByLabel("订阅名称").fill(feed.name);
    await dialog.getByLabel("订阅地址").fill(feed.url);
    await select("规则格式", "AdGuard DNS");
    await select("请求出口", "分组 · 工作");
    await select("更新周期", "每 12 小时");
    await fit();
    await button("保存并应用").tap();
    await dialog.waitFor({ state: "hidden" });
    await card.getByText("分组 · 工作", { exact: true }).waitFor();
    assert.deepEqual(state.subscriptions[1], { ...feed, updateHours: 12, target: "g1234567890abcdef", preset: false, format: "adguard" });
    await button("更新 去广告").tap();
    await card.getByText(/99 条规则.*2 行/).waitFor();
    await fit();
    await button("更新全部").tap();
    await card.getByText(/99 条规则/).nth(1).waitFor();
    assert.deepEqual(writes.slice(2).map(cmd => cmd.action === "update" && cmd.id), [feed.id, ""]);
    await button("删除 去广告").tap();
    await button("确认删除").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(state.subscriptions.length, 1);
  });
}

test("订阅被另一端更改时保护新内容, 显示最新错误并允许手动更新", async t => {
  const { button, card, dialog, state, writes, switchTab, select } = await open(t, 320);
  await switchTab();
  await button("编辑 anti-AD").tap();
  await select("更新周期", "每 1 小时");
  state.subscriptionsRevision = "c".repeat(32);
  Object.assign(state.subscriptions[0], { enabled: true, updateHours: 12, error: "下载失败" });
  await button("保存并应用").tap();
  await button("重新加载").tap();
  await dialog.getByText(/原记录已被修改/).waitFor();
  await button("关闭").tap();
  await card.getByText("下载失败").waitFor();
  assert.equal(writes.length, 1);
  await button("更新 anti-AD").tap();
  await card.getByText(/99 条规则/).waitFor();
  assert.equal(state.subscriptions[0].updateHours, 12);
  assert.equal(await card.getByText("下载失败").count(), 0);
});

test("启用订阅后遇到短时写锁, 自动从等待更新切换到进度并展示实际结果", async t => {
  const { page, state, card, switchTab } = await open(t, 320);
  await switchTab();
  let reads = 0;
  let writes = 0;
  await page.route("**/api/session/dns-rules", route => {
    const sub = state.subscriptions[0];
    if (route.request().method() === "POST") {
      writes++;
      state.subscriptionsRevision = "c".repeat(32);
      Object.assign(sub, { enabled: true, pending: true });
    } else if (++reads === 1) return route.fulfill({ status: 423 });
    else if (reads === 2) {
      state.running = true;
      Object.assign(sub, { pending: false, updating: true });
    } else {
      state.running = false;
      Object.assign(sub, { updating: false, count: 20, updatedAt: 1800000000 });
    }
    return route.fulfill({ json: state });
  });
  await card.locator(".host-actions .switch__content").tap();
  await card.getByText("等待更新", { exact: true }).waitFor();
  await card.locator(".host-row").getByText("正在更新", { exact: true }).waitFor();
  await card.getByText(/20 条规则/).waitFor();
  assert.equal(writes, 1);
  assert.equal(reads, 3);
  assert.equal(await card.getByRole("alert").count(), 0);
});
