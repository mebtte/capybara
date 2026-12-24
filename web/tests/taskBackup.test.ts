import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadRemoteTasks, restoreTask, type RemoteTask } from "../src/api/taskBackup.ts";
import { taskRequest } from "../src/api/tasks.ts";
import { changeSync, loadSync, type SyncCommand } from "../src/api/webdav.ts";

const signal = new AbortController().signal;
const timezone = "Asia/Shanghai";
const backup = { revision: "1".repeat(32), deleteRevision: "2".repeat(32), configured: true,
  enabled: true, running: false, lastAt: 0, nextAt: 0, plan: { kind: "daily", time: "00:07", day: 0 } };
const script: RemoteTask = {
  id: "a".repeat(32), revision: "b".repeat(32), name: "磁盘检查", local: false, interpreter: "sh",
  timeout: 4, code: "df -h /", plans: [{ kind: "daily", cron: "0 4 * * *" }],
};
const preset: RemoteTask = {
  id: "c".repeat(32), revision: "e".repeat(32), name: "定时重启", action: "reboot", local: true, plans: [],
};

test("自动备份只提交操作和版本, 删除绑定确认时的任务和备份版本", async t => {
  const writes: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    if (init.method === "POST") {
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      writes.push(JSON.parse(String(init.body)));
    }
    if (url.endsWith("/delete")) return new Response(null, { status: 204 });
    assert.equal(url, "/api/session/tasks/backup");
    return Response.json(backup);
  });
  assert.deepEqual(await loadSync("tasks", signal), backup);
  const command: SyncCommand = { action: "enable", revision: backup.revision, choices: {} };
  assert.deepEqual(await changeSync("tasks", command), backup);
  await assert.rejects(changeSync("tasks", { ...command, action: "resolve" }));
  await assert.rejects(changeSync("tasks", { ...command, action: "restore" }));
  const deletion = { id: preset.id, revision: "e".repeat(64), backupRevision: backup.deleteRevision };
  assert.ok(await taskRequest("delete", deletion));
  assert.deepEqual(writes, [{ action: "enable", revision: backup.revision }, deletion]);
});

test("开启自动备份时校验独立的删除版本, 关闭时省略", async t => {
  const off = { ...backup, enabled: false, deleteRevision: undefined };
  let state: unknown = off;
  t.mock.method(globalThis, "fetch", async () => Response.json(state));
  assert.equal((await loadSync("tasks", signal))?.deleteRevision, undefined);
  for (state of [{ ...backup, deleteRevision: "short" }, { ...backup, deleteRevision: undefined },
    { ...off, deleteRevision: backup.deleteRevision }]) {
    await assert.rejects(loadSync("tasks", signal), /响应异常/);
  }
});

test("远程列表校验任务类型和计划, 未识别的预置动作仍可查看", async t => {
  const future = { ...preset, action: "future", local: false };
  let result: unknown = { tasks: [script, future] };
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/tasks/remote");
    assert.equal(init.method, "POST");
    assert.equal(init.body, "{}");
    assert.equal(init.signal, signal);
    return Response.json(result);
  });
  assert.deepEqual(await loadRemoteTasks(signal), result);
  for (const task of [null, { ...script, id: "" }, { ...script, revision: "a".repeat(64) }, { ...script, local: null },
    { ...script, interpreter: "unknown" }, { ...script, timeout: 1441 }, { ...script, code: "" }, { ...preset, code: "" },
    { ...preset, interpreter: "sh" }, { ...script, plans: [{ ...script.plans[0], enabled: true }] }]) {
    result = { tasks: [task] };
    await assert.rejects(loadRemoteTasks(signal), /响应异常/);
  }
  result = { tasks: [script, script] };
  await assert.rejects(loadRemoteTasks(signal), /响应异常/);
  await assert.rejects(restoreTask(future, timezone));
  await assert.rejects(restoreTask(preset, timezone));
});

test("恢复只携带核对过的 ID, 版本和时区, 保留服务器错误和过期状态", async t => {
  let result = Response.json({ id: script.id });
  const mock = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/tasks/restore");
    assert.equal(init.method, "POST");
    assert.equal(init.cache, "no-store");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { id: script.id, revision: script.revision, timezone });
    return result;
  });
  assert.deepEqual(await restoreTask(script, timezone), { id: script.id });
  result = Response.json({ id: preset.id });
  await assert.rejects(restoreTask(script, timezone), /响应异常/);
  result = Response.json({ error: "远程任务已变化" }, { status: 412 });
  await assert.rejects(restoreTask(script, timezone), { status: 412, message: "远程任务已变化" });
  result = new Response(null, { status: 401 });
  assert.equal(await restoreTask(script, timezone), null);
  assert.equal(mock.mock.callCount(), 4);
});
