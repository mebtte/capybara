import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { presets } from "../../src/api/dohProviders.ts";
import type { DohTest } from "../../src/api/doh.ts";
import type { NodeDNS } from "../../src/api/proxy.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

function router(t: TestContext) {
  const state = proxyState();
  const writes: (NodeDNS & { action: "node-dns" })[] = [];
  const probes: DohTest[] = [];

  async function open(width = 1280) {
    const page = await browser.newPage({
      viewport: { width, height: width === 320 ? 568 : 800 }, isMobile: width < 980, hasTouch: true,
      locale: "zh-CN", reducedMotion: "reduce",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(6000);
    await openRouter(page);
    await page.route("**/api/session/proxy", route => {
      if (route.request().method() === "POST") {
        const cmd = route.request().postDataJSON();
        writes.push(cmd);
        if (cmd.revision !== state.nodeDNS!.revision) return route.fulfill({ status: 412 });
        const { enabled, fallback, providers, strategy } = cmd;
        state.nodeDNS = { enabled, fallback, providers, strategy, revision: writes.length.toString(16).padStart(32, "0") };
      }
      return route.fulfill({ json: state });
    });
    await page.route("**/api/session/doh/test", route => {
      const request: DohTest = route.request().postDataJSON();
      probes.push(request);
      return route.fulfill({ json: { results: request.providers.map(() => ({ latencyMs: 8, reason: "" })) } });
    });
    await page.evaluate(() => { location.hash = "proxy"; });
    const card = page.locator('[aria-label="节点与订阅 DNS"]');
    const dialog = page.locator(".modal__dialog");
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    const toggle = (name: string) => card.getByText(name, { exact: true }).tap();
    const refresh = () => page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    async function strategy(name: string) {
      await card.getByRole("button", { name: /选择策略/ }).tap();
      await page.getByRole("option", { name, exact: true }).tap();
    }
    async function layout() {
      assert.ok(await card.evaluate(root => [root, ...root.querySelectorAll(".doh-provider, .doh-settings, .switch__content")]
        .every(el => el.scrollWidth <= el.clientWidth + 1)));
      assert.ok(await card.locator(".switch__content").evaluateAll(rows => rows.every(row => {
        const a = row.querySelector(".label")!.getBoundingClientRect();
        const b = row.querySelector(".switch__control")!.getBoundingClientRect();
        return Math.abs(a.y + a.height / 2 - b.y - b.height / 2) < 1;
      })));
    }
    await card.waitFor();
    return { page, card, dialog, button, toggle, strategy, refresh, layout };
  }
  return { state, writes, probes, open };
}

for (const width of [320, 1280]) {
  test(width + "px 节点与订阅独立直连 DoH, 预设、自定义、连通测试和故障回退按确认结果保存", async t => {
    const { open, state, writes, probes } = router(t);
    const revision = state.nodeDNS!.revision;
    state.service.running = state.service.enabled = false;
    const { card, page, button, toggle, dialog, layout, strategy } = await open(width);
    await card.getByText(/跟随系统 DNS/).waitFor();
    await toggle("启用独立 DoH");
    await card.getByText(/当前代理服务未运行/).waitFor();
    assert.equal(await card.getByRole("switch", { name: "回退到 WAN DNS" }).isChecked(), false);
    assert.deepEqual(await card.locator(".doh-provider bdi").allTextContents(), ["阿里 DNS", "腾讯 DNSPod"]);
    await layout();
    await button("上移 腾讯 DNSPod").tap();
    await button("添加服务商").tap();
    assert.equal(await dialog.getByText("请求出口").count(), 0);
    await dialog.getByRole("button", { name: /服务商/ }).tap();
    await page.getByRole("option", { name: "Quad9" }).tap();
    await button("测试连接").tap();
    await dialog.getByText(/连接成功/).waitFor();
    assert.deepEqual(probes[0].providers, [presets[5]]);
    await button("确定").tap();
    await button("编辑 Quad9").tap();
    const custom = { name: "备用", url: "https://resolver.example/dns-query", bootstrap: ["1.1.1.1"] };
    await dialog.getByLabel("名称", { exact: true }).fill(custom.name);
    await dialog.getByLabel("DoH 地址").fill(custom.url);
    await dialog.getByLabel("引导 DNS (Bootstrap)").fill(custom.bootstrap[0]);
    await button("确定").tap();
    await button("测试延迟").tap();
    await card.getByText("手动测试 8 ms").first().waitFor();
    const providers = [presets[1], presets[0], custom];
    assert.deepEqual(probes[1].providers, providers);
    await toggle("回退到 WAN DNS");
    await card.getByText(/节点和订阅域名可能以明文传输/).waitFor();
    await strategy("自动选择");
    await card.getByText(/上次成功的服务商/).waitFor();
    await strategy("并发查询");
    await card.getByText(/同时向所有服务商/).waitFor();
    await strategy("故障转移");
    await layout();
    assert.equal(writes.length, 0);
    await button("保存配置").tap();
    await button("保存配置").waitFor({ state: "hidden" });
    assert.deepEqual(writes, [{ action: "node-dns", revision, enabled: true, fallback: true, strategy: "ordered", providers }]);
    assert.equal(state.service.enabled, false);
    await toggle("启用独立 DoH");
    await button("保存配置").tap();
    await button("保存配置").waitFor({ state: "hidden" });
    assert.equal(writes[1].enabled, false);
    assert.deepEqual(writes[1].providers, providers);
  });
}

test("节点与订阅 DNS 独立版本拒绝过期保存, 重新确认后保留其它代理变更和最新结果", async t => {
  const { open, state, writes } = router(t);
  state.nodeDNS!.enabled = true;
  const first = await open();
  const second = await open(390);
  await second.toggle("回退到 WAN DNS");
  await first.strategy("自动选择");
  await first.button("保存并应用").tap();
  await first.button("保存并应用").waitFor({ state: "hidden" });
  await second.button("保存并应用").tap();
  await second.page.getByText(/核对最新状态/).waitFor();
  await second.card.getByText(/上次成功的服务商/).waitFor();
  assert.equal(writes[0].revision, writes[1].revision);
  for (const [kind, text] of [["doh", "最近一次解析使用 DoH"], ["failed", "最近一次解析失败"],
    ["wan", "最近一次解析已回退到 WAN DNS"]] as const) {
    state.nodeDNS!.lastResult = kind;
    await second.refresh();
    await second.card.getByText(text).waitFor();
  }
  state.service.revision = "c".repeat(32);
  await second.toggle("回退到 WAN DNS");
  await second.button("保存并应用").tap();
  await second.button("保存并应用").waitFor({ state: "hidden" });
  assert.notEqual(writes[2].revision, writes[1].revision);
  assert.equal(Object.hasOwn(writes[2], "lastResult"), false);
  assert.equal(state.nodeDNS!.fallback, true);
  assert.equal(state.nodeDNS!.strategy, "auto");
});

test("未安装时可先配置, 服务商弹窗保留打开时的原值, 轮询发现冲突后核对最新列表", async t => {
  const { open, state, writes } = router(t);
  state.service.installed = state.service.enabled = state.service.running = false;
  const { card, button, toggle, dialog, refresh } = await open(390);
  await toggle("启用独立 DoH");
  await card.getByText(/当前代理服务未安装/).waitFor();
  await button("保存配置").tap();
  await button("保存配置").waitFor({ state: "hidden" });
  await button("编辑 阿里 DNS").tap();
  state.nodeDNS!.providers = [presets[2]];
  state.nodeDNS!.revision = "e".repeat(32);
  await refresh();
  await dialog.getByLabel("名称", { exact: true }).fill("原服务商");
  await button("确定").tap();
  await card.getByText(/核对最新配置/).waitFor();
  await button("查看最新配置").tap();
  await card.getByText("360 安全 DNS").waitFor();
  assert.equal(writes.length, 1);
  assert.equal(state.service.installed, false);
});
