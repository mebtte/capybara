import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadLogs, setDebug, type LogEntry } from "../src/api/logs.ts";
import { message, SessionError } from "../src/api/session.ts";
import { allLogs, debugRemaining, filterLogs, logLines } from "../src/logs/entries.ts";

const endpoint = "/api/session/logs";
const state = { serverTime: "2026-12-18T10:00:00Z", debugUntil: null };
const debug = { ...state, debugUntil: "2026-12-18T10:30:00Z" };
const entry: LogEntry = {
  time: "2026-12-18T09:55:13.255836543Z", level: "ERROR", module: "wifi", action: "wifi.reload",
  result: "failed", message: "重载无线配置失败, 操作超时", requestId: "1234abcd567890de",
  reason: "timeout", durationMs: 6000, status: 503, exitCode: -1,
};

test("读取日志使用可取消的同源 GET, 保留最近 200 条, 同时刻遵循服务端顺序", async t => {
  const { signal } = new AbortController();
  const entries = Array.from({ length: 201 }, (_, i) => ({
    ...entry, time: new Date(Date.parse(entry.time) + i * 1000).toISOString(), count: i + 1,
  }));
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, endpoint);
    assert.equal(init.signal, signal);
    assert.equal(init.method, "GET");
    assert.equal(init.cache, "no-store");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    return Response.json({ ...state, entries });
  });
  const logs = await loadLogs(signal);
  assert.deepEqual(logs?.entries, entries.reverse().slice(0, 200));
  const tied = [entry, { ...entry, action: "wifi.edit" }];
  api.mock.mockImplementation(() => Response.json({ ...state, entries: tied }));
  assert.deepEqual((await loadLogs())?.entries, tied);
  api.mock.mockImplementation(() => Response.json({ ...state, entries: [] }));
  assert.deepEqual((await loadLogs())?.entries, []);
});

test("代理日志和其他模块一起加载, 支持按模块筛选并导出", async t => {
  const proxy: LogEntry = {
    time: entry.time, level: "ERROR", module: "proxy", action: "proxy.task",
    result: "failed", message: "代理后台操作失败",
  };
  t.mock.method(globalThis, "fetch", async () => Response.json({ ...state, entries: [entry, proxy] }));
  const logs = await loadLogs();
  assert.ok(logs);
  assert.deepEqual(logs.entries, [entry, proxy]);
  const filtered = filterLogs(logs.entries, { ...allLogs, module: "proxy" });
  assert.deepEqual(filtered, [proxy]);
  assert.equal(logLines(filtered), JSON.stringify(proxy));
});

test("调试开关固定为同源 PUT, 倒计时取服务器差值并按秒向上取整", async t => {
  const api = t.mock.method(globalThis, "fetch", async (path: string, init: RequestInit) => {
    assert.equal(path, endpoint);
    assert.equal(init.method, "PUT");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { debug: true, expectedDebugUntil: null });
    return Response.json(debug);
  });
  assert.deepEqual(await setDebug(true, null), debug);
  assert.equal(debugRemaining(debug, 0), 1800);
  assert.equal(debugRemaining(debug, 1_799_999), 1);
  assert.equal(debugRemaining(debug, 1_800_000), 0);
  assert.equal(debugRemaining(debug, 1_800_001), 0);
  const until = "2026-12-18T10:30:00.123456789Z";
  api.mock.mockImplementation((_path: string, init: RequestInit) => {
    assert.deepEqual(JSON.parse(String(init.body)), { debug: false, expectedDebugUntil: until });
    return Response.json(state);
  });
  assert.deepEqual(await setDebug(false, until), state);
  assert.equal(debugRemaining(state, 0), 0);
  await assert.rejects(setDebug("true" as unknown as boolean, null), SessionError);
  for (const invalid of [undefined, true, "", "2026-02-30T10:30:00Z"]) {
    await assert.rejects(setDebug(true, invalid as string), err => err instanceof SessionError && err.status === 400);
  }
  assert.equal(api.mock.callCount(), 2);
});

test("调试时段已变化时提示重新确认, 保留请求编号且每次只写一次", async t => {
  const api = t.mock.method(globalThis, "fetch", async () =>
    new Response("private", { status: 412, headers: { "X-Request-ID": entry.requestId! } }));
  await assert.rejects(setDebug(false, debug.debugUntil), err => err instanceof SessionError && err.status === 412 &&
    /调试日志状态已变化.*再次确认/.test(message(err)) && message(err).includes(entry.requestId!) && !message(err).includes("private"));
  assert.equal(api.mock.callCount(), 1);
});

test("同时按模块、级别和关键词过滤, 支持请求编号、中文模块名、错误原因及大小写", () => {
  const other: LogEntry = { ...entry, level: "INFO", module: "system", action: "system.hostname",
    message: "修改设备名成功", result: "success", reason: undefined, status: 200, requestId: "0000000000000000" };
  const rows = [entry, other];
  assert.deepEqual(filterLogs(rows, allLogs), rows);
  assert.deepEqual(filterLogs(rows, { ...allLogs, search: " 系统 " }), [other]);
  assert.deepEqual(filterLogs(rows, { ...allLogs, search: "TIMEOUT" }), [entry]);
  assert.deepEqual(filterLogs(rows, { level: "ERROR", module: "wifi", search: " 1234ABCD567890DE " }), [entry]);
  assert.deepEqual(filterLogs(rows, { ...allLogs, level: "INFO", search: "重载" }), []);
  assert.deepEqual(filterLogs(rows, { ...allLogs, module: "wifi", search: "设备名" }), []);
});

test("展示、复制和导出共用公开字段, 丢弃额外字段并保留零耗时", async t => {
  const records = [entry, { ...entry, durationMs: 0, sizeBytes: 0, version: "开发版" }];
  t.mock.method(globalThis, "fetch", async () => Response.json({
    ...debug, password: "private", entries: records.map(row => ({ ...row, cookie: "private", stdout: "private" })),
  }));
  const result = (await loadLogs())!;
  assert.deepEqual(result, { ...debug, entries: records });
  assert.equal(logLines([result.entries[0]]), JSON.stringify(entry));
  assert.deepEqual(logLines(result.entries).split("\n").map(line => JSON.parse(line)), records);
  assert.equal(filterLogs(result.entries, { ...allLogs, search: "private" }).length, 0);
});

test("过期会话返回空值, 错误只使用本地文案和合法请求编号", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadLogs(), null);
  assert.equal(await setDebug(false, debug.debugUntil), null);
  api.mock.mockImplementation(() => new Response("private", { status: 503, headers: { "X-Request-ID": entry.requestId! } }));
  for (const call of [loadLogs(), setDebug(true, null)]) {
    await assert.rejects(call, err => err instanceof SessionError && err.status === 503 &&
      message(err).includes(entry.requestId!) && !message(err).includes("private"));
  }
});

test("校验时区、调试状态、请求编号、级别和字段类型", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response("invalid"));
  await assert.rejects(loadLogs(), SessionError);
  for (const data of [null, {}, { ...state, serverTime: "invalid" }, { ...state, debugUntil: "2026-02-30T10:50:00Z" }]) {
    api.mock.mockImplementation(() => Response.json(data));
    await assert.rejects(setDebug(false, debug.debugUntil), SessionError);
  }
  for (const row of [null, {}, ...[
    { module: "constructor" }, { level: "FATAL" }, { message: "x\ny" }, { requestId: "123" }, { durationMs: -1 },
    { time: "invalid" }, { version: ["1.2.3"] }, { status: 900 }, { exitCode: -2 }, { sizeBytes: "12" }, { action: "devices.list" },
  ].map(change => ({ ...entry, ...change }))]) {
    api.mock.mockImplementation(() => Response.json({ ...state, entries: [row] }));
    await assert.rejects(loadLogs(), e => e instanceof SessionError && e.status === 0);
  }
});
