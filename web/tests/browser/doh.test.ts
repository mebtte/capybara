import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DohCommand, DohState } from "../../src/api/doh.ts";
import { presets } from "../../src/api/dohProviders.ts";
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
  const task = { state: "idle", reason: "", failInstall: false };
  async function open(width = 1280, height = 800) {
    const page = await browser.newPage({
      viewport: { width, height }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(6000);
    await openRouter(page);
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
        task.reason = "install";
      } else {
        current.revision = writes.length.toString(16).padStart(32, "0");
        current.config = command.config;
        current.state = command.config.enabled ? "running" : "disabled";
        delete current.health;
        task.state = "success";
      }
      return route.fulfill({ status: 202, json: { state: "running", reason: "" } });
    });
    await page.route("**/api/session/doh/test", route => {
      const req = route.request().postDataJSON();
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
  return { open, current, writes, task };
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
  await reopened.dialog.locator(".select__trigger").tap();
  await reopened.page.getByRole("option", { name: "Quad9" }).waitFor();
  assert.equal(await reopened.page.getByRole("option").count(), 2);
});

test("窄屏添加预设, 测试和修改自定义服务商, 调整顺序和切换严格加密后一起保存", async t => {
  const { open, writes, current } = router(t, "running");
  current.config.providers = presets.slice(0, 2);
  const { page, card, button, dialog, strategy, toggle } = await open(320, 568);
  await button("添加服务商").tap();
  await dialog.locator(".select__trigger").tap();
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

test("缺少组件仍可停用, 已安装可修复, UCI 待处理时域名映射保持独立可用", async t => {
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
  await pending.button("添加 host").tap();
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

test("重开页面接续后台任务, DoH 状态读取失败时仍可打开域名映射", async t => {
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
  await page.getByText("添加 host", { exact: true }).click();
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
