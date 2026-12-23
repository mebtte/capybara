import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DohCommand, DohState, DohTest } from "../../src/api/doh.ts";
import { presets } from "../../src/api/dohProviders.ts";
import { dnsReport } from "../dnsStatsFixture.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

function router(t: TestContext, initial: DohState["state"] = "missing") {
  const current: DohState = {
    state: initial, revision: "a".repeat(32),
    config: { enabled: !["missing", "disabled"].includes(initial), fallback: true, strategy: "auto", providers: presets },
  };
  const writes: DohCommand[] = [];
  const probes: DohTest[] = [];
  const proxy = proxyState();
  proxy.subscriptions[0].id = "s0123456789abcdef";
  proxy.groups[0].id = "gfedcba9876543210";
  proxy.groups[0].members = [{ subscription: proxy.subscriptions[0].id, all: true }];
  proxy.groups[1].id = "g0123456789abcdef";
  const task = { state: "idle", reason: "", failInstall: false };
  async function open(width = 1280, height = 800, stats = false) {
    const page = await browser.newPage({
      viewport: { width, height }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(6000);
    await openRouter(page);
    if (stats) await page.route("**/api/session/dns-stats?*", route => route.fulfill({ json: dnsReport() }));
    await page.route("**/api/session/proxy", route => route.fulfill({ json: proxy }));
    await page.route("**/api/session/doh", route => route.fulfill({ json: current }));
    await page.route("**/api/session/doh/setup", route => {
      const req = route.request();
      if (req.method() === "GET") return route.fulfill({ json: task });
      const command = req.postDataJSON() as DohCommand;
      writes.push(command);
      task.reason = "";
      if (command.revision !== current.revision) task.state = "changed";
      else if (task.failInstall) {
        task.state = "failed";
        task.reason = command.action === "install" ? "install" : "config";
      } else {
        current.revision = writes.length.toString(16).padStart(32, "0");
        current.config = command.config;
        current.state = command.config.enabled ? "running" : "disabled";
        delete current.statsUpdate;
        delete current.health;
        task.state = "success";
      }
      return route.fulfill({ status: 202, json: { state: "running", reason: "" } });
    });
    await page.route("**/api/session/doh/test", route => {
      const req = route.request().postDataJSON();
      probes.push(req);
      const results = req.providers.map((_: unknown, i: number) =>
        i ? { latencyMs: 0, reason: "timeout" } : { latencyMs: 12, reason: "", addresses: req.domain ? ["192.0.2.1"] : [] });
      return route.fulfill({ json: { results } });
    });
    await page.evaluate(() => { location.hash = "hosts"; });
    const card = page.locator(".doh-card");
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const dialog = page.getByRole("dialog");
    const toggle = (name: string) => card.getByText(name, { exact: true }).tap();
    const strategy = async (name: string) => {
      await card.locator(".select__trigger").tap();
      await page.getByRole("option", { name }).tap();
    };
    await card.locator(".chip").waitFor();
    return { page, card, button, dialog, toggle, strategy };
  }
  return { open, current, writes, task, probes, proxy };
}

test("首次安装预填全部服务商并开启回退, 仅确认后安装, 失败可重试, 启用后可停用并恢复原上游", async t => {
  const { open, writes, current, task } = router(t);
  const { card, button, toggle } = await open();
  assert.deepEqual(await card.locator(".doh-provider bdi").allTextContents(), presets.map(p => p.name));
  assert.ok(await card.getByRole("switch", { name: "故障回退" }).isChecked());
  await card.getByText(/可能以明文传输/).waitFor();
  await button("测试延迟").tap();
  await card.getByText("手动测试 12 ms").waitFor();
  assert.equal(await card.getByText("手动测试 查询超时").count(), presets.length - 1);
  assert.equal(writes.length, 0);
  task.failInstall = true;
  await button("安装并启用").tap();
  await card.getByText(/安装失败/).waitFor();
  assert.equal(writes.length, 1);
  task.failInstall = false;
  await button("安装并启用").tap();
  await card.getByText("运行正常").waitFor();
  assert.deepEqual(writes.map(c => c.action), ["install", "install"]);
  assert.deepEqual(current.config.providers, presets);
  assert.equal(current.config.fallback, true);
  await toggle("启用 DoH");
  await button("确认停用").tap();
  await card.getByText("已停用").waitFor();
  assert.equal(writes.at(-1)?.action, "disable");
  assert.equal(current.config.enabled, false);
  await toggle("启用 DoH");
  await button("确认启用").tap();
  await card.getByText("运行正常").waitFor();
  assert.equal(current.config.enabled, true);
});

for (const [width, height] of [[320, 568], [1280, 800]]) {
  test(width + "px 代理上游统计按已保存的配置更新, 编辑时暂停, 失败可重试", async t => {
    const { open, current, writes, proxy, task } = router(t, "running");
    current.statsUpdate = true;
    current.config.providers = [{ ...presets[3], target: proxy.subscriptions[0].id }];
    const command = { action: "repair", revision: current.revision, config: current.config };
    const { page, card, button, toggle, strategy } = await open(width, height, true);
    const update = card.locator("button").filter({ hasText: "更新统计组件" });
    const prompt = card.getByText(/更新时将重启 DoH 服务/);
    await card.getByRole("slider").waitFor();
    assert.ok(await prompt.evaluate(el => {
      const row = el.parentElement!;
      const b = row.querySelector("button")!.getBoundingClientRect();
      const p = el.getBoundingClientRect();
      return row.scrollWidth <= row.clientWidth + 1 && b.right <= innerWidth && b.left >= 0
        && (b.top >= p.bottom || (b.left >= p.right && Math.abs(b.y + b.height / 2 - p.y - p.height / 2) <= 1));
    }));
    await strategy("并发查询");
    assert.ok(await update.isDisabled());
    await button("放弃更改").tap();
    const modal = page.getByRole("dialog", { name: /停用 DoH|编辑服务商/ });
    for (const show of [() => toggle("启用 DoH"), () => button("编辑 Cloudflare").tap()]) {
      await show();
      await modal.waitFor();
      assert.ok(await update.isDisabled());
      await modal.getByText("取消", { exact: true }).tap();
      await modal.waitFor({ state: "hidden" });
    }
    assert.equal(writes.length, 0);
    task.failInstall = true;
    const refreshed = page.waitForResponse(res => res.url().endsWith("/api/session/doh") && writes.length === 1);
    await update.tap();
    await refreshed;
    await card.getByRole("alert").filter({ hasText: "应用 DNS 配置失败" }).waitFor();
    assert.deepEqual(writes, [command]);
    task.failInstall = false;
    current.revision = "b".repeat(32);
    current.config = { ...current.config, strategy: "ordered" };
    await update.tap();
    await card.getByRole("alert").filter({ hasText: "核对最新配置" }).waitFor();
    await card.locator(".select__trigger").getByText("故障转移").waitFor();
    assert.deepEqual(writes, [command, command]);
    const latest = { action: "repair", revision: current.revision, config: current.config };
    await update.tap();
    await card.getByText(/更新时将重启 DoH 服务|正在更新统计组件/).waitFor({ state: "hidden" });
    await card.getByText("运行正常").waitFor();
    assert.equal(await update.count(), 0);
    assert.deepEqual(writes, [command, command, latest]);
  });

  test(width + "px 展开统计和全部预设时可直接确认停用, 取消保留策略草稿", async t => {
    const { open, current, writes } = router(t, "running");
    const { page, card, dialog, toggle, strategy } = await open(width, height, true);
    const { revision, config } = current;
    await card.getByRole("slider").waitFor();
    await strategy("并发查询");
    await toggle("启用 DoH");
    const confirm = dialog.getByRole("button", { name: "确认停用" });
    // tap 会自动滚动到按钮, 先核对弹窗初次显示时的可见范围.
    await confirm.waitFor();
    assert.ok(await confirm.evaluate(el => {
      const box = el.getBoundingClientRect();
      return box.top >= 0 && box.bottom <= innerHeight && box.left >= 0 && box.right <= innerWidth;
    }));
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(writes.length, 0);
    const enabled = card.getByRole("switch", { name: "启用 DoH" });
    assert.ok(await enabled.isChecked());
    await card.locator(".select__trigger").getByText("并发查询").waitFor();
    await toggle("启用 DoH");
    await confirm.tap();
    await card.getByText("已停用").waitFor();
    await page.reload();
    await card.getByText("已停用").waitFor();
    assert.equal(await enabled.isChecked(), false);
    assert.deepEqual(writes, [{ action: "disable", revision, config: { ...config, enabled: false, strategy: "parallel" } }]);
  });
}

test("停用弹窗使用打开时的版本, 另一端更改后重新核对并停用", async t => {
  const { open, current, writes } = router(t, "running");
  const { card, dialog, toggle, button } = await open();
  const revision = current.revision;
  await toggle("启用 DoH");
  await dialog.waitFor();
  current.revision = "b".repeat(32);
  current.config = { ...current.config, fallback: false };
  await button("确认停用").tap();
  await card.getByRole("alert").filter({ hasText: "核对最新配置" }).waitFor();
  assert.equal(writes[0].revision, revision);
  assert.equal(current.config.enabled, true);
  assert.equal(await card.getByRole("switch", { name: "故障回退" }).isChecked(), false);
  await toggle("启用 DoH");
  await button("确认停用").tap();
  await card.getByText("已停用").waitFor();
  assert.equal(writes[1].revision, "b".repeat(32));
  assert.equal(current.config.fallback, false);
});

test("停用时进度读取短暂中断, 收到任务失败结果后可在弹窗重试", async t => {
  const { open, writes } = router(t, "running");
  const { page, card, dialog, toggle } = await open(390, 844);
  await toggle("启用 DoH");
  let polls = 0;
  await page.route("**/api/session/doh/setup", route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 202, json: { state: "running", reason: "" } });
    }
    if (++polls === 1) return route.fulfill({ status: 503 });
    return route.fulfill({ json: { state: "failed", reason: "config" } });
  }, { times: 3 });
  const confirm = dialog.getByRole("button", { name: "确认停用" });
  await confirm.tap();
  await dialog.getByText(/应用 DNS 配置失败/).waitFor();
  assert.ok(await confirm.isEnabled());
  await confirm.tap();
  await card.getByText("已停用").waitFor();
  assert.equal(writes.length, 2);
  assert.deepEqual(writes[1], writes[0]);
});

test("全部预设已添加时可以填写自定义服务商, 删除预设并保存后仅列出可重新添加的预设", async t => {
  const { open, writes } = router(t);
  const { button, dialog, card } = await open(390, 844);
  await button("添加服务商").tap();
  await dialog.getByText(/已添加全部预设/).waitFor();
  await dialog.getByLabel("名称", { exact: true }).fill("自定义");
  await dialog.getByLabel("DoH 地址").fill("https://example.com/dns-query");
  await dialog.getByLabel("引导 DNS (Bootstrap)").fill("1.1.1.1");
  await button("确定").tap();
  assert.ok(await button("添加服务商").isDisabled());
  await button("删除 Quad9").tap();
  await button("确认删除").tap();
  await button("安装并启用").tap();
  await card.getByText("运行正常").waitFor();
  assert.deepEqual(writes[0].config.providers, [
    ...presets.filter(p => p.name !== "Quad9"),
    { name: "自定义", url: "https://example.com/dns-query", bootstrap: ["1.1.1.1"] },
  ]);
  const reopened = await open();
  assert.deepEqual(await reopened.card.locator(".doh-provider bdi").allTextContents(), writes[0].config.providers.map(p => p.name));
  await reopened.button("添加服务商").tap();
  await reopened.dialog.getByRole("button", { name: /服务商/ }).tap();
  await reopened.page.getByRole("option", { name: "Quad9" }).waitFor();
  assert.equal(await reopened.page.getByRole("option").count(), 2);
});

test("窄屏添加预设, 测试和修改自定义服务商, 调整顺序和切换严格加密后一起保存", async t => {
  const { open, writes, current } = router(t, "running");
  current.config.providers = presets.slice(0, 2);
  const { page, card, button, dialog, strategy, toggle } = await open(320, 568);
  await button("添加服务商").tap();
  await dialog.getByRole("button", { name: /服务商/ }).tap();
  await page.getByRole("option", { name: "Quad9" }).tap();
  assert.equal(await dialog.getByLabel("DoH 地址").inputValue(), "https://dns.quad9.net/dns-query");
  await dialog.getByText(/过滤已知恶意域名/).waitFor();
  await button("测试连接").tap();
  await dialog.getByText(/连接成功/).waitFor();
  await button("确定").tap();
  await button("编辑 Quad9").tap();
  await dialog.getByLabel("名称", { exact: true }).fill("备用");
  await dialog.getByLabel("DoH 地址").fill("https://example.com/dns-query");
  await dialog.getByLabel("引导 DNS (Bootstrap)").fill("1.0.0.1, 1.1.1.1");
  await button("确定").tap();
  await button("删除 腾讯 DNSPod").tap();
  await button("确认删除").tap();
  await strategy("故障转移");
  await button("上移 备用").tap();
  await toggle("故障回退");
  await card.getByText(/严格加密/).waitFor();
  await card.getByLabel("测试域名").fill("www.example.com");
  await button("测试解析").tap();
  await card.getByText("192.0.2.1").waitFor();
  assert.equal(writes.length, 0);
  await button("保存并应用").tap();
  await button("保存并应用").waitFor({ state: "hidden" });
  assert.deepEqual(current.config, { enabled: true, fallback: false, strategy: "ordered", providers: [
    { name: "备用", url: "https://example.com/dns-query", bootstrap: ["1.0.0.1", "1.1.1.1"] }, presets[0],
  ] });
});

test("预置和自定义服务商单独选择出口, 连接测试、批量查询和保存使用同一出口", async t => {
  const { open, current, probes, proxy } = router(t, "running");
  current.config.providers = [presets[3]];
  const { page, button, card, dialog } = await open(320, 568);
  const select = dialog.getByRole("button", { name: /请求出口/ });
  const via = async (name: string) => {
    await select.tap();
    await page.getByRole("option", { name, exact: true }).tap();
  };
  await button("编辑 Cloudflare").tap();
  await via("分组 · 工作");
  await dialog.getByText(/通过所选代理/).waitFor();
  assert.equal(await dialog.getByLabel("引导 DNS (Bootstrap)").count(), 0);
  await button("测试连接").tap();
  await dialog.getByText(/连接成功/).waitFor();
  assert.deepEqual(probes[0].providers, [{ ...presets[3], target: proxy.groups[0].id }]);
  await via("直连");
  assert.equal(await dialog.getByLabel("引导 DNS (Bootstrap)").inputValue(), presets[3].bootstrap.join(", "));
  assert.equal(await dialog.getByText(/连接成功/).count(), 0);
  assert.ok(await button("确定").isDisabled());
  await via("分组 · 工作");
  await button("确定").tap();
  await card.getByText(/全部服务商通过代理/).waitFor();
  await button("添加服务商").tap();
  await via("分组 · 已失效");
  await dialog.getByText(/分组为空/).waitFor();
  await via("订阅 · 订阅 A");
  await dialog.getByRole("button", { name: /服务商/ }).tap();
  await page.getByRole("option", { name: "Quad9" }).tap();
  await select.getByText("订阅 · 订阅 A").waitFor();
  await dialog.getByRole("button", { name: /服务商/ }).tap();
  await page.getByRole("option", { name: "自定义" }).tap();
  await dialog.getByLabel("名称", { exact: true }).fill("自定义");
  await dialog.getByLabel("DoH 地址").fill("https://resolver.example/dns-query");
  await button("确定").tap();
  await card.getByLabel("测试域名").fill("example.org");
  await button("测试解析").tap();
  await card.getByText("192.0.2.1").waitFor();
  await button("保存并应用").tap();
  await button("保存并应用").waitFor({ state: "hidden" });
  assert.deepEqual(current.config.providers.map(p => p.target), [proxy.groups[0].id, proxy.subscriptions[0].id]);
  assert.deepEqual(current.config.providers[1].bootstrap, []);
  assert.deepEqual(probes[1], { providers: current.config.providers, domain: "example.org" });
  assert.equal(current.config.fallback, true);
  proxy.subscriptions[0].name = "a".repeat(40);
  for (const [width, height] of [[320, 568], [1280, 800]]) {
    const reopened = await open(width, height);
    await reopened.card.getByText("分组 · 工作").waitFor();
    await reopened.card.getByText("订阅 · " + proxy.subscriptions[0].name).waitFor();
    assert.ok(await reopened.card.locator(".doh-provider").evaluateAll(rows => rows.every(el => el.scrollWidth <= el.clientWidth + 1)));
    await reopened.button("编辑 自定义").tap();
    assert.ok(await reopened.dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await reopened.dialog.getByText("取消", { exact: true }).tap();
  }
});

test("代理停用、缺失和读取失败时保留原代理出口, 仍可改用直连并测试", async t => {
  const { open, current, probes, proxy } = router(t, "running");
  current.config.providers = [{ ...presets[3], target: proxy.subscriptions[0].id }];
  proxy.service.running = false;
  const stopped = await open();
  await stopped.card.getByText(/订阅 · 订阅 A · Mihomo 未运行/).waitFor();
  await stopped.button("编辑 Cloudflare").tap();
  await stopped.dialog.getByRole("link", { name: "查看代理概览" }).waitFor();
  assert.ok(await stopped.button("测试连接").isDisabled());
  await stopped.dialog.getByRole("button", { name: /请求出口/ }).tap();
  await stopped.page.getByRole("option", { name: "直连" }).tap();
  await stopped.button("确定").tap();
  await stopped.card.locator(".doh-route").getByText("直连").waitFor();
  proxy.service.installed = false;
  const missing = await open();
  await missing.card.getByText(/Mihomo 未安装/).waitFor();
  current.config.providers = [presets[3]];
  const { page, dialog, button } = await open();
  await page.route("**/api/session/proxy", route => route.fulfill({ status: 503 }), { times: 1 });
  await button("编辑 Cloudflare").tap();
  await dialog.getByText(/读取代理出口失败/).waitFor();
  await button("测试连接").tap();
  await dialog.getByText(/连接成功/).waitFor();
  assert.deepEqual(probes[0].providers, [presets[3]]);
  await button("重试").tap();
  await dialog.getByText(/Mihomo 未安装/).waitFor();
  proxy.service.installed = proxy.service.running = true;
  proxy.subscriptions = [];
  proxy.groups = [];
  const empty = await open();
  await empty.button("添加服务商").tap();
  await empty.dialog.getByRole("link", { name: "添加订阅" }).waitFor();
});

test("多端同时编辑, 过期配置被拒绝, 另一端核对最新策略后重新确认", async t => {
  const { open, current, writes } = router(t, "running");
  const desktop = await open();
  const mobile = await open(390, 844);
  await mobile.toggle("故障回退");
  await desktop.strategy("并发查询");
  await desktop.button("保存并应用").tap();
  await desktop.button("保存并应用").waitFor({ state: "hidden" });
  await mobile.button("保存并应用").tap();
  await mobile.card.getByText(/核对最新配置/).waitFor();
  assert.equal(current.config.fallback, true);
  assert.equal(writes[0].revision, writes[1].revision);
  await mobile.toggle("故障回退");
  await mobile.button("保存并应用").tap();
  await mobile.button("保存并应用").waitFor({ state: "hidden" });
  assert.equal(current.config.fallback, false);
  assert.equal(current.config.strategy, "parallel");
  assert.notEqual(writes[2].revision, writes[1].revision);
});

test("缺少组件仍可停用, 已安装可修复, UCI 待处理时域名规则保持独立可用", async t => {
  const { open, current, writes } = router(t);
  current.config.enabled = true;
  const missing = await open();
  await missing.toggle("启用 DoH");
  await missing.button("确认停用").tap();
  await missing.card.getByText("已停用").waitFor();
  assert.equal(writes[0].action, "disable");
  current.config.enabled = true;
  current.state = "mismatch";
  const repair = await open();
  await repair.button("修复配置").tap();
  await repair.card.getByText("运行正常").waitFor();
  assert.equal(writes[1].action, "repair");
  current.state = "pending";
  const pending = await open();
  await pending.card.getByText(/待应用的 DHCP/).waitFor();
  await pending.button("添加规则").tap();
  await pending.dialog.getByPlaceholder("nas.lan").waitFor();
});

test("返回前台自动同步故障和恢复状态, 仅查看页面时保留配置", async t => {
  const { open, current, writes } = router(t, "running");
  const { page, card } = await open();
  const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  current.state = "fallback";
  await refresh();
  await card.getByText(/正在使用原系统 DNS/).waitFor();
  current.state = "running";
  await refresh();
  await card.getByText("运行正常").waitFor();
  assert.equal(writes.length, 0);
});

test("重开页面接续后台任务, DoH 状态读取失败时仍可打开域名规则", async t => {
  const page = await browser.newPage({ reducedMotion: "reduce", locale: "zh-CN" });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  const card = page.locator(".doh-card");
  let state = "running";
  let requests = 0;
  await page.route("**/api/session/doh/setup", route => {
    assert.equal(route.request().method(), "GET");
    requests++;
    return route.fulfill({ json: { state, reason: "" } });
  });
  await page.route("**/api/session/doh", route => route.fulfill({ status: 503 }), { times: 1 });
  await page.evaluate(() => { location.hash = "hosts"; });
  await card.getByText(/正在设置加密 DNS/).waitFor();
  state = "success";
  await card.getByText(/服务繁忙/).waitFor();
  assert.ok(requests >= 2);
  await page.getByText("添加规则", { exact: true }).click();
  await page.getByRole("dialog").getByText("取消").click();
  await card.getByText("重新检查").click();
  await card.getByText("安装并启用").waitFor();
});

test("回退时展示健康检查和统计, 长列表和编辑弹窗在手机横竖屏与桌面保持可操作", async t => {
  const { open, current } = router(t, "fallback");
  current.config.strategy = "ordered";
  current.config.providers = [...presets, { name: "a".repeat(40), url: "https://" + "a".repeat(63) + ".example.com", bootstrap: ["9.9.9.9"] }];
  current.health = { checkedAt: 1797958560, changedAt: 1797958528,
    results: current.config.providers.map((_, i) => ({ latencyMs: i ? 0 : 198, reason: i ? "timeout" : "", queries: 250, errors: 25 })) };
  for (const [width, height] of [[320, 568], [740, 320], [1280, 800]]) {
    const { page, card, button, dialog } = await open(width, height);
    await card.getByText("已回退").waitFor();
    await card.getByText(/可复用已有的 HTTPS 连接/).waitFor();
    await button("测试延迟").tap();
    const first = card.locator(".doh-result").first();
    await first.getByText("手动测试 12 ms").waitFor();
    await first.getByText("自动检测 198 ms").waitFor();
    await card.getByText(/占比 12.5%/).first().waitFor();
    assert.ok(await button("添加服务商").isDisabled());
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".doh-card, .doh-provider, .switch__content")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)));
    assert.ok(await card.locator(".switch__content").evaluateAll(rows => rows.every(row => {
      const label = row.querySelector(".label")!.getBoundingClientRect();
      const control = row.querySelector(".switch__control")!.getBoundingClientRect();
      return Math.abs(label.y + label.height / 2 - control.y - control.height / 2) <= 1;
    })));
    await button("编辑 " + "a".repeat(40)).tap();
    assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
  }
});
