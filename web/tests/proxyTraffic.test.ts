import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadProxyTraffic } from "../src/api/proxyTraffic.ts";
import { drill, percentage, ranked, readSelection, selectedUsage, total, trafficLink, trafficParams } from "../src/proxy/traffic/selection.ts";
import { proxyReport, source, subscription } from "./proxyTrafficFixture.ts";

test("代理流量默认近 7 天, 双向筛选和浏览器返回保留时段与单日", () => {
  const initial = readSelection("#proxy");
  assert.deepEqual(initial, { period: 2, view: "source" });
  assert.equal(trafficLink({ subscription }), "#proxy?days=7&subscription=" + subscription);
  const date = "2026-12-18";
  const state = { ...initial, period: 4, date };
  const device = drill(state, "source", source);
  assert.equal(device.view, "subscription");
  const selected = drill(device, "subscription", subscription);
  assert.equal(selected.view, "source");
  assert.deepEqual(readSelection(trafficLink(selected)), selected);
  assert.equal(trafficParams(selected), "days=90&source=02%3A12%3A34%3A56%3A78%3A9a&subscription=" + subscription + "&date=" + date);
  const sub = drill(selected, "source");
  assert.equal(sub.view, "source");
  assert.equal(sub.subscription, subscription);
  assert.equal(sub.date, date);
  assert.deepEqual(readSelection(trafficLink(drill(sub, "source", source))), { ...selected, view: "subscription" });
  assert.equal(readSelection(trafficLink({ source: "capybara" })).view, "subscription");
  assert.equal(readSelection(trafficLink({ subscription })).view, "source");
  assert.equal(readSelection(trafficLink({ source: source.toUpperCase() })).source, source);
  assert.deepEqual(readSelection("#proxy?days=91&date=2026-02-29&source=invalid&subscription=x"), initial);
});

test("按路由器日期选择历史明细, 缺档时展示已确认用量, 未确认零值或已过期时保留空值", () => {
  const { history } = proxyReport();
  const full = selectedUsage(history, { period: 2 });
  assert.equal(full.daily.length, 7);
  assert.equal(total(full.value!), total(history.totals[2]!));
  assert.equal(total(selectedUsage(history, { period: 2, date: "2026-12-19" }).value!), total(history.totals[0]) * 2);
  assert.equal(selectedUsage(history, { period: 2, date: "2026-12-13" }).value, null);
  history.daily![1] = { date: "2026-12-19", state: "incomplete" };
  history.states[2] = "incomplete";
  assert.deepEqual(selectedUsage(history, { period: 2 }).value, full.value);
  history.totals[2] = { upload: 0, download: 0 };
  assert.equal(selectedUsage(history, { period: 2 }).value, null);
  assert.equal(selectedUsage(history, { period: 2, date: "2026-12-19" }).value, null);
  assert.equal(selectedUsage(history, { period: 2, date: "2026-12-20" }).state, "ready");
});

test("榜单按合计降序, 隐藏零流量与同名的无关订阅, 保留已删除的历史", () => {
  const { subscriptions } = proxyReport();
  subscriptions.push({ ...subscriptions[0], id: "s1000000000000000", download: 0, upload: 0 });
  const ordered = ranked(subscriptions);
  assert.equal(ordered.length, 3);
  assert.equal(ordered[0].name, "影音专线");
  assert.equal(ordered[2].deleted, true);
  assert.deepEqual(ranked(subscriptions, subscription), [subscriptions[0]]);
  assert.equal(percentage(0.01), "<0.1%");
  assert.equal(percentage(20.08), "20.1%");
});

test("同源读取代理历史, 识别会话过期和错误数据", async t => {
  const { signal } = new AbortController();
  const query = trafficParams({ source: "capybara" });
  const report = proxyReport(new URLSearchParams(query));
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/proxy-traffic?days=7&source=capybara");
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    return Response.json(report);
  });
  assert.deepEqual(await loadProxyTraffic(query, signal), report);
  report.history.states[0] = report.history.states[2] = "incomplete";
  report.history.daily![0].state = report.history.daily![1].state = "incomplete";
  assert.deepEqual(await loadProxyTraffic(query, signal), report);
  for (const patch of [
    { history: {} }, { devices: null }, { devices: [{ ...report.devices[0], id: "bad" }] },
    { subscriptions: [report.subscriptions[0], report.subscriptions[0]] },
    { features: [{ ...report.features[0], download: -1 }] }, { reason: true },
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...report, ...patch }));
    await assert.rejects(loadProxyTraffic(query, signal), /代理流量响应异常/);
  }
  api.mock.mockImplementation(() => new Response(null, { status: 401 }));
  assert.equal(await loadProxyTraffic(query, signal), null);
});
