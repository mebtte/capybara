import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Page } from "playwright";
import type { RemoteTask } from "../../src/api/taskBackup.ts";
import type { Summary } from "../../src/api/tasks.ts";
import { openRouter, syncStatus } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });
const timezone = "Asia/Shanghai";
const script: RemoteTask = {
  name: "检查磁盘", code: "echo '<b>test</b>'\n" + "X".repeat(250), interpreter: "sh", timeout: 8, local: false,
  plans: [{ kind: "daily", cron: "0 9 * * *" }], id: "a".repeat(32), revision: "1".repeat(32),
};
const preset: RemoteTask = {
  name: "重启路由器", id: "b".repeat(32), action: "reboot", local: false,
  plans: [{ kind: "week", cron: "0 4 * * 1,2,3,4,5" }], revision: "2".repeat(32),
};
const idle = { ...syncStatus("00:07", true), revision: "3".repeat(32) };
const enabled = { ...idle, revision: "4".repeat(32), deleteRevision: "a".repeat(32),
  enabled: true, lastAt: 1800000000, nextAt: Date.parse("2027-01-16T00:07:00+08:00") / 1000 };

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({ viewport: { width, height: width === 320 ? 568 : 860 },
    isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce" });
  t.after(() => page.close());
  page.setDefaultTimeout(7000);
  await openRouter(page);
  await page.route("**/api/session/webdav", route => route.fulfill({ json: {
    revision: idle.revision, address: "https://nas.lan/", username: "", hasPassword: false,
  } }));
  const state = { backup: idle, local: [] as Summary[], remote: [script, preset], requests: [] as unknown[] };
  await page.route("**/api/session/tasks**", route => {
    const request = route.request();
    const action = new URL(request.url()).pathname.split("/").at(-1);
    if (action === "tasks") return route.fulfill({ json: { timezone, time: 1800000000, interpreters: ["sh"], tasks: state.local } });
    if (action === "history") return route.fallback();
    if (request.method() === "POST") state.requests.push([action, request.postDataJSON()]);
    if (action === "backup") {
      if (request.method() === "POST") {
        const { action } = request.postDataJSON();
        if (action === "enable") state.backup = enabled;
        if (action === "disable") state.backup = { ...idle, lastAt: state.backup.lastAt };
        if (action === "sync") state.backup = { ...state.backup, lastAt: enabled.lastAt };
      }
      return route.fulfill({ json: state.backup });
    }
    if (action === "remote") return route.fulfill({ json: { tasks: state.remote } });
    const body = request.postDataJSON();
    if (action === "restore") {
      const task = state.remote.find(item => item.id === body.id)!;
      if (task.revision !== body.revision || task.local) return route.fulfill({ status: 412 });
      state.remote = state.remote.map(item => item === task ? { ...item, local: true } : item);
      state.local.push({ ...task, plans: task.plans.map(plan => ({ ...plan, enabled: false })),
        last: null, next: [], revision: "e".repeat(64) } as Summary);
      return route.fulfill({ json: { id: body.id } });
    }
    if (action === "delete") {
      if (body.backupRevision !== (state.backup.deleteRevision ?? "")) return route.fulfill({ status: 412 });
      state.local = state.local.filter(item => item.id !== body.id);
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ status: 400 });
  });
  await page.evaluate(() => { location.hash = "tasks"; });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const dialog = page.getByRole("dialog");
  const panel = page.getByRole("region", { name: "WebDAV 自动备份" });
  const more = panel.getByRole("link", { name: "更多配置" });
  const row = page.getByRole("region", { name: "定时任务", exact: true });
  const toggle = row.locator(".switch__content");
  await more.waitFor();
  return { page, state, button, dialog, panel, row, more, toggle };
}

async function fits(page: Page) {
  assert.deepEqual(await page.evaluate(() => [document.documentElement,
    ...document.querySelectorAll(".task-page,.card,.modal__dialog,.modal__body,.task-review")]
    .filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)), []);
}

for (const width of [320, 1280]) {
  test(width + "px 逐条核对脚本和重启任务后恢复, 备份开关与删除绑定原版本", async t => {
    const { page, state, button, dialog, panel, row, more, toggle } = await open(t, width);
    assert.equal(await panel.locator(".switch__content").count(), 0);
    await button("查看远程").tap();
    await button("Review 检查磁盘").tap();
    assert.equal(await dialog.locator("pre").textContent(), script.code);
    assert.equal(await dialog.locator("pre b").count(), 0);
    await dialog.getByText(/root 身份/).waitFor();
    await dialog.getByText(/每天 09:00/).waitFor();
    await dialog.getByText(/所有运行计划均为关闭/).waitFor();
    await fits(page);
    assert.deepEqual(state.requests, [["remote", {}]]);
    await button("确认恢复").tap();
    await button("查看 检查磁盘").tap();
    await dialog.getByText(/本地已存在相同 ID/).waitFor();
    assert.ok(await button("确认恢复").isHidden());
    await button("返回列表").tap();
    await button("Review 重启路由器").tap();
    await dialog.getByText(/预设 · 重启路由器/).waitFor();
    await dialog.getByText(/周一至周五 04:00/).waitFor();
    assert.equal(await dialog.locator("pre").count(), 0);
    await button("确认恢复").tap();
    await button("查看 重启路由器").waitFor();
    await button("关闭").tap();
    await button("编辑 重启路由器").waitFor();
    assert.equal(await page.locator(".task-table").getByText("仅手动", { exact: true }).count(), 2);
    await more.tap();
    assert.ok(await toggle.evaluate(el => {
      const control = el.querySelector(".switch__control")!.getBoundingClientRect();
      const label = el.querySelector(".label")!.getBoundingClientRect();
      return label.right < control.x && Math.abs(control.y + control.height / 2 - label.y - label.height / 2) <= 1
        && el.clientHeight >= 40;
    }));
    assert.equal(new URL(page.url()).hash, "#sync?task=tasks");
    assert.equal(await row.getAttribute("data-active"), "true");
    assert.equal(await button("查看远程").count(), 0);
    await toggle.tap();
    await dialog.getByText(/脚本以明文保存/).waitFor();
    await dialog.getByText(/立即备份/).waitFor();
    await fits(page);
    await dialog.getByText("取消", { exact: true }).tap();
    assert.equal(state.requests.length, 3);
    await toggle.tap();
    await button("确认开启").tap();
    await row.getByText(/2027-01-16 00:07/).waitFor();
    await fits(page);
    await page.goBack();
    await panel.getByText(/上次备份/).waitFor();
    await fits(page);
    await button("立即备份").tap();
    await button("删除 检查磁盘").tap();
    await dialog.getByText(/同时删除 WebDAV/).waitFor();
    state.backup = { ...enabled, revision: "5".repeat(32), deleteRevision: "b".repeat(32) };
    const update = page.waitForResponse(r => r.url().endsWith("/backup") && r.request().method() === "GET");
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
    await update;
    await button("确认删除").tap();
    await page.getByText(/备份设置已变化/).waitFor();
    await button("删除 检查磁盘").tap();
    await dialog.getByText(/同时删除 WebDAV/).waitFor();
    // 重新确认后, 仅 cron 状态有变化, 删除仍按同一目录提交.
    state.backup = { ...state.backup, revision: "6".repeat(32), cron: "stopped" };
    await button("确认删除").tap();
    await button("删除 检查磁盘").waitFor({ state: "hidden" });
    await more.tap();
    await row.getByText(/cron 未运行/).waitFor();
    const off = page.waitForResponse(r => r.url().endsWith("/backup") && r.request().method() === "POST");
    await toggle.tap();
    await off;
    await page.goBack();
    await panel.getByText(/上次备份/).waitFor();
    assert.ok(await button("立即备份").isEnabled());
    assert.ok(await button("查看远程").isEnabled());
    assert.deepEqual(state.requests, [
      ["remote", {}],
      ...[script, preset].map(({ id, revision }) => ["restore", { id, revision, timezone }]),
      ["backup", { action: "enable", revision: idle.revision }],
      ["backup", { action: "sync", revision: enabled.revision }],
      ["delete", { id: script.id, revision: "e".repeat(64), backupRevision: enabled.deleteRevision }],
      ["delete", { id: script.id, revision: "e".repeat(64), backupRevision: "b".repeat(32) }],
      ["backup", { action: "disable", revision: "6".repeat(32) }],
    ]);
  });
}

test("首次手动备份核对明文提醒, 执行后保留关闭状态和查看远程入口", async t => {
  const { page, state, button, panel, dialog } = await open(t, 320);
  await button("立即备份").tap();
  await dialog.getByText(/脚本以明文保存/).waitFor();
  await fits(page);
  await dialog.getByText("取消", { exact: true }).tap();
  await dialog.waitFor({ state: "hidden" });
  assert.deepEqual(state.requests, []);
  await button("立即备份").tap();
  await button("确认备份").tap();
  await dialog.waitFor({ state: "hidden" });
  await panel.getByText(/2027-01-15/).waitFor();
  assert.equal(state.backup.enabled, false);
  await button("查看远程").tap();
  await button("Review 检查磁盘").waitFor();
  assert.deepEqual(state.requests, [["backup", { action: "sync", revision: idle.revision }], ["remote", {}]]);
});

test("远程验证失败重新加载, 过期任务重新核对, 未知预置动作及缺少解释器时提示原因", async t => {
  const { page, button, state, dialog } = await open(t, 320);
  await page.route("**/tasks/remote", route => route.fulfill({ status: 400, json: { error: "备份格式错误" } }), { times: 1 });
  await button("查看远程").tap();
  await dialog.getByText("备份格式错误").waitFor();
  const unknown = { ...preset, action: "future", name: "新功能" };
  const missing = { ...script, name: "缺少解释器", id: "c".repeat(32), interpreter: "python3" as const };
  state.remote = [unknown, missing, script];
  await button("重新加载").tap();
  await button("Review 新功能").tap();
  await dialog.getByText(/当前版本暂不支持/).waitFor();
  assert.ok(await button("确认恢复").isHidden());
  await button("返回列表").tap();
  await button("Review 缺少解释器").tap();
  await dialog.getByText(/本机缺少解释器/).waitFor();
  assert.ok(await button("确认恢复").isHidden());
  await button("返回列表").tap();
  await button("Review 检查磁盘").tap();
  const latest = { ...script, revision: "f".repeat(32), code: "echo updated" };
  state.remote = [latest];
  await button("确认恢复").tap();
  await dialog.getByText(/请重新核对/).waitFor();
  assert.equal(state.local.length, 0);
  await button("Review 检查磁盘").tap();
  await dialog.getByText(latest.code).waitFor();
  await button("确认恢复").tap();
  await dialog.getByText(/已恢复/).waitFor();
  assert.equal(state.local.length, 1);
  assert.deepEqual(state.requests.map((request: any) => request[0]), ["remote", "restore", "remote", "restore"]);
});
