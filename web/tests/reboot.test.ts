import { strict as assert } from "node:assert";
import { test } from "node:test";
import { rebootNow } from "../src/api/reboot.ts";
import { message, SessionError } from "../src/api/session.ts";

test("立即重启用独立 POST 提交, 与定时计划隔离", async t => {
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/reboot");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.equal(init.body, undefined);
    return new Response(null, { status: 202 });
  });
  assert.equal(await rebootNow(), true);
  assert.equal(api.mock.callCount(), 1);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await rebootNow(), null);
  api.mock.mockImplementation(() => new Response(null, { status: 429 }));
  await assert.rejects(rebootNow(), /已收到重启请求/);
  api.mock.mockImplementation(() => new Response(null, { status: 503 }));
  await assert.rejects(rebootNow(), /重启请求失败/);
});

test("立即重启遇到系统忙时提示稍后重试, 再次确认后才发送新请求", async t => {
  const id = "abcd1234abcd1234";
  const api = t.mock.method(globalThis, "fetch", async () =>
    new Response(null, { status: 423, headers: { "X-Request-ID": id } }));
  await assert.rejects(rebootNow(), (error: unknown) => {
    assert.ok(error instanceof SessionError);
    assert.equal(error.status, 423);
    assert.equal(message(error), `系统忙, 请稍后重试. (请求编号 ${id})`);
    return true;
  });
  assert.equal(api.mock.callCount(), 1);
  api.mock.mockImplementation(async () => new Response(null, { status: 202 }));
  assert.equal(await rebootNow(), true);
  assert.equal(api.mock.callCount(), 2);
});

test("重启请求断线时只发送一次", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => { throw new TypeError("offline"); });
  await assert.rejects(rebootNow(), TypeError);
  assert.equal(api.mock.callCount(), 1);
});

test("重启预设只提交当前任务及版本, 冲突后等待重新确认", async t => {
  const task = { id: "a".repeat(32), revision: "b".repeat(64), name: "周末重启" };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/tasks/reboot");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { id: task.id, revision: task.revision });
    return new Response(null, { status: 412 });
  });
  await assert.rejects(rebootNow(task), /任务已变更/);
  assert.equal(api.mock.callCount(), 1);
});
