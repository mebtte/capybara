import { strict as assert } from "node:assert";
import { test } from "node:test";
import { normalizeRule, ruleError, subscriptionConfig, validRule, validRules, validSubscription } from "../src/api/dnsConfig.ts";
import { changeDnsRules, loadDnsRules, lookupDnsRule } from "../src/api/dnsRules.ts";
import { SessionError } from "../src/api/session.ts";
import { loadSync } from "../src/api/webdav.ts";
import { dnsState, feed, mapped, preset } from "./dnsFixture.ts";

const nas = mapped("nas.home", "192.168.1.10", "2001:db8::10");
const block = { ...nas, action: "block" as const, match: "suffix" as const, ipv4: "", ipv6: "" };
const state = dnsState([nas, block]);
const signal = new AbortController().signal;

test("域名规则规范化双栈地址, 拦截与放行清除残留 IP, 同域不同匹配范围可并存", () => {
  assert.deepEqual(normalizeRule({ ...nas, name: " NAS.Home. ", ipv6: "2001:0DB8::10" }), nas);
  assert.deepEqual(normalizeRule({ ...nas, action: "block", match: "suffix" }), block);
  assert.ok(validRules([nas, block, { ...block, action: "allow", match: "subdomains" }]));
  assert.ok(!validRules([nas, { ...nas, name: "NAS.home." }]));
  assert.match(ruleError({ ...nas, action: "allow" }, [nas]), /相同匹配方式/);
  for (const row of [
    { ...block, ipv4: nas.ipv4 }, { ...block, remark: "字".repeat(129) }, { ...block, match: "wildcard" },
    { ...nas, ipv4: nas.ipv6 }, { ...nas, ipv6: nas.ipv4 }, { ...nas, ipv4: "", ipv6: "" }, { ...nas, name: "*.home" },
  ]) assert.equal(validRule(row as typeof nas), false);
});

test("域名订阅支持代理出口和多种更新周期, 写配置剥离下载状态", () => {
  const target = "g0123456789abcdef";
  for (const format of ["auto", "hosts", "domains", "dnsmasq", "adguard"] as const) {
    for (const updateHours of [0, 1, 12, 24] as const) assert.ok(validSubscription({ ...feed, format, target, updateHours }));
    assert.equal(validSubscription({ ...feed, format, action: "map" }), ["auto", "dnsmasq", "hosts"].includes(format));
  }
  for (const url of ["https://name:pass@example.com", "https://example.com/#x", "file:///tmp/hosts", "//example.com"]) {
    assert.equal(validSubscription({ ...feed, url }), false);
  }
  const status = { ...feed, count: 18, ignored: 2, updatedAt: 1, error: "超时" };
  assert.deepEqual(subscriptionConfig(status), { ...feed, preset: false, target: "" });
});

test("域名规则和订阅按各自版本提交到同源接口, 查询匹配来源, 校验更新结果", async t => {
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(init.mode, "same-origin");
    if (url.includes("?")) {
      assert.equal(url, "/api/session/dns-rules/lookup?name=ads.example.org");
      return Response.json({ name: "example.org", source: preset.name, action: "block", ipv4: "", ipv6: "" });
    }
    assert.equal(url, "/api/session/dns-rules");
    if (init.method === "POST") {
      const body = JSON.parse(String(init.body));
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      assert.equal(body.revision, body.action === "rules" ? state.revision : state.subscriptionsRevision);
    }
    return Response.json(state);
  });
  assert.deepEqual(await loadDnsRules(signal), state);
  assert.deepEqual(await changeDnsRules({ action: "rules", revision: state.revision, rules: state.rules }), state);
  assert.deepEqual(await changeDnsRules({ action: "save", revision: state.subscriptionsRevision, subscription: feed }), state);
  assert.deepEqual(await changeDnsRules({ action: "update", revision: state.subscriptionsRevision, id: "" }), state);
  assert.equal((await lookupDnsRule(" Ads.Example.Org. "))?.source, preset.name);
  await assert.rejects(changeDnsRules({ action: "rules", revision: "stale", rules: [] }), SessionError);
  await assert.rejects(changeDnsRules({ action: "delete", revision: state.subscriptionsRevision, id: "" }), SessionError);
  await assert.rejects(lookupDnsRule("bad/path"), SessionError);
  assert.equal(api.mock.callCount(), 5);
  api.mock.mockImplementation(() => Response.json({ error: "订阅已变化" }, { status: 412 }));
  await assert.rejects(changeDnsRules({ action: "delete", revision: state.subscriptionsRevision, id: feed.id }), /订阅已变化/);
  api.mock.mockImplementation(() => Response.json({ ...state, subscriptions: [{ ...feed, ignored: -1 }] }));
  await assert.rejects(loadDnsRules(), /响应异常/);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadDnsRules(), null);
});

test("订阅排序核对分组版本, 请求仅含分组与稳定 ID 序列", async t => {
  const customRevision = "4".repeat(32), presetRevision = "5".repeat(32);
  const sorted = { ...state, customRevision, presetRevision };
  const command = { action: "reorder" as const, revision: presetRevision, preset: true, ids: ["adrules", "anti-ad"] };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/dns-rules");
    assert.deepEqual(JSON.parse(String(init.body)), command);
    return Response.json(sorted);
  });
  assert.deepEqual(await changeDnsRules(command), sorted);
  for (const ids of [[], [""], ["anti-ad", "anti-ad"]]) await assert.rejects(changeDnsRules({ ...command, ids }), SessionError);
  assert.equal(api.mock.callCount(), 1);
  for (const key of ["customRevision", "presetRevision"]) {
    api.mock.mockImplementation(() => Response.json({ ...sorted, [key]: "stale" }));
    await assert.rejects(loadDnsRules(), /响应异常/);
  }
});

test("WebDAV 支持域名规则冲突与自定义订阅冲突, 拒绝同步预置订阅和本地出口", async t => {
  const status = { revision: state.revision, configured: true, enabled: true, running: false, lastAt: 1, nextAt: 2,
    plan: { kind: "daily", time: "00:03", day: 0 } };
  const id = "c".repeat(32);
  const reply = (local: unknown) => Response.json({ ...status, conflicts: [{ id, local }] });
  const api = t.mock.method(globalThis, "fetch", async (url: string) => {
    if (url === "/api/session/hosts/sync") return reply({ dnsRule: block });
    assert.equal(url, "/api/session/dns-subscriptions/sync");
    return reply({ subscription: feed });
  });
  assert.deepEqual((await loadSync("hosts", signal))?.conflicts?.[0].local, { dnsRule: block });
  assert.deepEqual((await loadSync("subscriptions", signal))?.conflicts?.[0].local, { subscription: feed });
  for (const subscription of [preset, { ...feed, target: "g0123456789abcdef" }]) {
    api.mock.mockImplementation(() => reply({ subscription }));
    await assert.rejects(loadSync("subscriptions", signal), /响应异常/);
  }
});

test("短暂持锁时重读订阅状态, 写入只提交九项配置, 手动更新频率为零", async t => {
  const sub = { ...feed, id: "", updateHours: 0 as const };
  const saved = { ...sub, count: 25, error: "上次更新失败", pending: true };
  let reads = 0;
  const api = t.mock.method(globalThis, "fetch", async (_path: string, init: RequestInit) => {
    if (init.method === "POST") {
      assert.deepEqual(JSON.parse(String(init.body)), { action: "save", revision: state.subscriptionsRevision, subscription: sub });
      return new Response(null, { status: 423 });
    }
    if (++reads === 1) return new Response(null, { status: 423 });
    return Response.json({ ...state, running: true });
  });
  assert.equal((await loadDnsRules())?.running, true);
  await assert.rejects(changeDnsRules({ action: "save", revision: state.subscriptionsRevision, subscription: saved }), /正在更新/);
  assert.equal(api.mock.callCount(), 3);
});
