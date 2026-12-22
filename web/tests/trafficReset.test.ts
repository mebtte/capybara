import { strict as assert } from "node:assert";
import { test } from "node:test";
import { SessionError } from "../src/api/session.ts";
import { loadResetRevision, loadTraffic, resetTraffic, transferRate } from "../src/api/traffic.ts";
import { periods, trafficCaption } from "../src/devices/trafficPeriods.ts";

const mac = "02:ab:cd:ef:00:01";
const revision = "c".repeat(32);

test("仅覆盖重置时间的统计范围显示重置时刻, 保留路由器本地时间", () => {
  const start = "2026-12-18T08:00:00+08:00";
  const normal = "按路由器时间每天 08:00 起算";
  assert.equal(trafficCaption({ start }, 4), normal);
  for (const [resetAt, first] of [
    ["2026-12-18T09:30:12+08:00", 0], ["2026-12-18T07:59:59+08:00", 1],
    ["2026-12-16T08:00:00+08:00", 1], ["2026-12-16T07:59:59+08:00", 2],
    ["2026-12-12T08:00:00+08:00", 2], ["2026-12-12T07:59:59+08:00", 3],
    ["2026-11-19T08:00:00+08:00", 3], ["2026-11-19T07:59:59+08:00", 4],
    ["2026-09-20T08:00:00+08:00", 4], ["2026-09-20T07:59:59+08:00", 5],
  ] as const) {
    for (const i of periods.keys()) {
      const expected = i < first ? normal : resetAt.slice(0, 19).replace("T", " ") + " 起算";
      assert.equal(trafficCaption({ start, resetAt }, i), expected);
    }
  }
});

test("提交目标设备 MAC, 重置版本和专用确认头, 重置成功需 204, 会话过期交给登录页", async t => {
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/traffic-reset");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    const headers = new Headers(init.headers);
    assert.equal(headers.get("X-Capybara-Request"), "1");
    assert.equal(headers.get("X-Capybara-Confirm"), "reset-device-traffic");
    assert.equal(headers.get("Content-Type"), "application/json");
    assert.deepEqual(JSON.parse(init.body as string), { mac, revision });
    return new Response(null, { status: 204 });
  });
  for (const invalid of ["", "00:00:00:00:00:00", "01:00:00:00:00:01", mac + "&all"]) {
    await assert.rejects(resetTraffic(invalid, revision), /MAC/);
  }
  await assert.rejects(resetTraffic(mac, "bad"), SessionError);
  assert.equal(api.mock.callCount(), 0);
  assert.equal(await resetTraffic(mac.toUpperCase(), revision), true);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await resetTraffic(mac, revision), null);
  api.mock.mockImplementation(() => new Response(null, { status: 200 }));
  await assert.rejects(resetTraffic(mac, revision), /无法确认重置结果/);
  assert.equal(api.mock.callCount(), 3);
});

test("重置弹窗独立读取基准, 过期时要求重新加载并保留现有统计", async t => {
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.method, "GET");
    assert.equal(url, "/api/session/traffic-reset?mac=" + encodeURIComponent(mac));
    return Response.json({ revision });
  });
  assert.equal(await loadResetRevision(mac), revision);
  api.mock.mockImplementation(() => Response.json({ revision: "" }));
  await assert.rejects(loadResetRevision(mac), SessionError);
  api.mock.mockImplementation(() => new Response(null, { status: 412, headers: { "X-Capybara-Reset-Changed": "1" } }));
  await assert.rejects(resetTraffic(mac, revision), /重置记录已变化.*再次确认/);
  assert.equal(api.mock.callCount(), 3);
});

test("当天计数损坏时 202 表示等待下一份有效样本, 保持单次提交", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 202 }));
  assert.equal(await resetTraffic(mac, revision), "pending");
  assert.equal(api.mock.callCount(), 1);
});

test("重置错误保留请求编号, 一次确认仅发出一次重置请求", async t => {
  const id = "abcd1234abcd1234";
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null));
  let sent = 0;
  for (const [status, description] of [
    [400, "MAC"], [403, "校验失败"], [409, "按天统计"], [412, "修复后请重新确认重置"], [424, "安装并启用"],
    [500, "保存重置记录失败"], [502, "启动 nlbwmon"], [503, "读取当天流量"],
    [507, "原统计已保留, 请稍后重试"],
  ] as const) {
    api.mock.mockImplementation(() => new Response("private", { status, headers: { "X-Request-ID": id } }));
    await assert.rejects(resetTraffic(mac, revision), error => error instanceof SessionError && error.status === status
      && error.message.includes(description) && error.message.includes(id) && !error.message.includes("private"));
    assert.equal(api.mock.callCount(), ++sent);
  }
  api.mock.mockImplementation(() => { throw new TypeError("network"); });
  await assert.rejects(resetTraffic(mac, revision), TypeError);
  assert.equal(api.mock.callCount(), ++sent);
});

test("读取统计使用独立 GET, 重置时间发生变化时重新采样速率", async t => {
  const start = "2026-12-18T08:00:00+08:00";
  const resetAt = "2026-12-18T09:10:11+08:00";
  const totals = Array.from({ length: 5 }, () => ({ upload: 123, download: 456 }));
  const api = t.mock.method(globalThis, "fetch", async (_: string, init: RequestInit) => {
    assert.equal(init.method, "GET");
    assert.equal(new Headers(init.headers).has("X-Capybara-Confirm"), false);
    return Response.json({ mac, start, resetAt, totals });
  });
  const current = await loadTraffic(mac);
  assert.ok(current);
  assert.equal(current.resetAt, resetAt);
  assert.equal(transferRate({ ...current, resetAt: undefined }, current, 2000), null);
  assert.equal(transferRate({ ...current, resetAt: start }, current, 2000), null);
  assert.deepEqual(transferRate(current, current, 2000), { upload: 0, download: 0 });
  api.mock.mockImplementation(() => Response.json({ mac, start, resetAt: "invalid", totals }));
  const invalid = await loadTraffic(mac);
  assert.ok(invalid);
  assert.equal(invalid.resetAt, undefined);
  assert.deepEqual(invalid.totals[0], totals[0]);
});
