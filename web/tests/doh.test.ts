import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadDoh, loadDohSetup, setupDoh, setupError, testDoh, type DohCommand } from "../src/api/doh.ts";
import { presets, providerError, validProviders } from "../src/api/dohProviders.ts";
import { message, SessionError } from "../src/api/session.ts";

const provider = presets[0];
const command: DohCommand = {
  action: "install", revision: "a".repeat(32),
  config: { enabled: true, strategy: "auto", fallback: true, providers: [provider] },
};
const snapshot = { revision: command.revision, state: "running", config: command.config };
const result = { latencyMs: 24, reason: "" };

test("预设服务商均可选, 支持额外的自定义服务商和 IPv6 引导地址", () => {
  assert.deepEqual(presets.map(p => p.name), ["阿里 DNS", "腾讯 DNSPod", "360 安全 DNS", "Cloudflare", "Google", "Quad9", "AdGuard DNS"]);
  assert.equal(new Set(presets.map(p => p.url)).size, presets.length);
  const custom = { name: "自定义", url: "https://example.com/dns-query", bootstrap: ["2606:4700:4700::1111"] };
  assert.ok(validProviders([...presets, custom]));
  assert.equal(validProviders([]), false);
  assert.equal(validProviders([...presets, custom, { ...custom, name: "九", url: "https://example.com/dns" }]), false);
  assert.ok(providerError({ ...custom, name: provider.name }, [provider]));
  assert.ok(providerError({ ...custom, url: provider.url }, [provider]));
});

test("代理服务商可省略引导地址, 直连继续校验地址, 测试和保存保留独立的出口 ID", async t => {
  const custom = { name: "海外", url: "https://resolver.example/dns-query", target: "s0123456789abcdef", bootstrap: [] };
  const providers = [provider, { ...presets[3], target: "gfedcba9876543210" }, custom];
  assert.ok(validProviders(providers));
  assert.ok(validProviders([{ ...provider, target: "" }]));
  assert.equal(validProviders([{ ...custom, target: "" }]), false);
  assert.equal(validProviders([{ ...custom, bootstrap: ["127.0.0.1"] }]), false);
  assert.equal(validProviders([provider, { ...provider, name: "另一个", target: custom.target }]), false);
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, options: RequestInit) => {
    sent.push(JSON.parse(String(options.body)));
    if (path.endsWith("/test")) return Response.json({ results: [result, result, { reason: "proxy", latencyMs: 0 }] });
    return Response.json({ state: "failed", reason: "proxy" }, { status: 202 });
  });
  const save = { ...command, config: { ...command.config, providers } };
  assert.equal((await testDoh({ providers }))?.[2].reason, "proxy");
  assert.equal((await setupDoh(save))?.reason, "proxy");
  assert.match(setupError("proxy"), /代理出口/);
  assert.deepEqual(sent, [{ providers }, save]);
});

test("提交和测试在发出请求前核对地址, 引导 IP, 服务商唯一性和版本", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(null));
  for (const patch of [
    { name: "" }, { name: "a".repeat(41) }, { url: "http://example.com" }, { url: "https://me:pass@example.com" },
    { url: "https://example.com/#token" }, { url: "https://127.0.0.1/" }, { url: "https://server" },
    { bootstrap: [] }, { bootstrap: ["192.168.1.1"] }, { bootstrap: ["::1"] }, { bootstrap: ["fe80::1"] },
    { bootstrap: ["1.1.1.1", "1.1.1.1"] },
    { target: "http://127.0.0.1/" }, { target: "s01" }, { target: "h0123456789abcdef" },
    { target: "g0123456789abcdeZ" }, { target: "DIRECT" }, { target: 1 }, { target: null },
  ]) {
    const providers = [{ ...provider, ...patch }];
    await assert.rejects(testDoh({ providers }), SessionError);
    await assert.rejects(setupDoh({ ...command, config: { ...command.config, providers } }), SessionError);
  }
  await assert.rejects(testDoh({ providers: [provider], domain: "example.com/path" }), SessionError);
  await assert.rejects(setupDoh({ ...command, revision: "" }), SessionError);
  assert.equal(api.mock.callCount(), 0);
});

test("同源操作提交显式回退选项, 请求版本和测试域名, 安装后轮询进度", async t => {
  const sent: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (path: string, options: RequestInit) => {
    assert.equal(options.mode, "same-origin");
    assert.equal(options.cache, "no-store");
    assert.equal(options.redirect, "error");
    if (options.method === "GET") {
      if (path === "/api/session/doh") return Response.json(snapshot);
      assert.equal(path, "/api/session/doh/setup");
      return Response.json({ state: "success", reason: "" });
    }
    assert.equal(options.method, "POST");
    assert.equal(new Headers(options.headers).get("X-Capybara-Request"), "1");
    sent.push(JSON.parse(String(options.body)));
    if (path === "/api/session/doh/test") return Response.json({ results: [result] });
    assert.equal(path, "/api/session/doh/setup");
    return Response.json({ state: "running", reason: "" }, { status: 202 });
  });
  assert.deepEqual(await loadDoh(), snapshot);
  const query = { providers: [provider], domain: "example.com" };
  assert.deepEqual(await testDoh(query), [result]);
  assert.equal((await setupDoh(command))?.state, "running");
  assert.equal((await loadDohSetup())?.state, "success");
  const strict = { ...command, config: { ...command.config, fallback: false } };
  await setupDoh(strict);
  assert.deepEqual(sent, [query, command, strict]);
});

test("按服务商核对结果数量和故障类型, 响应异常或会话过期时只展示本地提示", async t => {
  const health = { checkedAt: 123, changedAt: 120, results: [{ ...result, queries: 10, errors: 2 }] };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...snapshot, health }));
  assert.deepEqual((await loadDoh())?.health, health);
  for (const results of [[], [result, result], [{ ...result, reason: "detail" }], [{ ...result, latencyMs: -1 }]]) {
    api.mock.mockImplementation(async () => Response.json({ ...snapshot, health: { ...health, results }, results }));
    await assert.rejects(loadDoh(), error => !message(error).includes("detail") && error instanceof SessionError);
    await assert.rejects(testDoh({ providers: [provider] }), SessionError);
  }
  api.mock.mockImplementation(async () => Response.json({ state: "failed", reason: "detail" }));
  await assert.rejects(loadDohSetup(), SessionError);
  assert.match(setupError("install", "0123456789abcdef"), /安装失败.*0123456789abcdef/);
  api.mock.mockImplementation(async () => new Response(null, { status: 401 }));
  assert.equal(await loadDoh(), null);
  assert.equal(await loadDohSetup(), null);
  assert.equal(await setupDoh(command), null);
  assert.equal(await testDoh({ providers: [provider] }), null);
});

test("统计组件更新标记兼容旧响应, 仅接受布尔值", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(snapshot));
  assert.equal((await loadDoh())?.statsUpdate, undefined);
  for (const statsUpdate of [true, false]) {
    api.mock.mockImplementation(async () => Response.json({ ...snapshot, statsUpdate }));
    assert.equal((await loadDoh())?.statsUpdate, statsUpdate);
  }
  api.mock.mockImplementation(async () => Response.json({ ...snapshot, statsUpdate: "true" }));
  await assert.rejects(loadDoh(), SessionError);
});
