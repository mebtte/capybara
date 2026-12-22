import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const revision = "a".repeat(32);
const changed = "b".repeat(32);
const empty = { revision: changed, tasks: [] };
const recover = "**/api/session/recovery";

async function settings(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6500);
  await openRouter(page);
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const visit = () => page.evaluate(() => { location.hash = "settings"; });
  const panel = page.locator(".system-settings").filter({ hasText: "系统恢复" });
  return { page, panel, button, visit };
}

for (const width of [320, 1280]) {
  test(`${width}px 安装目录迁移展示冲突路径, 逐次确认后重新检查`, async t => {
    const { page, panel, visit } = await settings(t, width);
    const writes: unknown[] = [];
    const script = "/etc/init.d/capybara";
    const hook = "/etc/hotplug.d/iface/95-capybara-limits";
    const blocked = { id: "installation", state: "blocked" };
    await page.route(recover, route => {
      if (route.request().method() === "POST") {
        writes.push(route.request().postDataJSON());
        return route.fulfill({ status: 202, json: { revision: changed, tasks: [{ id: "installation", state: "running" }] } });
      }
      const json = [
        { revision, tasks: [{ ...blocked, reason: "migration_script_content", path: script }] },
        { revision: changed, tasks: [{ ...blocked, reason: "migration_hooks", path: hook }] },
        empty,
      ][writes.length];
      return route.fulfill({ json });
    });
    await visit();
    await panel.getByText(/已暂停迁移.*\/etc\/init.d\/capybara.*内置启动脚本/).waitFor();
    const retry = panel.getByRole("button", { name: "重新检查" });
    assert.deepEqual(writes, []);
    await retry.tap();
    await panel.getByText(hook).waitFor();
    assert.equal(await panel.getByText(script).count(), 0);
    assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    const box = await retry.boundingBox();
    assert.ok(box && box.height >= 32 && box.x >= 0 && box.x + box.width <= width);
    assert.deepEqual(writes, [{ id: "installation", expected: revision }]);
    await retry.tap();
    await panel.waitFor({ state: "hidden" });
    assert.deepEqual(writes, [{ id: "installation", expected: revision }, { id: "installation", expected: changed }]);
  });

  test(`${width}px 多类恢复任务并存, 冲突后使用最新状态重试并自动收起恢复面板`, async t => {
    const { page, panel, button, visit } = await settings(t, width);
    const writes: unknown[] = [];
    let state = "waiting", current = revision;
    await page.route(recover, route => {
      const post = route.request().method() === "POST";
      if (post) {
        writes.push(route.request().postDataJSON());
        if (writes.length === 1) {
          current = changed;
          return route.fulfill({ status: 412 });
        }
        state = "running";
      }
      const tasks = state === "done" ? [] : [
        { id: "timezone", state }, { id: "wifi", state: "blocked" }, { id: "limits", state: "running" },
        { id: "device-hostname", state: "blocked" },
        { id: "device-ip", state: "blocked" },
        { id: "device-cleanup", state: "blocked" },
        { id: current === revision ? "update" : "reboot", state: "waiting" },
        ...(current === changed ? [{ id: "installation", state: "blocked" }] : []),
      ];
      return route.fulfill({ status: post ? 202 : 200, json: { revision: current, tasks } });
    });
    await visit();
    await panel.getByText(/时区或定时任务服务仍待恢复/).waitFor();
    await panel.getByText(/手动修改.*记录已损坏/).waitFor();
    await panel.getByText("连接设备主机名", { exact: true }).waitFor();
    await panel.getByText("设备固定 IP", { exact: true }).waitFor();
    await panel.getByText("设备清理", { exact: true }).waitFor();
    await panel.getByText(/设备清理已暂停/).waitFor();
    await panel.getByText(/固定 IP 恢复记录/).waitFor();
    await panel.getByText(/待应用的 DHCP 配置/).waitFor();
    await panel.getByText(/数据库快照和临时文件仍待清理/).waitFor();
    await panel.getByText("正在处理", { exact: true }).waitFor();
    assert.ok(await button("编辑运行端口").isEnabled());
    assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    const timezone = panel.locator(".system-row").filter({ hasText: "系统时区" });
    const retry = timezone.getByRole("button", { name: "立即重试" });
    const box = await retry.boundingBox();
    assert.ok(box && box.height >= 32 && box.x >= 0 && box.x + box.width <= width);
    await retry.tap();
    await panel.getByText(/恢复状态已变化/).waitFor();
    await panel.getByText(/旧重启计划仍待迁移/).waitFor();
    await panel.getByText("安装目录迁移", { exact: true }).waitFor();
    await panel.getByText(/已暂停迁移.*\/opt\/capybara/).waitFor();
    assert.ok(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1));
    assert.deepEqual(writes, [{ id: "timezone", expected: revision }]);
    await retry.tap();
    await timezone.getByText("正在处理").waitFor();
    state = "done";
    await panel.waitFor({ state: "hidden" });
    assert.equal(await page.locator('.system-stack input[type="file"]').count(), 0);
    assert.deepEqual(writes, [{ id: "timezone", expected: revision }, { id: "timezone", expected: changed }]);
  });
}

test("恢复状态加载失败时仍能编辑端口, 重新加载后展示待恢复任务", async t => {
  const { page, panel, visit, button } = await settings(t, 320);
  let reads = 0;
  await page.route(recover, route => ++reads === 1 ? route.fulfill({ status: 503 })
    : route.fulfill({ json: { revision, tasks: [{ id: "archive", state: "waiting" }] } }));
  await visit();
  await panel.getByText(/系统繁忙/).waitFor();
  assert.ok(await button("编辑运行端口").isEnabled());
  await panel.getByRole("button", { name: "重新加载" }).tap();
  await panel.getByText("流量归档", { exact: true }).waitFor();
});

test("更新文件冲突时暂停清理, 核对后可重新检查", async t => {
  const { page, panel, visit } = await settings(t, 1280);
  const writes: unknown[] = [];
  await page.route(recover, route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 202, json: empty });
    }
    return route.fulfill({ json: writes.length ? empty : { revision, tasks: [{ id: "update", state: "blocked" }] } });
  });
  await visit();
  await panel.getByText(/已暂停清理.*核对数据库快照和临时文件/).waitFor();
  assert.deepEqual(writes, []);
  await panel.getByRole("button", { name: "重新检查" }).tap();
  await panel.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ id: "update", expected: revision }]);
});

test("后台重试的状态随轮询更新, WiFi 手动配置冲突只在用户确认后复查", async t => {
  const { page, panel, visit } = await settings(t, 1280);
  let reads = 0;
  const writes: unknown[] = [];
  await page.route(recover, route => {
    if (route.request().method() === "POST") {
      writes.push(route.request().postDataJSON());
      return route.fulfill({ status: 202, json: empty });
    }
    reads++;
    if (reads === 1) return route.fulfill({ json: { revision, tasks: [{ id: "wifi", state: "running" }] } });
    return route.fulfill({ json: writes.length ? empty : { revision: changed, tasks: [{ id: "wifi", state: "blocked" }] } });
  });
  await visit();
  await panel.getByText("正在处理").waitFor();
  await panel.getByText(/手动修改/).waitFor();
  assert.deepEqual(writes, []);
  await panel.getByRole("button", { name: "重新检查" }).tap();
  await panel.waitFor({ state: "hidden" });
  assert.deepEqual(writes, [{ id: "wifi", expected: changed }]);
});
