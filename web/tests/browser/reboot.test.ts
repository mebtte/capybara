import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import type { Task, TaskUpdate, Target } from "../../src/api/tasks.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const clock = { time: 1800000000, timezone: "Asia/Shanghai" };
const next = [1, 2, 3].map(day => clock.time + day * 86400);
const preset: Task = {
  action: "reboot", name: "重启路由器", id: "a".repeat(32), revision: "b".repeat(64), timezone: clock.timezone,
  plans: [{ kind: "week", cron: "0 4 * * 1,3,0", enabled: true }], next, last: null,
};

async function openTasks(t: TestContext, width: number, task?: Task) {
  const page = await browser.newPage({
    viewport: { width, height: 710 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(6000);
  await openRouter(page);
  const state = { task, saves: [] as TaskUpdate[], reboots: [] as Target[], scripts: 0, disconnect: false };
  await page.route("**/api/session/tasks**", route => {
    const req = route.request();
    const action = new URL(req.url()).pathname.split("/").at(-1);
    if (action === "backup") return route.fallback();
    const { task } = state;
    if (action === "tasks") return route.fulfill({ json: { ...clock, interpreters: [], tasks: task ? [task] : [] } });
    const body = req.postDataJSON();
    if (action === "history") return route.fulfill({ json: [] });
    if (action === "preview") return route.fulfill({ json: { ...clock, next: body.plans[0]?.enabled ? next : [] } });
    if (action === "detail") return route.fulfill({ json: task });
    if (action === "run") state.scripts++;
    if (action === "save") state.saves.push(body);
    if (action === "reboot") state.reboots.push(body);
    if (body.revision !== (task?.revision ?? "")) return route.fulfill({ status: 412 });
    if (action === "save") {
      state.task = { ...preset, ...body, id: preset.id, revision: "d".repeat(64) };
      return state.disconnect ? route.abort("connectionreset") : route.fulfill({ json: { id: preset.id } });
    }
    if (action === "reboot") return route.abort("connectionreset");
    if (action === "delete") {
      state.task = undefined;
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({ status: 400 });
  });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  await page.evaluate(() => { location.hash = "tasks"; });
  await button("新建任务").waitFor();
  const time = page.getByLabel("计划 1 运行时间");
  const save = async () => {
    await button("保存任务").click();
    await button("确认保存").click();
  };
  return { page, time, button, state, save };
}

for (const width of [320, 1280]) {
  test(width + "px 从预设新建重启任务, 保留停用计划, 仅提交内置动作", async t => {
    const { page, button, time, state } = await openTasks(t, width);
    await button("新建任务").tap();
    await page.getByRole("menuitem", { name: "重启路由器", exact: true }).tap();
    assert.equal(await time.inputValue(), "04:00");
    assert.equal(await page.locator(".task-rule .switch input").isChecked(), false);
    assert.equal(await page.getByLabel("脚本内容").count(), 0);
    assert.equal(await page.getByText("解释器", { exact: true }).count(), 0);
    await page.getByLabel("任务名称", { exact: true }).fill("凌晨重启");
    await time.fill("03:25");
    await page.locator(".task-rule .switch__control").tap();
    await button("添加计划").tap();
    await page.locator(".task-rule .switch__control").last().tap();
    await page.locator(".task-times time").last().waitFor();
    await button("保存任务").tap();
    const dialog = page.getByRole("dialog");
    assert.match(await dialog.innerText(), /每天 03:25.*重启期间网络会短暂中断/s);
    assert.ok(await page.evaluate(() => [document.documentElement, ...document.querySelectorAll(".task-editor,.task-rule,.card,.modal__dialog")]
      .every(el => el.scrollWidth <= el.clientWidth + 1)));
    assert.equal(state.saves.length, 0);
    await button("确认保存").tap();
    await page.getByText("已保存", { exact: true }).waitFor();
    assert.deepEqual(state.saves, [{
      id: "", revision: "", timezone: clock.timezone, name: "凌晨重启", action: "reboot",
      plans: [{ kind: "daily", cron: "25 3 * * *", enabled: true }, { kind: "daily", cron: "0 3 * * *", enabled: false }],
    }]);
    await button("任务列表").tap();
    await page.getByText("预设 · 重启路由器", { exact: true }).waitFor();
    await button("立即重启 凌晨重启").tap();
    await dialog.getByText("取消", { exact: true }).tap();
    await button("删除 凌晨重启").tap();
    assert.doesNotMatch(await dialog.innerText(), /脚本/);
    await button("确认删除").tap();
    await page.getByText("暂无定时任务").waitFor();
    assert.equal(state.scripts + state.reboots.length, 0);
  });
}

test("旧重启任务的周日计划, 多端冲突核对及保存断连回读", async t => {
  const { page, time, button, state, save } = await openTasks(t, 390, preset);
  await button("编辑 重启路由器").click();
  assert.equal(await button("周日").getAttribute("aria-pressed"), "true");
  await time.fill("06:35");
  state.task = { ...preset, name: "另一端重启", revision: "c".repeat(64) };
  await save();
  await page.getByText(/当前任务 另一端重启/).waitFor();
  assert.equal(await time.inputValue(), "06:35");
  assert.ok(await button("保存任务").isDisabled());
  await button("保留草稿").click();
  state.disconnect = true;
  await save();
  await page.getByText("已保存", { exact: true }).waitFor();
  assert.deepEqual(state.saves.map(s => s.revision), [preset.revision, "c".repeat(64)]);
  assert.deepEqual(state.task.plans, [{ kind: "week", cron: "35 6 * * 1,3,0", enabled: true }]);
  assert.equal(state.scripts + state.reboots.length, 0);
});

test("确认重启绑定打开时的任务版本, 过期后需重新确认, 断连只等待路由器恢复", async t => {
  const { page, button, state } = await openTasks(t, 320, preset);
  await button("立即重启 重启路由器").tap();
  assert.equal(state.reboots.length, 0);
  state.task = { ...preset, name: "新任务名", revision: "c".repeat(64) };
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.locator(".task-name").filter({ hasText: "新任务名" }).waitFor();
  await button("确认重启").tap();
  await page.getByText(/重启任务已变更/).waitFor();
  assert.deepEqual(state.reboots, [{ id: preset.id, revision: preset.revision }]);
  await button("关闭").tap();
  await button("立即重启 新任务名").tap();
  await button("确认重启").tap();
  await page.getByText(/正在等待路由器恢复连接/).waitFor();
  assert.deepEqual(state.reboots.slice(1), [{ id: preset.id, revision: state.task.revision }]);
  assert.equal(state.scripts, 0);
});
