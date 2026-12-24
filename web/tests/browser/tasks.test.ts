import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Page } from "playwright";
import type { Run, Snapshot, Task } from "../../src/api/tasks.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const timezone = "Asia/Shanghai";
const clock = { time: Date.parse("2026-12-21T19:00:00+08:00") / 1000, timezone };
const next = [8, 32, 56].map(hours => clock.time + hours * 3600);
const initial: Task = {
  id: "a".repeat(32), revision: "b".repeat(64), name: "磁盘空间检查", code: "df -h /",
  interpreter: "sh", timeout: 10, timezone, plans: [{ kind: "daily", cron: "0 3 * * *", enabled: true }], next, last: null,
};

async function open(t: TestContext, width: number, existing = false, others: Task[] = []) {
  const page = await browser.newPage({ viewport: { width, height: 800 }, locale: "zh-CN", timezoneId: "UTC",
    hasTouch: true, isMobile: width < 980, reducedMotion: "reduce" });
  t.after(() => page.close());
  page.setDefaultTimeout(8000);
  await openRouter(page);
  const state = {
    task: existing ? { ...initial } : undefined as Task | undefined, history: [] as Run[],
    pages: [] as { id: string; before?: number; limit: number }[],
    outputs: [] as { id: string; runId: number }[],
    writes: [] as { action: string; revision: string }[], cronIssue: existing ? "stopped" as const : undefined,
  };
  await page.route("**/api/session/tasks**", async route => {
    const req = route.request();
    const action = new URL(req.url()).pathname.split("/").at(-1)!;
    if (action === "backup") return route.fallback();
    const { task } = state;
    if (action === "tasks") {
      const snapshot: Snapshot = { ...clock, interpreters: ["sh", "python3"],
        tasks: task ? [task, ...others] : others, cronIssue: state.cronIssue };
      return route.fulfill({ json: snapshot });
    }
    const body = req.postDataJSON();
    if (action === "detail") return route.fulfill({ json: task });
    if (action === "preview") return route.fulfill({ json: { ...clock, next } });
    if (action === "history") {
      if (!body.id) return route.fulfill({ json: state.history.slice(0, 30) });
      state.pages.push(body);
      const runs = state.history.filter(r => r.taskId === body.id && (!body.before || r.id < body.before));
      return route.fulfill({ json: runs.slice(0, body.limit) });
    }
    if (action === "output") {
      state.outputs.push(body);
      return route.fulfill({ json: { output: "<b>123</b>" + "a".repeat(200) } });
    }
    state.writes.push({ action, revision: body.revision });
    if (body.revision !== (task?.revision ?? "")) return route.fulfill({ status: 412 });
    if (action === "save") {
      state.task = { ...initial, ...body, id: initial.id, revision: "d".repeat(64) };
      return route.fulfill({ json: { id: initial.id } });
    }
    if (action === "run" && task) {
      task.last = { name: task.name, taskId: task.id, id: 1, status: "success", trigger: "manual",
        startedAt: clock.time, durationMs: 345, exitCode: 0 };
      state.history = [task.last];
      return route.fulfill({ json: task.last });
    }
    if (action === "delete") {
      assert.equal(body.backupRevision, "");
      state.task = undefined;
      state.history = [];
    }
    if (action === "repair") state.cronIssue = undefined;
    return route.fulfill({ status: 204 });
  });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  if (width < 980) await button("打开主菜单").click();
  await button("定时任务").click();
  await button("新建任务").waitFor();
  return { page, button, state };
}

async function fits(page: Page) {
  assert.deepEqual(await page.evaluate(() => [document.documentElement,
    ...document.querySelectorAll(".task-page,.task-rule,.card,.page-header,.modal__dialog,.modal__body,.task-history,.task-editor,.task-actions")]
    .filter(el => el.scrollWidth > el.clientWidth + 1).map(el => el.className)), []);
}

for (const width of [320, 1280]) {
  test(`${width}px 运行日志按任务翻页, 展开时读取输出, 切换到空记录的重启任务`, async t => {
    const reboot: Task = { id: "c".repeat(32), revision: "d".repeat(64), name: "凌晨重启", action: "reboot",
      timezone, plans: [], next: [], last: null };
    const { page, state, button } = await open(t, width, true, [reboot]);
    // 与其他任务交错的记录 ID 有间隔, 最早一条手动运行在第二页.
    state.history = Array.from({ length: 31 }, (_, i): Run => ({
      id: 62 - 2 * i, taskId: initial.id, name: initial.name, trigger: i === 30 ? "manual" : "scheduled",
      startedAt: clock.time - i * 60, durationMs: 345, exitCode: 0, status: "success",
    }));
    const logs = button("运行日志 " + initial.name);
    await logs.waitFor();
    assert.equal(await logs.innerText(), "");
    assert.equal(await logs.locator("svg").count(), 1);
    if (width === 320) assert.ok(await logs.evaluate(el => {
      const { width, height } = el.getBoundingClientRect();
      return width >= 40 && height >= 40;
    }));
    await logs.tap();
    const dialog = page.getByRole("dialog", { name: /运行日志/ });
    const view = dialog.getByRole("button", { name: "查看", exact: true });
    await dialog.getByText("2026-12-21 19:00:00").waitFor();
    assert.match(await dialog.innerText(), /磁盘空间检查/);
    assert.match(await dialog.innerText(), /90 天/);
    assert.equal(await view.count(), 30);
    assert.deepEqual(state.pages, [{ id: initial.id, limit: 31 }]);
    assert.deepEqual(state.outputs, []);
    await button("下一页").tap();
    await dialog.getByText("手动", { exact: true }).waitFor();
    assert.deepEqual(state.pages.at(-1), { id: initial.id, before: 4, limit: 31 });
    await view.tap();
    await dialog.locator(".task-output pre").waitFor();
    assert.deepEqual(state.outputs, [{ id: initial.id, runId: 2 }]);
    await fits(page);
    await button("上一页").tap();
    await dialog.getByText("2026-12-21 19:00:00").waitFor();
    await button("关闭").tap();
    await button("运行日志 " + reboot.name).tap();
    await dialog.getByText("暂无运行记录").waitFor();
    assert.deepEqual(state.pages.at(-1), { id: reboot.id, limit: 31 });
    assert.match(await dialog.innerText(), /凌晨重启/);
    assert.equal(await view.count(), 0);
    assert.deepEqual(state.writes, []);
  });

  test(`${width}px 脚本编辑, 预览, 保存, 手动执行及删除`, async t => {
    const { page, button, state } = await open(t, width);
    await button("新建任务").click();
    await page.getByRole("menuitem", { name: "自定义脚本", exact: true }).click();
    await page.getByLabel("任务名称", { exact: true }).fill("路由器检查");
    const area = page.getByLabel("脚本内容");
    await area.fill("echo '<b>hello</b>'\n");
    await area.press("End");
    await area.press("Tab");
    assert.ok((await area.inputValue()).endsWith("\t"));
    await page.locator(".task-source .hljs-string").waitFor();
    assert.equal(await page.locator(".task-source b").count(), 0);
    assert.equal(await page.locator(".task-gutter").innerText(), "1\n2");
    await button("添加计划").click();
    await button("添加计划").click();
    await page.locator(".task-rule .switch__control").first().click();
    await page.locator(".task-times time").last().waitFor();
    assert.deepEqual(await page.locator(".task-times time strong").allInnerTexts(), ["03:00", "03:00", "03:00"]);
    await fits(page);
    const aligned = await page.evaluate(() => {
      const center = (el: Element) => {
        const { y, height } = el.getBoundingClientRect();
        return y + height / 2;
      };
      const switches = [...document.querySelectorAll(".task-rule .switch__content")];
      return switches.length === 2 && switches.every(el => {
        const control = el.querySelector(".switch__control")!;
        const label = el.querySelector(".label")!;
        return Math.abs(center(control) - center(label)) <= 1 && el.clientHeight >= 40;
      });
    });
    assert.ok(aligned);
    await button("保存任务").click();
    await button("确认保存").click();
    await page.getByText("已保存", { exact: true }).waitFor();
    assert.equal(state.task?.plans.length, 2);
    assert.deepEqual(state.task?.plans.map(p => p.enabled), [false, true]);
    await button("立即运行").click();
    await page.getByRole("dialog").waitFor();
    assert.equal(state.writes.length, 1);
    await button("确认运行").click();
    await button("查看").click();
    await page.locator(".task-output pre").waitFor();
    assert.match(await page.locator(".task-output pre").innerText(), /^<b>123<\/b>/);
    assert.equal(await page.locator(".task-output b").count(), 0);
    await fits(page);
    await button("任务列表").click();
    await button("查看").click();
    await page.locator(".task-output pre").waitFor();
    await fits(page);
    await button("删除 路由器检查").click();
    await button("确认删除").click();
    await page.getByText("暂无定时任务").waitFor();
    await page.getByText("暂无运行记录").waitFor();
    assert.deepEqual(state.writes.map(w => w.action), ["save", "run", "delete"]);
  });
}

test("修复 cron, 两端同时编辑时保留草稿, 重新核对后提交新版本", async t => {
  const { page, button, state } = await open(t, 390, true);
  await button("启动并启用 cron").click();
  await button("确认启动").click();
  await button("启动并启用 cron").waitFor({ state: "hidden" });
  await button("编辑 磁盘空间检查").click();
  const name = page.getByLabel("任务名称", { exact: true });
  await name.fill("我的修改");
  await page.locator(".task-rule .select__trigger").first().click();
  await page.getByRole("option", { name: "每周", exact: true }).click();
  await button("周五").click();
  await fits(page);
  await page.locator(".task-times time").first().waitFor();
  await button("保存任务").click();
  state.task = { ...initial, name: "另一端修改", revision: "c".repeat(64) };
  await button("确认保存").click();
  await page.getByText(/当前任务 另一端修改/).waitFor();
  assert.equal(await name.inputValue(), "我的修改");
  assert.ok(await button("保存任务").isDisabled());
  await button("保留草稿").click();
  await button("保存任务").click();
  await button("确认保存").click();
  await page.getByText("已保存", { exact: true }).waitFor();
  assert.equal(state.task?.name, "我的修改");
  assert.equal(state.task?.plans[0].cron, "0 3 * * 1,2,3,4");
  assert.deepEqual(state.writes.map(w => w.revision), [initial.revision, initial.revision, "c".repeat(64)]);
});

test("Cron 预览展示字段错误, 改正后可以保存, 手动运行断线仅重新读取", async t => {
  const { page, button, state } = await open(t, 320, true);
  await button("编辑 磁盘空间检查").click();
  await page.route("**/tasks/preview", route => {
    const [plan] = route.request().postDataJSON().plans;
    return plan.cron.startsWith("66") ? route.fulfill({ status: 400, json: { error: "计划 1: 请检查分钟字段 (0-59)" } })
      : route.fallback();
  });
  await page.locator(".task-rule .select__trigger").first().click();
  await page.getByRole("option", { name: "Cron", exact: true }).click();
  const input = page.getByLabel("计划 1 Cron 表达式");
  await input.fill("66 3 * * *");
  await page.getByText("计划 1: 请检查分钟字段 (0-59)").waitFor();
  assert.ok(await button("保存任务").isDisabled());
  await input.fill("0 3 * * *");
  await page.locator(".task-times time").first().waitFor();
  assert.ok(await button("保存任务").isEnabled());
  await button("还原").click();
  let sent = 0;
  await page.route("**/tasks/run", route => { sent++; return route.abort("connectionreset"); });
  await button("立即运行").click();
  await button("确认运行").click();
  await page.getByText(/脚本可能已经执行/).waitFor();
  await button("重新加载").click();
  await button("任务列表").click();
  await button("立即运行 磁盘空间检查").waitFor();
  assert.equal(sent, 1);
  assert.equal(state.writes.length, 0);
});
