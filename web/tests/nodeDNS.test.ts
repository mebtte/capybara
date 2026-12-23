import { strict as assert } from "node:assert";
import { test } from "node:test";
import { presets } from "../src/api/dohProviders.ts";
import { changeProxy, loadProxy } from "../src/api/proxy.ts";
import { SessionError } from "../src/api/session.ts";
import { proxyState } from "./proxyFixture.ts";

test("独立 DNS 校验策略、版本和直连服务商, 保留显式回退和顺序", async t => {
  const state = proxyState();
  const dns = state.nodeDNS!;
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  for (const strategy of ["auto", "ordered", "parallel"] as const) {
    const command = { ...dns, action: "node-dns" as const, enabled: true, strategy, providers: presets.slice(0, 3).reverse() };
    await changeProxy(command);
    const [url, init] = api.mock.calls.at(-1)!.arguments;
    assert.equal(url, "/api/session/proxy");
    assert.equal(init.mode, "same-origin");
    assert.deepEqual(JSON.parse(init.body), command);
  }
  for (const patch of [
    { enabled: undefined }, { fallback: null }, { revision: "" }, { strategy: "random" }, { providers: [] },
    { providers: [presets[0], presets[0]] }, { providers: [{ ...presets[1], bootstrap: [] }] },
    { providers: [{ ...presets[1], target: "g0123456789abcdef" }] }, { providers: [{ ...presets[1], target: "" }] },
  ]) {
    const nodeDNS = { ...dns, ...patch };
    api.mock.mockImplementation(async () => Response.json({ ...state, nodeDNS }));
    await assert.rejects(loadProxy(), SessionError);
    const reads = api.mock.callCount();
    await assert.rejects(changeProxy({ ...nodeDNS, action: "node-dns" }), SessionError);
    assert.equal(api.mock.callCount(), reads);
  }
});

test("兼容旧代理状态, 核对独立 DNS 的最近解析结果", async t => {
  const state = proxyState();
  const nodeDNS = state.nodeDNS!;
  delete state.nodeDNS;
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(state));
  assert.deepEqual(await loadProxy(), state);
  for (const lastResult of ["doh", "wan", "failed"] as const) {
    state.nodeDNS = { ...nodeDNS, enabled: true, lastResult };
    assert.equal((await loadProxy())?.nodeDNS?.lastResult, lastResult);
  }
  api.mock.mockImplementation(async () => Response.json({ ...state, nodeDNS: { ...nodeDNS, lastResult: "unknown" } }));
  await assert.rejects(loadProxy(), SessionError);
});
