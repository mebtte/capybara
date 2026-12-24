import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { SyncCommand, SyncStatus, WebDAVCommand } from "../../src/api/webdav.ts";
import { dnsState, feed, mapped } from "../dnsFixture.ts";
import { proxyState } from "../proxyFixture.ts";
import { openRouter, syncStatus } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });
const revision = "a".repeat(32);
const changed = "b".repeat(32);
const id = "c".repeat(32);
const empty = { revision, address: "", username: "", hasPassword: false };
const idle = syncStatus("00:03", true);

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: width === 320 ? 568 : 844 }, isMobile: width < 980, hasTouch: true,
    locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(7000);
  await openRouter(page);
  await page.route("**/api/session/webdav", route => route.fulfill({ json: { ...empty, address: "https://nas.lan/" } }));
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const panel = page.getByRole("region", { name: "WebDAV 同步" });
  const visit = (key: string) => page.evaluate(k => { location.hash = k; }, key);
  async function layout() {
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
    assert.ok(await page.locator(".system-settings,.sync-row,.proxy-card,.host-list,.modal__dialog,.modal__body")
      .evaluateAll(items => items.every(el => el.scrollWidth <= el.clientWidth + 1)));
  }
  return { page, dialog, panel, button, visit, layout };
}

test("另一端切换 WebDAV 目录后刷新所有任务, 保留清除弹窗的原始确认目标", async t => {
  const { page, dialog, visit, button } = await open(t, 1280);
  let current = { ...empty, address: "https://before.lan/" };
  const writes: unknown[] = [];
  await page.route("**/api/session/webdav", route => {
    if (route.request().method() === "POST") writes.push(route.request().postDataJSON());
    return route.fulfill({ json: current });
  });
  await page.route("**/api/session/hosts/sync", route => route.fulfill({ json: {
    ...idle, connectionRevision: current.revision, lastAt: current.revision === revision ? 1800000000 : 0,
  } }));
  await visit("sync");
  const row = page.locator("#sync-hosts");
  await row.getByText(/2027-/).waitFor();
  await button("清除 WebDAV 配置").tap();
  await dialog.getByText(current.address).waitFor();
  current = { ...empty, address: "https://after.lan/", revision: changed };
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await dialog.getByText(/WebDAV 配置已变化/).waitFor();
  await dialog.getByText("https://before.lan/").waitFor();
  assert.equal(await dialog.getByRole("button", { name: "确认清除" }).count(), 0);
  await dialog.getByRole("button", { name: "重新加载" }).tap();
  await page.getByText(current.address).waitFor();
  await row.getByText("每天 00:03").waitFor();
  assert.equal(await row.getByText(/2027-/).count(), 0);
  assert.deepEqual(writes, []);
});

for (const width of [320, 1280]) {
  test(width + "px 测试 WebDAV 配置草稿, 修改后重新测试, 保存、沿用密码和确认清除", async t => {
    const { page, dialog, button, panel, visit, layout } = await open(t, width);
    const address = "https://nas.lan/" + "x".repeat(75) + "/";
    const writes: WebDAVCommand[] = [];
    let settings = empty;
    await page.route("**/api/session/proxy/rules-sync", route =>
      route.fulfill({ json: syncStatus("00:00", !!settings.address) }));
    await page.route("**/api/session/webdav", route => {
      if (route.request().method() === "POST") {
        const cmd = route.request().postDataJSON();
        writes.push(cmd);
        if (cmd.password === "wrong") return route.fulfill({ status: 422, json: { error: "WebDAV 认证失败" } });
        if (cmd.action === "save") settings = { revision: changed, address, username: cmd.username, hasPassword: true };
        if (cmd.action === "clear") settings = empty;
      }
      return route.fulfill({ json: settings });
    });
    await visit("proxy-rules");
    await panel.getByRole("link", { name: "配置 WebDAV" }).tap();
    await page.getByRole("heading", { name: "同步与备份", level: 1 }).waitFor();
    assert.equal(new URL(page.url()).hash, "#sync?task=webdav");
    await page.locator("#sync-webdav[data-active=true]").waitFor();
    const clear = button("清除 WebDAV 配置");
    const run = page.getByRole("region", { name: "代理分流规则" }).getByRole("button", { name: "立即同步" });
    await button("配置 WebDAV").waitFor();
    await run.waitFor();
    assert.ok(await run.isDisabled());
    assert.ok(await clear.isHidden());
    await button("配置 WebDAV").tap();
    const url = dialog.getByLabel("WebDAV 地址");
    const password = dialog.locator('input[type="password"]');
    const footer = dialog.locator(".modal__footer");
    const probe = footer.getByRole("button", { name: "测试连接" });
    const cancel = footer.getByRole("button", { name: "取消" });
    assert.ok(await probe.isDisabled());
    assert.ok(await footer.evaluate(el => {
      const [test, cancel, save] = Array.from(el.querySelectorAll("button"), b => b.getBoundingClientRect());
      const center = (r: DOMRect) => r.y + r.height / 2;
      return Math.abs(test.left - el.getBoundingClientRect().left) < 1 && test.right < cancel.left && cancel.right < save.left
        && Math.abs(center(test) - center(cancel)) < 1 && Math.abs(center(test) - center(save)) < 1;
    }));
    await url.fill("https://name:secret@nas.lan/");
    assert.ok(await probe.isDisabled());
    await url.fill(address);
    await dialog.getByLabel("用户名").fill("alice");
    await password.fill("wrong");
    await probe.tap();
    await dialog.getByText("WebDAV 认证失败").waitFor();
    assert.equal(await password.inputValue(), "wrong");
    await password.fill("first");
    await probe.tap();
    await dialog.getByText(/连接成功/).waitFor();
    assert.equal(settings.address, "");
    await password.fill("second");
    assert.ok(!await dialog.getByText(/连接成功/).isVisible());
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText(address, { exact: true }).waitFor();
    // 连接修改后自动重读各任务的状态, 无需重载页面即可操作.
    await run.and(page.locator(":enabled")).waitFor();
    await layout();
    assert.ok(await page.locator(".system-row").filter({ has: clear }).evaluate(row => {
      const [left, right] = Array.from(row.querySelectorAll("button"), b => b.getBoundingClientRect());
      return row.scrollWidth <= row.clientWidth + 1 && left.right < right.left
        && Math.abs(left.y + left.height / 2 - right.y - right.height / 2) < 1;
    }));
    await button("编辑 WebDAV").tap();
    assert.equal(await password.inputValue(), "");
    assert.equal(await dialog.getByRole("button", { name: /清除/ }).count(), 0);
    assert.equal(await password.getAttribute("placeholder"), "留空保留原密码");
    await url.fill("https://other.lan/");
    await dialog.getByText(/先关闭代理订阅与分组的自动同步/).waitFor();
    await dialog.getByText(/将与新目录首次合并/).waitFor();
    assert.notEqual(await password.getAttribute("placeholder"), "留空保留原密码");
    await url.fill(address);
    await dialog.getByText(/将与新目录首次合并/).waitFor({ state: "hidden" });
    await probe.tap();
    await dialog.getByText(/连接成功/).waitFor();
    await cancel.tap();
    await clear.tap();
    await dialog.getByText(/请先关闭/).waitFor();
    await dialog.getByText(address, { exact: true }).waitFor();
    assert.ok(await probe.isHidden());
    await layout();
    await cancel.tap();
    await dialog.waitFor({ state: "hidden" });
    assert.ok(!writes.some(w => w.action === "clear"));
    await clear.tap();
    await button("确认清除").tap();
    await button("配置 WebDAV").waitFor();
    await run.and(page.locator(":disabled")).waitFor();
    assert.ok(await clear.isHidden());
    assert.deepEqual(writes.map(w => [w.action, w.revision, w.address, w.password]), [
      ["test", revision, address, "wrong"], ["test", revision, address, "first"],
      ["save", revision, address, "second"], ["test", changed, address, ""], ["clear", changed, "", ""],
    ]);
  });

  for (const hosts of [true, false]) {
    const feature = hosts ? "域名规则" : "分流规则";
    test(width + "px " + feature + "开启同步、核对冲突和刷新远端内容", async t => {
      const { page, panel, button, dialog, visit, layout } = await open(t, width);
      const name = "a".repeat(63) + ".example.org";
      const remote = hosts ? { dnsRule: mapped(name, "", "2001:db8::1") } : { mode: "proxy" as const, value: name, remark: "工作" };
      const proxy = proxyState();
      const list = dnsState();
      let state = syncStatus(hosts ? "00:03" : "00:00", true);
      const writes: SyncCommand[] = [];
      await page.route(hosts ? "**/api/session/dns-rules" : "**/api/session/proxy", route =>
        route.fulfill({ json: hosts ? list : proxy }));
      await page.route(hosts ? "**/api/session/hosts/sync" : "**/api/session/proxy/rules-sync", route => {
        if (route.request().method() === "POST") {
          const cmd = route.request().postDataJSON() as SyncCommand;
          writes.push(cmd);
          if (cmd.action === "enable") {
            state = { ...state, revision: changed, enabled: true, nextAt: 1800000000, conflicts: [{ id, remote,
              base: hosts ? { dnsRule: mapped(name, "", "2001:db8::2") } : { value: name, mode: "direct" } }] };
          } else if (cmd.action === "resolve") {
            state = { ...state, conflicts: undefined, revision: id, running: true };
          } else if (cmd.action === "disable") state = { ...state, revision, enabled: false, nextAt: 0 };
        } else if (state.running) {
          state = { ...state, running: false, lastAt: Date.parse("2027-01-15T14:33:00+08:00") / 1000 };
          if (hosts) {
            list.rules = [mapped(name, "", "2001:db8::1")];
            list.revision = changed;
          } else {
            proxy.rules.proxy.push(name);
            proxy.rules.revision = changed;
          }
        }
        return route.fulfill({ json: state });
      });
      await visit(hosts ? "hosts" : "proxy-rules");
      const more = panel.getByRole("link", { name: "更多配置" });
      await more.waitFor();
      assert.equal(await panel.locator(".switch__content").count(), 0);
      await more.tap();
      const row = page.getByRole("region", { name: hosts ? "DNS 自定义规则" : "代理分流规则", exact: true });
      const toggle = row.locator(".switch__content");
      await toggle.waitFor();
      assert.equal(new URL(page.url()).hash, hosts ? "#sync?task=hosts" : "#sync?task=rules");
      assert.equal(await row.getAttribute("data-active"), "true");
      await row.getByText(hosts ? /每天 00:03/ : /每天 00:00/).waitFor();
      assert.ok(await toggle.evaluate(el => {
        const label = el.querySelector(".label")!.getBoundingClientRect();
        const control = el.querySelector(".switch__control")!.getBoundingClientRect();
        return control.x >= label.right && Math.abs(control.y + control.height / 2 - label.y - label.height / 2) <= 2;
      }));
      await toggle.tap();
      await row.getByRole("button", { name: "处理冲突" }).waitFor();
      await layout();
      // 从原功能页解决冲突, 同步结束后自动刷新本机记录.
      await page.goBack();
      await panel.getByRole("button", { name: "处理冲突" }).tap();
      await dialog.getByText(/本地.*已删除/).waitFor();
      await dialog.getByText(hosts ? "2001:db8::1" : "工作", { exact: true }).waitFor();
      assert.ok(await button("确认同步").isDisabled());
      await dialog.locator(".radio__content").filter({ hasText: "远端" }).tap();
      await layout();
      await button("确认同步").tap();
      await dialog.waitFor({ state: "hidden" });
      await page.getByText(name, { exact: true }).waitFor();
      await panel.getByText(/上次同步/).waitFor();
      await panel.getByText(/14:33/).waitFor();
      await layout();
      await more.tap();
      const off = page.waitForResponse(r => r.request().method() === "POST" && r.url().endsWith("sync"));
      await toggle.tap();
      await off;
      await page.goBack();
      await panel.getByText(/14:33/).waitFor();
      const result = page.waitForResponse(r => r.request().method() === "POST" && r.url().endsWith("sync"));
      await button("立即同步").tap();
      await result;
      await button("立即同步").waitFor();
      assert.equal(state.enabled, false);
      assert.deepEqual(writes, [
        { action: "enable", revision, choices: {} },
        { action: "resolve", revision: changed, choices: { [id]: "remote" } },
        { action: "disable", revision: id, choices: {} },
        { action: "sync", revision, choices: {} },
      ]);
    });
  }
}

test("旧版本清除被拒绝后重新读取 WebDAV, 由用户核对新地址", async t => {
  const { page, dialog, button, visit } = await open(t, 320);
  const writes: WebDAVCommand[] = [];
  await page.route("**/api/session/webdav", route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      if (writes.length === 1) return route.fulfill({ status: 412 });
    }
    return route.fulfill({ json: writes.length > 1 ? empty : {
      ...empty, revision: writes.length ? changed : revision, address: writes.length ? "https://new.lan/" : "https://old.lan/",
    } });
  });
  await visit("sync");
  await button("清除 WebDAV 配置").tap();
  await dialog.getByText("https://old.lan/").waitFor();
  await button("确认清除").tap();
  await dialog.getByText(/已变化/).waitFor();
  await button("重新加载").tap();
  await page.getByText("https://new.lan/").waitFor();
  await button("清除 WebDAV 配置").tap();
  await dialog.getByText("https://new.lan/").waitFor();
  await button("确认清除").tap();
  await button("配置 WebDAV").waitFor();
  assert.deepEqual(writes.map(w => w.revision), [revision, changed]);
});

test("修复 cron, 远端文件丢失需确认恢复, 过期版本重新读取", async t => {
  const { page, button, dialog, visit } = await open(t, 320);
  let state: SyncStatus = { ...idle, enabled: true, cron: "stopped", missing: true };
  const writes: SyncCommand[] = [];
  await page.route("**/api/session/hosts/sync", route => {
    if (route.request().method() === "POST") {
      const cmd = route.request().postDataJSON();
      writes.push(cmd);
      if (cmd.action === "repair") state = { ...state, cron: "", revision: changed };
      else if (cmd.revision === changed) {
        state = { ...state, revision: id };
        return route.fulfill({ status: 412 });
      } else state = { ...state, missing: false, lastAt: 1800000000 };
    }
    return route.fulfill({ json: state });
  });
  await visit("sync");
  await button("启动并启用 cron").tap();
  await button("启动并启用 cron").waitFor({ state: "hidden" });
  await button("恢复远端文件").tap();
  await dialog.getByText(/重新创建 hosts.json/).waitFor();
  assert.equal(writes.length, 1);
  await button("确认恢复").tap();
  await page.getByRole("region", { name: "DNS 自定义规则" }).getByText(/已变化/).waitFor();
  await button("恢复远端文件").tap();
  await button("确认恢复").tap();
  await dialog.waitFor({ state: "hidden" });
  await button("恢复远端文件").waitFor({ state: "hidden" });
  assert.deepEqual(writes.map(w => [w.action, w.revision]), [["repair", revision], ["restore", changed], ["restore", id]]);
});

test("域名规则保存后自动查看后台同步结果, 同步失败时保留本机记录", async t => {
  const { page, panel, button, dialog, visit } = await open(t, 320);
  const list = dnsState();
  let polling = false;
  const writes: string[] = [];
  await page.route("**/api/session/dns-rules", route => {
    if (route.request().method() === "POST") {
      writes.push("save");
      list.rules = route.request().postDataJSON().rules;
      list.revision = changed;
      polling = true;
    }
    return route.fulfill({ json: list });
  });
  await page.route("**/api/session/hosts/sync", route => {
    if (route.request().method() === "POST") writes.push("sync");
    const state = {
      ...idle, enabled: true, running: polling,
      error: !polling && writes.length === 1 ? "网络中断" : undefined,
    };
    polling = false;
    return route.fulfill({ json: state });
  });
  await visit("hosts");
  await button("立即同步").waitFor();
  await button("添加规则").tap();
  await dialog.getByPlaceholder("nas.lan").fill("store.lan");
  await dialog.getByPlaceholder("192.168.1.10").fill("192.168.1.20");
  await button("保存并应用").tap();
  await panel.getByText("网络中断").waitFor();
  await page.getByText("store.lan").waitFor();
  // 保存接口触发同步, 前端只跟踪任务. 手动重试才提交独立的同步操作.
  assert.deepEqual(writes, ["save"]);
  await button("立即同步").tap();
  await panel.getByText("网络中断").waitFor({ state: "hidden" });
  assert.deepEqual(writes, ["save", "sync"]);
});

test("窄屏核对订阅优先级冲突, 确认后按远端顺序展示", async t => {
  const { page, dialog, panel, button, visit, layout } = await open(t, 320);
  const list = dnsState();
  const second = { ...feed, id: "d".repeat(32), name: "例外" + "x".repeat(55), url: "https://example.org/other" };
  list.subscriptions.unshift(feed, second);
  const local = { order: [feed, second].map(({ id, name }) => ({ id, name })) };
  const remote = { order: local.order.toReversed() };
  let conflict = true;
  await page.route("**/api/session/dns-rules", route => route.fulfill({ json: list }));
  await page.route("**/api/session/dns-subscriptions/sync", route => {
    if (route.request().method() === "POST") {
      assert.deepEqual(route.request().postDataJSON(), { action: "resolve", revision, choices: { [id]: "remote" } });
      conflict = false;
      list.subscriptions.splice(0, 2, second, feed);
      list.subscriptionsRevision = changed;
    }
    return route.fulfill({ json: { ...idle, enabled: true, conflicts: conflict ? [{ id, local, remote }] : [] } });
  });
  await visit("hosts");
  await page.getByRole("tab", { name: "订阅" }).tap();
  await panel.getByRole("button", { name: "处理冲突" }).tap();
  const choice = dialog.locator(".radio__content").filter({ hasText: "远端" });
  await choice.getByText("远端 · 订阅顺序").waitFor();
  assert.deepEqual(await choice.locator("bdi").allTextContents(), [second.name, feed.name]);
  await layout();
  await choice.tap();
  await button("确认同步").tap();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".host-row").first().getByText(second.name, { exact: true }).waitFor();
  assert.equal(conflict, false);
});

test("自定义订阅冲突展示远端地址和处理方式, 确认时仅提交冲突选择", async t => {
  const { page, dialog, panel, button, visit, layout } = await open(t, 320);
  const remote = { ...feed, url: "https://example.org/" + "x".repeat(80), action: "allow" as const, updateHours: 0 as const };
  const list = dnsState();
  list.subscriptions.push(feed);
  let conflict = true;
  await page.route("**/api/session/dns-rules", route => route.fulfill({ json: list }));
  await page.route("**/api/session/dns-subscriptions/sync", route => {
    if (route.request().method() === "POST") {
      assert.deepEqual(route.request().postDataJSON(), { action: "resolve", revision, choices: { [id]: "remote" } });
      conflict = false;
      list.subscriptions[1] = remote;
      list.subscriptionsRevision = "f".repeat(32);
    }
    return route.fulfill({ json: { ...idle, enabled: true, conflicts: conflict ? [
      { id, local: { subscription: feed }, remote: { subscription: remote } },
    ] : [] } });
  });
  await visit("hosts");
  await page.getByRole("tab", { name: "订阅" }).tap();
  await panel.getByRole("button", { name: "处理冲突" }).tap();
  await dialog.getByText(remote.url, { exact: true }).waitFor();
  await dialog.getByText(/域名放行.*手动更新/).waitFor();
  await layout();
  await dialog.locator(".radio__content").filter({ hasText: "远端" }).tap();
  await button("确认同步").tap();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".host-row").filter({ hasText: feed.name }).getByText("不自动更新").waitFor();
  assert.equal(conflict, false);
  await layout();
});
