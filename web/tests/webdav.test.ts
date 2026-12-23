import { strict as assert } from "node:assert";
import { test } from "node:test";
import { SessionError } from "../src/api/session.ts";
import { changeSync, changeWebDAV, loadSync, loadWebDAV, validAddress } from "../src/api/webdav.ts";

const revision = "a".repeat(32);
const settings = { revision, address: "https://nas.lan/dav/", username: "admin", hasPassword: true };
const status = { revision, configured: true, enabled: true, running: false, lastAt: 0, nextAt: 1800000000 };
const signal = new AbortController().signal;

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
