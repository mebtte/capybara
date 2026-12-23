import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { DnsRule } from "../../src/api/dnsConfig.ts";
import { dnsState, mapped } from "../dnsFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const nas = mapped("nas.lan", "192.168.1.10");
const printer = mapped("printer.lan", "192.168.1.20");

function hostRouter(t: TestContext, rules: DnsRule[]) {
  // 多个页面共享路由器上的同一份列表, 每个页面单独持有读取时的版本.
  const state = dnsState(rules);
  const writes: {action: "rules"; revision: string; rules: DnsRule[]}[] = [];
  async function open(width = 1280) {
    const page = await browser.newPage({
      viewport: { width, height: 640 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
    });
    t.after(() => page.close());
    page.setDefaultTimeout(5000);
    await openRouter(page);
    await page.route("**/api/session/dns-rules", route => {
      const req = route.request();
      if (req.method() === "POST") {
        const body = req.postDataJSON();
        writes.push(body);
        if (body.revision !== state.revision) return route.fulfill({ status: 412 });
        state.rules = body.rules;
        state.revision = writes.length.toString(16).padStart(32, "0");
      }
      return route.fulfill({ json: state });
    });
    await page.evaluate(() => { location.hash = "hosts"; });
    const button = (name: string) => page.getByRole("button", { name, exact: true });
    await button("添加规则").waitFor();
    const dialog = page.getByRole("dialog");
    const name = dialog.getByPlaceholder("nas.lan");
    const ip = dialog.getByPlaceholder("192.168.1.10");
    async function add(host: DnsRule) {
      await button("添加规则").tap();
      await name.fill(host.name);
      await ip.fill(host.ipv4);
      await button("保存并应用").tap();
    }
    return { page, dialog, button, name, ip, add };
  }
  return { open, state, writes };
}

test("电脑和手机先后添加规则, 手机重新加载后保留输入并由用户确认合并", async t => {
  const { open, state, writes } = hostRouter(t, []);
  const desktop = await open();
  const phone = await open(320);
  await desktop.add(nas);
  await desktop.dialog.waitFor({ state: "hidden" });
  const revision = state.revision;
  await phone.add(printer);
  const reload = phone.button("重新加载");
  await reload.waitFor();
  assert.equal(await phone.name.inputValue(), printer.name);
  assert.equal(await phone.ip.inputValue(), printer.ipv4);
  assert.ok(await phone.dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
  assert.deepEqual(state.rules, [nas]);
  await reload.tap();
  await reload.waitFor({ state: "hidden" });
  assert.equal(await phone.name.inputValue(), printer.name);
  assert.equal(await phone.ip.inputValue(), printer.ipv4);
  assert.equal(writes.length, 2);
  await phone.button("保存并应用").tap();
  await phone.dialog.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [
    { action: "rules", revision: "a".repeat(32), rules: [nas] },
    { action: "rules", revision: "a".repeat(32), rules: [printer] },
    { action: "rules", revision, rules: [nas, printer] },
  ]);
  assert.deepEqual(await phone.page.locator(".host-row strong").allTextContents(), [nas.name, printer.name]);
});

test("编辑期间双栈记录换序, 重载后仍修改原记录并保留 IPv6 地址", async t => {
  const ipv6 = { ...nas, ipv6: "2001:db8::1" };
  const { open, state, writes } = hostRouter(t, [ipv6, printer]);
  const { button, ip, dialog } = await open();
  await button("编辑 nas.lan 精确匹配").click();
  await ip.fill(printer.ipv4);
  state.rules = [printer, ipv6];
  state.revision = "b".repeat(32);
  await button("保存并应用").click();
  await button("重新加载").click();
  await button("保存并应用").click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(writes.length, 2);
  assert.deepEqual(state.rules, [printer, { ...ipv6, ipv4: printer.ipv4 }]);
});

test("重新加载失败时保留草稿, 重试后按最新列表检查同名记录", async t => {
  const { open, state, writes } = hostRouter(t, []);
  const { page, button, name, ip, add } = await open();
  state.rules = [{ ...printer, ipv4: nas.ipv4 }];
  state.revision = "b".repeat(32);
  await add(printer);
  const reload = button("重新加载");
  await reload.waitFor();
  await page.route("**/api/session/dns-rules", route => route.fulfill({ status: 503 }), { times: 1 });
  await reload.click();
  await page.getByText(/域名规则暂时不可用/).waitFor();
  assert.equal(await name.inputValue(), printer.name);
  assert.equal(await ip.inputValue(), printer.ipv4);
  assert.equal(await button("保存并应用").count(), 0);
  await reload.click();
  await page.getByText(/该域名已有相同匹配方式/).waitFor();
  assert.ok(await button("保存并应用").isDisabled());
  assert.equal(writes.length, 1);
});

test("删除期间原记录已被移除, 重新加载后保护同一行的新记录", async t => {
  const { open, state, writes } = hostRouter(t, [nas]);
  const { page, button, dialog } = await open();
  await button("删除 nas.lan 精确匹配").click();
  state.rules = [printer];
  state.revision = "b".repeat(32);
  await button("确认删除").click();
  await button("重新加载").click();
  await button("重新加载").waitFor({ state: "hidden" });
  const confirm = button("确认删除");
  assert.ok(!await confirm.isVisible() || await confirm.isDisabled());
  await dialog.getByRole("button", { name: /取消|关闭/ }).click();
  await dialog.waitFor({ state: "hidden" });
  assert.equal(writes.length, 1);
  assert.deepEqual(await page.locator(".host-row strong").allTextContents(), [printer.name]);
});
