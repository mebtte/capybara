import { strict as assert } from "node:assert";
import { test } from "node:test";
import { SessionError } from "../src/api/session.ts";
import { changeSync, changeWebDAV, loadSync, loadWebDAV, validAddress, type SyncPlan } from "../src/api/webdav.ts";

const revision = "a".repeat(32);
const settings = { revision, address: "https://nas.lan/dav/", username: "admin", hasPassword: true };
const status = { revision, configured: true, enabled: true, running: false, lastAt: 0, nextAt: 1800000000,
  timezone: "Asia/Shanghai", plan: { kind: "daily", time: "00:00", day: 0 } };
const signal = new AbortController().signal;

test("同步和备份独立提交周期, 校验频率, 时间和星期", async t => {
  const plans: SyncPlan[] = [
    { kind: "hour", time: "00:59", day: 0 }, { kind: "daily", time: "05:20", day: 0 },
    { kind: "week", time: "23:59", day: 6 }, { kind: "week", time: "01:00", day: 0 },
  ];
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    const expected = { action: "schedule", revision, plan: body.plan };
    assert.deepEqual(body, url.endsWith("/backup") ? expected : { ...expected, choices: {} });
    return Response.json({ ...status, plan: body.plan, enabled: false, nextAt: 0 });
  });
  const cmd = { action: "schedule", revision, choices: {} } as const;
  for (const resource of ["rules", "outlets", "hosts", "subscriptions", "tasks"] as const) {
    for (const plan of plans) assert.deepEqual((await changeSync(resource, { ...cmd, plan }))?.plan, plan);
  }
  for (const plan of [
    undefined, { ...plans[0], time: "01:05" }, { ...plans[1], day: 1 }, { ...plans[2], day: 7 },
    { ...plans[2], day: 0.5 }, { ...plans[1], time: "24:00" }, { ...plans[1], kind: "month" },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...status, plan }));
    await assert.rejects(loadSync("rules", signal), /响应异常/);
    await assert.rejects(changeSync("tasks", { ...cmd, plan: plan as SyncPlan }), { status: 400 });
  }
  await assert.rejects(changeSync("hosts", { ...cmd, action: "sync", plan: plans[0] }), { status: 400 });
});

test("代理同步校验地址版本, 全部节点, 单独节点和两类出口的独立顺序", async t => {
  const s = { id: "s" + "1".repeat(16), name: "订阅甲" };
  const g = { id: "g" + "2".repeat(16), name: "分组甲" };
  const sub = { ...s, addressRevision: revision, updateHours: 12, autoUpdate: true };
  const member = { subscription: s.id, subscriptionName: s.name, all: true };
  const group = { ...g, strategy: "fallback", members: [member] };
  const ordered = (first: typeof s, second: typeof s) => ({ local: { order: [first, second] }, remote: { order: [second, first] } });
  const entries = [
    { local: { proxySubscription: sub } },
    { remote: { proxyGroup: group }, local: { proxyGroup: { ...group, members: [{ subscription: s.id, subscriptionName: s.name, node: "节点" }] } } },
    ordered(s, { id: "s" + "3".repeat(16), name: "订阅乙" }),
    ordered(g, { id: "g" + "4".repeat(16), name: "分组乙" }),
  ];
  const conflicts = entries.map((entry, i) => ({ ...entry, id: String(i).repeat(32) }));
  const api = t.mock.method(globalThis, "fetch", async (url: string) => {
    assert.equal(url, "/api/session/proxy/outlets-sync");
    return Response.json({ ...status, conflicts });
  });
  assert.deepEqual((await loadSync("outlets", signal))?.conflicts, conflicts);
  api.mock.mockImplementation(() => Response.json({ ...status, conflicts }));
  await assert.rejects(loadSync("subscriptions", signal), /响应异常/);
  for (const bad of [
    { local: { proxySubscription: { ...sub, url: "https://user:secret@nas.lan" } } },
    { local: { proxySubscription: { ...sub, autoUpdate: false } } },
    { local: { proxySubscription: { ...sub, addressRevision: "" } } },
    { local: { proxyGroup: { ...group, members: [{ ...member, node: "重复" }] } } },
    { local: { proxyGroup: { ...group, members: [{ ...member, subscriptionName: "" }] } } },
    { remote: { proxyGroup: { ...group, strategy: "invalid" } } },
    ordered(s, g),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...status, conflicts: [{ id: revision, ...bad }] }));
    await assert.rejects(loadSync("outlets", signal), /响应异常/);
  }
});

test("订阅顺序冲突比较两端共同的 ID, 校验上次同步的子集和重复 ID", async t => {
  const a = { id: revision, name: "一" };
  const b = { id: "b".repeat(32), name: "二" };
  const c = { id: "c".repeat(32), name: "三" };
  const entry = { id: c.id, base: { order: [a] }, local: { order: [a, b] }, remote: { order: [b, a] } };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...status, conflicts: [entry] }));
  assert.deepEqual((await loadSync("subscriptions", signal))?.conflicts, [entry]);
  await assert.rejects(loadSync("hosts", signal), /响应异常/);
  for (const bad of [
    { remote: undefined }, { remote: { order: [a, c] } }, { remote: { order: [a, a] } },
    { base: { order: [c] } }, { local: { order: [a, null] } }, { local: { order: [a, { ...b, name: "" }] } },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...status, conflicts: [{ ...entry, ...bad }] }));
    await assert.rejects(loadSync("subscriptions", signal), /响应异常/);
  }
});

test("WebDAV 使用同源接口, 测试草稿和保存配置分别提交版本与凭据", async t => {
  for (const address of ["https://user:pass@nas.lan/", "ftp://nas.lan", "https://nas.lan/?token=1", "/dav", "https://nas.lan/#path"]) {
    assert.equal(validAddress(address), false);
  }
  for (const address of ["https://nas.lan", "http://192.168.1.3:8080/dav/", settings.address]) assert.ok(validAddress(address));
  const writes: unknown[] = [];
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/webdav");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    if (init.method === "POST") {
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      writes.push(JSON.parse(String(init.body)));
    } else {
      assert.equal(init.signal, signal);
      assert.equal(init.body, undefined);
    }
    return Response.json(settings);
  });
  assert.deepEqual(await loadWebDAV(signal), settings);
  const test = { action: "test", revision, username: "admin", password: "", address: settings.address } as const;
  const save = { ...test, action: "save", password: "new-value" } as const;
  assert.deepEqual(await changeWebDAV(test), settings);
  assert.deepEqual(await changeWebDAV(save), settings);
  await assert.rejects(changeWebDAV({ ...save, revision: "stale" }), SessionError);
  assert.deepEqual(writes, [test, save]);
  api.mock.mockImplementation(() => Response.json({ ...settings, password: "unexpected" }));
  await assert.rejects(loadWebDAV(), /响应异常/);
  api.mock.mockImplementation(() => Response.json({ error: "WebDAV 认证失败" }, { status: 422 }));
  await assert.rejects(changeWebDAV(test), /认证失败/);
});

test("分流规则和域名映射同步分别校验冲突记录, 只提交冲突选择和原版本", async t => {
  const rule = { value: "example.org", mode: "proxy", remark: "工作" };
  const host = { name: "home.lan", ip: "192.168.1.20" };
  const id = "b".repeat(32);
  const command = { action: "resolve", revision, choices: { [id]: "remote" } } as const;
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const hosts = url === "/api/session/hosts/sync";
    if (!hosts) assert.equal(url, "/api/session/proxy/rules-sync");
    if (init.method === "POST") {
      assert.deepEqual(JSON.parse(String(init.body)), command);
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      return Response.json({ ...status, running: true }, { status: 202 });
    }
    return Response.json({ ...status, conflicts: [{ id, remote: hosts ? host : rule }] });
  });
  assert.deepEqual((await loadSync("rules", signal))?.conflicts, [{ id, remote: rule }]);
  assert.deepEqual((await loadSync("hosts", signal))?.conflicts, [{ id, remote: host }]);
  for (const resource of ["rules", "hosts"] as const) assert.ok((await changeSync(resource, command))?.running);
  const conflict = { id, local: rule };
  for (const bad of [
    { cron: "unknown" }, { revision: "" }, { nextAt: -1 }, { running: 1 }, { conflicts: [conflict, conflict] },
    { conflicts: [{ id }] }, { conflicts: [{ id, remote: host }] }, { conflicts: [{ id, local: { ...rule, remark: [] } }] },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...status, ...bad }));
    await assert.rejects(loadSync("rules", signal), /响应异常/);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 412 }));
  await assert.rejects(changeSync("hosts", command), /已变化/);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadWebDAV(), null);
  assert.equal(await changeSync("rules", command), null);
  assert.equal(await loadSync("hosts", signal), null);
});
