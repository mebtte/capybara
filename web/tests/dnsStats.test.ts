import { strict as assert } from "node:assert";
import { test } from "node:test";
import { dnsStats, periods, type Period } from "../src/api/dnsStats.ts";
import { SessionError } from "../src/api/session.ts";
import { dohMetrics, format, ruleMetrics, scale, summary } from "../src/dnsStats/metrics.ts";
import { dnsReport } from "./dnsStatsFixture.ts";

test("DNS 统计按时段请求, 空计数补零, 关闭增强统计时清空排行榜", async t => {
  const gets: string[] = [];
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    const range = url.split("=")[1] as Period;
    const report = dnsReport(range, true);
    assert.equal(url, "/api/session/dns-stats?range=" + range);
    assert.equal(init.mode, "same-origin");
    if (init.method === "POST") {
      assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
      assert.deepEqual(JSON.parse(String(init.body)), { revision: report.revision, enhanced: false });
      report.enhanced = false;
    } else gets.push(range);
    return Response.json(report, { status: 200 });
  });
  for (const p of Object.keys(periods) as Period[]) {
    const result = await dnsStats(p, t.signal);
    assert.equal(result?.points.length, periods[p].size);
    assert.equal(result?.devices.length, 20);
  }
  assert.deepEqual(gets, ["1h", "24h", "7d", "30d"]);
  const result = await dnsStats("1h", t.signal, { revision: dnsReport().revision, enhanced: false });
  assert.deepEqual(result?.domains, []);
  assert.deepEqual(result?.devices, []);
  await assert.rejects(dnsStats("24h", t.signal, { revision: "stale", enhanced: true }), SessionError);
  await assert.rejects(dnsStats("all" as Period, t.signal), SessionError);
  assert.equal(api.mock.callCount(), 5);
  const empty = dnsReport("1h");
  const points = empty.points.map(({ at }) => ({ at, rules: false, doh: false, upstream: false }));
  api.mock.mockImplementation(() => Response.json({ ...empty, points }));
  assert.equal((await dnsStats("1h", t.signal))?.points[0].queries, 0);
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await dnsStats("1h", t.signal), null);
  api.mock.mockImplementation(() => new Response(null, { status: 412 }));
  await assert.rejects(dnsStats("1h", t.signal, { revision: empty.revision, enhanced: true }), /另一端/);
});

test("拒绝时段错配, 采样缺号, 非法计数和超长排行", async t => {
  const original = dnsReport("1h", true);
  const invalid = [
    { revision: "" }, { since: -1 }, { step: 300 }, { hits: { ad: -1 } }, { points: [] },
    { domains: [...original.domains, original.domains[0]] }, { devices: [{ name: "a", count: -1 }] },
    ...[{ at: original.points[0].at - 1 }, { blocked: 1e7 }, { checks: 1, healthy: 3 }, { rules: 1 }, { latencyCount: -1 }]
      .map(p => ({ points: [{ ...original.points[0], ...p }, ...original.points.slice(1)] })),
  ];
  const api = t.mock.method(globalThis, "fetch");
  for (const change of invalid) {
    api.mock.mockImplementation(() => Response.json({ ...original, ...change }));
    await assert.rejects(dnsStats("1h", t.signal), /响应异常/);
  }
});

test("可用率, 拦截率和成功探测延迟按采样总数计算, 缺失数据区别于真实零值", () => {
  const row = dnsReport("1h").points[0];
  const { coverage, total } = summary([
    { ...row, queries: 100, blocked: 50, checks: 1, healthy: 0, latencyMs: 45, latencyCount: 1, upstream: false },
    { ...row, queries: 900, blocked: 10, checks: 9, healthy: 8, latencyMs: 135, latencyCount: 9, requests: 0 },
    { ...row, queries: 3, blocked: 1, doh: false, rules: false, upstream: false },
  ]);
  assert.deepEqual(coverage, { rules: 2, doh: 2, upstream: 1 });
  assert.deepEqual(ruleMetrics.map(m => m.value(total)), [1000, 60, 6]);
  assert.equal(dohMetrics[0].value(total), 0);
  assert.equal(dohMetrics[2].value(total), 80);
  assert.equal(dohMetrics[3].value(total), 18);
  assert.equal(format(dohMetrics[3].value(summary([]).total), "ms"), "—");
  assert.equal(format(0, "次"), "0 次");
  assert.equal(format(187, "秒"), "3 分 7 秒");
  assert.deepEqual(scale(0, "%"), [100, 75, 50, 25, 0]);
  for (const n of [0, 1, 6, 50, 101, 4e6]) assert.ok(scale(n, "次")[0] >= n);
});
