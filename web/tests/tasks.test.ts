import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadTasks, taskRequest, type Plan, type Snapshot, type Task } from "../src/api/tasks.ts";
import { changed, definition, edit, problem, sameDefinition } from "../src/tasks/draft.ts";
import { decode, describe, encode, newRule, ruleProblem, toggle } from "../src/tasks/plans.ts";

const snapshot: Snapshot = {
  time: 1797918000, timezone: "Asia/Shanghai", interpreters: ["sh"], tasks: [],
};

const reboot: Task = {
  id: "a".repeat(32), revision: "b".repeat(64), action: "reboot", name: "周日重启", timezone: snapshot.timezone,
  plans: [{ kind: "week", cron: "30 4 * * 0", enabled: true }], last: null, next: [],
};

test("重启预设只提交内置动作和运行计划, 缺少 ubus 时可以保存停用的计划", () => {
  const fresh = edit(snapshot.timezone, "reboot");
  const router = { ...snapshot, interpreters: [] };
  assert.equal(problem(fresh.fields, router), "");
  assert.deepEqual(definition(fresh), {
    id: "", revision: "", timezone: snapshot.timezone, action: "reboot", name: "重启路由器",
    plans: [{ kind: "daily", cron: "0 4 * * *", enabled: false }],
  });
  const draft = edit(snapshot.timezone, reboot);
  assert.equal(changed(draft), false);
  assert.match(problem({ ...draft.fields, name: " " }, router, reboot), /名称/);
  const missing = { ...reboot, missingAction: true };
  assert.match(problem(draft.fields, router, missing), /ubus/);
  const fields = { ...draft.fields, plans: draft.fields.plans.map(rule => ({ ...rule, enabled: false })) };
  assert.equal(problem(fields, router, missing), "");
  assert.equal(changed({ ...draft, fields }), true);
  assert.equal(sameDefinition(reboot, definition(draft)), true);
  const paused = definition({ ...draft, fields });
  assert.equal(sameDefinition(reboot, paused), false);
  assert.deepEqual(paused, {
    id: reboot.id, revision: reboot.revision, timezone: snapshot.timezone, name: reboot.name, action: "reboot",
    plans: [{ kind: "week", cron: "30 4 * * 0", enabled: false }],
  });
});

test("任务列表和详情校验重启动作, 拒绝未知动作和混入脚本的预设", async t => {
  const signal = new AbortController().signal;
  const task = { ...reboot, missingAction: true };
  let response: unknown = task;
  t.mock.method(globalThis, "fetch", async (url: string) =>
    Response.json(url.endsWith("/detail") ? response : { ...snapshot, tasks: [response] }));
  assert.deepEqual((await loadTasks(signal))?.tasks, [task]);
  assert.deepEqual(await taskRequest("detail", { id: task.id }), task);
  for (const bad of [{ action: "unknown" }, { code: "echo test" }, { timeout: 1 }, { interpreter: "sh" }, { missingAction: 1 }]) {
    response = { ...reboot, ...bad };
    await assert.rejects(loadTasks(signal), /响应异常/);
    await assert.rejects(taskRequest("detail", { id: task.id }), /响应异常/);
  }
});

test("各类定时计划可以往返转换, 一周从周一开始, 周日对应 0", () => {
  const examples: [Plan["kind"], string, string][] = [
    ["step", "*/15 * * * *", "每 15 分钟"], ["hour", "9 * * * *", "每小时第 9 分钟"],
    ["daily", "0 8 * * *", "每天 08:00"], ["week", "10 13 * * 6,0", "周末 13:10"],
    ["month", "55 0 31 * *", "每月 31 日 00:55"], ["cron", "0 8,17 * * 1-5", "0 8,17 * * 1-5"],
  ];
  for (const [kind, cron, text] of examples) {
    const plan = { kind, cron, enabled: false };
    assert.deepEqual(encode(decode(plan)), plan);
    assert.equal(describe(plan), text);
  }
  assert.deepEqual(toggle([6, 0], 1), [1, 6, 0]);
  assert.deepEqual(toggle([6, 0], 0), [6]);
  assert.equal(decode({ enabled: true, kind: "daily", cron: "0 8,9 * * *" }).kind, "cron");
  assert.match(ruleProblem([{ ...newRule(), kind: "week", days: [] }]), /选择星期/);
  assert.match(ruleProblem([{ ...newRule(), kind: "cron", cron: "2 * * *" }]), /5 个字段/);
  assert.match(ruleProblem(Array(33).fill(newRule())), /32 条/);
});

test("手动任务默认 sh 和 10 分钟, 草稿校验字节数, 解释器和运行上限", () => {
  const draft = edit(snapshot.timezone);
  const fields = { ...draft.fields, name: " 运行检查 ", code: "df -h /" };
  assert.equal(changed(draft), false);
  assert.equal(changed({ ...draft, fields }), true);
  assert.deepEqual(definition({ ...draft, fields }), {
    name: "运行检查", timeout: 10, code: "df -h /", interpreter: "sh", plans: [],
    id: "", revision: "", timezone: "Asia/Shanghai",
  });
  assert.equal(problem(fields, snapshot), "");
  assert.match(problem({ ...fields, code: "中文".repeat(11000) }, snapshot), /64 KiB/);
  assert.match(problem({ ...fields, interpreter: "bash" }, snapshot), /解释器/);
  for (const timeout of ["0", "1.5", "1441", ""]) assert.match(problem({ ...fields, timeout }, snapshot), /1440/);
});

test("任务列表和操作使用同源请求, 版本过期后保留编号并交给用户重新确认", async t => {
  const target = { id: "a".repeat(32), revision: "b".repeat(64) };
  const mock = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    if (init.method === "GET") {
      assert.equal(url, "/api/session/tasks");
      return Response.json(snapshot);
    }
    assert.equal(init.method, "POST");
    assert.equal(url, "/api/session/tasks/run");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), target);
    return new Response("private", { status: 412, headers: { "X-Request-ID": "a".repeat(16) } });
  });
  const signal = new AbortController().signal;
  assert.deepEqual(await loadTasks(signal), snapshot);
  await assert.rejects(taskRequest("run", target), /重新确认.*aaaaaaaaaaaaaaaa/);
  assert.equal(mock.mock.callCount(), 2);
  mock.mock.mockImplementation(async () => Response.json({ ...snapshot, tasks: [null] }));
  await assert.rejects(loadTasks(signal), /响应异常/);
  mock.mock.mockImplementation(async () => new Response(null, { status: 401 }));
  assert.equal(await taskRequest("history", { id: "" }), null);
  assert.equal(await loadTasks(signal), null);
});

test("运行日志按任务和编号翻页, 校验返回的任务, 顺序和条数", async t => {
  const query = { id: reboot.id, before: 42, limit: 2 };
  const run = { id: 41, taskId: reboot.id, name: reboot.name, trigger: "scheduled", startedAt: snapshot.time,
    durationMs: 120, status: "success", exitCode: null };
  let rows = [run, { ...run, id: 16 }];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/tasks/history");
    assert.deepEqual(JSON.parse(String(init.body)), query);
    return Response.json(rows);
  });
  assert.deepEqual(await taskRequest("history", query), rows);
  for (const invalid of [
    [{ ...run, taskId: "c".repeat(32) }], [{ ...run, id: 42 }], [run, run],
    [{ ...run, id: 30 }, run], [run, { ...run, id: 3 }, { ...run, id: 1 }],
  ]) {
    rows = invalid;
    await assert.rejects(taskRequest("history", query), /响应异常/);
  }
});
