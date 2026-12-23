import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadRecovery, retryRecovery } from "../src/api/recovery.ts";
import { SessionError } from "../src/api/session.ts";
import { migrationHint } from "../src/settings/migrationHint.ts";

const revision = "a".repeat(32);
const pending = { id: "timezone", state: "waiting" };
const signal = new AbortController().signal;

test("恢复状态和手动重试使用同源接口, 提交指定任务和原版本", async t => {
  const snapshot = { revision, tasks: [
    pending, { id: "wifi", state: "blocked" }, { id: "limits", state: "running" }, { id: "proxy", state: "waiting" },
    ...["reboot", "tasks", "archive", "update", "installation", "device-hostname", "device-ip", "device-cleanup", "rules-sync", "dns-rules"].map(id => ({ id, state: "waiting" })),
  ] };
  const done = { revision: "b".repeat(32), tasks: [] };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/recovery");
    assert.equal(init.signal, signal);
    assert.equal(init.mode, "same-origin");
    if (init.method === "GET") {
      assert.equal(init.body, undefined);
      return Response.json(snapshot);
    }
    assert.equal(init.method, "POST");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { id: "timezone", expected: revision });
    return Response.json(done, { status: 202 });
  });
  assert.deepEqual(await loadRecovery(signal), snapshot);
  await assert.rejects(retryRecovery("timezone", "stale", signal), SessionError);
  await assert.rejects(retryRecovery("unknown" as "timezone", revision, signal), SessionError);
  assert.deepEqual(await retryRecovery("timezone", revision, signal), done);
  assert.equal(api.mock.callCount(), 2);
});

test("安装目录迁移支持旧版状态和新增原因码, 仅在暂停时接收核对路径", async t => {
  const task = { id: "installation", state: "blocked" };
  const conflict = { ...task, reason: "migration_script_content", path: "/etc/init.d/capybara" };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ revision, tasks: [task] }));
  for (const current of [task, conflict, { ...task, reason: "migration_future" }]) {
    api.mock.mockImplementation(() => Response.json({ revision, tasks: [current] }));
    assert.deepEqual((await loadRecovery(signal))?.tasks, [current]);
  }
  assert.equal(migrationHint("migration_future"), migrationHint());
  assert.match(migrationHint("migration_data"), /\/etc\/capybara.*\/opt\/capybara\/data/);
  assert.match(migrationHint("migration_occupied", "/opt/capybara/data"), /同时存在.*备份两处数据/);
  assert.match(migrationHint("migration_occupied", "/opt/capybara/capybara"), /\/opt\/capybara\/capybara 已被占用/);
  assert.match(migrationHint("migration_filesystem", "/usr/bin/capybara"), /\/usr\/bin\/capybara.*同一文件系统/);
  assert.match(migrationHint("migration_exchange"), /原子交换/);
  for (const invalid of [
    { state: "running" }, { id: "wifi" }, { reason: 1 }, { path: null },
    { path: "etc/capybara" }, { path: "/etc/../opt" }, { path: "/etc/capybara\nerror" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ revision, tasks: [{ ...conflict, ...invalid }] }));
    await assert.rejects(loadRecovery(signal), /恢复状态响应异常/);
  }
});

test("恢复状态要求有效版本和完整的任务列表, 识别登录过期、任务冲突及系统忙", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadRecovery(signal), null);
  assert.equal(await retryRecovery("wifi", revision, signal), null);
  for (const data of [
    null, { revision: "bad", tasks: [] }, { revision }, { revision, tasks: null },
    ...[[null], [pending, pending], [{ ...pending, state: "done" }],
      [{ ...pending, id: "invalid" }]].map(tasks => ({ revision, tasks })),
  ]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(loadRecovery(signal), /恢复状态响应异常/);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 412 }));
  await assert.rejects(retryRecovery("archive", revision, signal), /恢复状态已变化/);
  api.mock.mockImplementation(() => new Response(null, { status: 503 }));
  await assert.rejects(retryRecovery("reboot", revision, signal), /系统繁忙/);
});
