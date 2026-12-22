import { strict as assert } from "node:assert";
import { test } from "node:test";
import { message, SessionError } from "../src/api/session.ts";
import { formatBytes, loadTraffic, readTrafficHistory, trafficRetryDelay, transferRate, type DeviceTraffic } from "../src/api/traffic.ts";
import { trafficCaption, trafficPeriod } from "../src/devices/trafficPeriods.ts";

const mac = "02:ab:cd:ef:00:01";
const other = "02:ab:cd:ef:00:02";
const sample: DeviceTraffic = {
  mac, start: "2026-12-18T08:00:00+08:00",
  totals: [{ upload: 10, download: 20 }, ...[3, 7, 30, 90].map(days => ({ upload: days * 10, download: days * 20 }))],
  states: ["ready", "ready", "ready", "ready", "ready"],
};

test("按设备读取流量时编码 MAC, 复用同源请求和取消信号", async t => {
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-traffic?mac=02%3Aab%3Acd%3Aef%3A00%3A01");
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.cache, "no-store");
    assert.equal(init.redirect, "error");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json(sample);
  });
  assert.deepEqual(await loadTraffic(mac.toUpperCase(), signal), sample);
});

test("流量查询校验单播 MAC, 响应设备, 带偏移的时间和当天字节数", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  for (const invalid of [mac + "&mac=" + other, "00:00:00:00:00:00", "01:00:00:00:00:01"]) {
    await assert.rejects(loadTraffic(invalid), /MAC 地址无效/);
  }
  assert.equal(api.mock.callCount(), 0);
  api.mock.mockImplementation(() => new Response("invalid JSON"));
  await assert.rejects(loadTraffic(mac), err => err instanceof SessionError && err.status === 0);
  const rest = sample.totals.slice(1);
  for (const patch of [
    { mac: other }, { start: "2026-12-18T08:00:00" }, { start: "2026-02-30T08:00:00+08:00" },
    { totals: null }, { totals: [] }, { totals: [...sample.totals, sample.totals[0]] },
    { states: null }, { states: ["unknown", ...sample.states.slice(1)] },
    ...[null, {}, { upload: -1, download: 0 }, { upload: 0, download: 1.2 },
      { upload: 1, download: "1" }, { upload: 2 ** 53, download: 0 }].map(row => ({ totals: [row, ...rest] })),
  ]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, ...patch }));
    await assert.rejects(loadTraffic(mac), err => err instanceof SessionError && err.status === 0);
  }
});

test("当日缺少零点快照时保留计数器差分, 日明细按状态留空, 找回快照后重新采样", async t => {
  const data = {
    ...sample, start: "2026-12-18T00:00:00+08:00", states: Array(5).fill("incomplete"),
    daily: [{ date: "2026-12-18", state: "ready", ...sample.totals[0] }],
  };
  t.mock.method(globalThis, "fetch", async () => Response.json(data));
  const first = await loadTraffic(mac);
  assert.ok(first);
  assert.deepEqual(first.daily, [{ date: "2026-12-18", state: "incomplete" }]);
  assert.deepEqual(first.totals, [sample.totals[0], null, null, null, null]);
  data.totals = [{ upload: 20, download: 60 }, ...sample.totals.slice(1)];
  const second = await loadTraffic(mac);
  assert.ok(second);
  assert.deepEqual(transferRate(first, second, 2000), { upload: 5, download: 20 });
  data.states[0] = "ready";
  const complete = await loadTraffic(mac);
  assert.ok(complete);
  assert.deepEqual(complete.daily, [{ date: "2026-12-18", state: "ready", upload: 20, download: 60 }]);
  assert.equal(transferRate(second, complete, 2000), null);
});

test("WAN 历史独立于 MAC, 按当地日历跨夏令时起算, 旧周期提示仅限包含旧记录的范围", () => {
  const start = "2026-11-02T00:00:00-08:00";
  const legacyUntil = "2026-10-30";
  const data = {
    start, legacyUntil, resetAt: "2026-10-31T00:00:00-07:00", totals: sample.totals, states: sample.states,
    daily: [{ date: legacyUntil, state: "ready" as const, upload: 111, download: 222 }],
  };
  const history = readTrafficHistory(data);
  assert.ok(history);
  assert.equal(trafficCaption(history, 0), "按路由器时间每天 00:00 起算");
  assert.equal(trafficCaption(history, 1), "2026-10-31 00:00:00 起算");
  assert.equal(trafficPeriod(history, 1).legacyUntil, undefined);
  assert.equal(trafficPeriod(history, 2).legacyUntil, legacyUntil);
  assert.deepEqual(trafficPeriod(history, 2).daily[1], data.daily[0]);
  for (const legacyUntil of ["bad", "2026-02-30", "2026-11-03"]) {
    assert.equal(readTrafficHistory({ ...data, legacyUntil })?.legacyUntil, undefined);
  }
  assert.equal(readTrafficHistory({ ...data, start: "" }), undefined);
  assert.equal(readTrafficHistory(undefined), undefined);
});

test("当天速率持续采样, 历史各档独立加载和恢复, 旧版响应默认就绪", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ ...sample, states: undefined }));
  assert.deepEqual(await loadTraffic(mac), sample);
  const current = { upload: 20, download: 60 };
  const zero = { upload: 0, download: 0 };
  const states = ["ready", "ready", "ready", "loading", "incomplete"];
  const totals = [current, sample.totals[1], sample.totals[2], zero, zero];
  api.mock.mockImplementation(() => Response.json({ ...sample, totals, states }));
  const next = await loadTraffic(mac);
  assert.ok(next);
  assert.deepEqual(transferRate(sample, next, 2000), { upload: 5, download: 20 });
  assert.deepEqual(next.states, states);
  assert.deepEqual(next.totals, [...totals.slice(0, 3), null, null]);

  states[3] = "ready";
  const partial = await loadTraffic(mac);
  assert.deepEqual(partial?.totals, [...totals.slice(0, 4), null]);
  states[4] = "ready";
  assert.deepEqual((await loadTraffic(mac))?.totals, totals);
});

test("每日明细按路由器日期选取窗口, 跨年和缺档时仍以当天为第一天", async t => {
  const daily = ["2026-01-02", "2025-12-31", "2025-12-30", "2025-12-27", "2025-12-04", "2025-10-05"]
    .map(date => ({ date, state: "ready", ...sample.totals[0] }));
  t.mock.method(globalThis, "fetch", async () => Response.json({
    ...sample, start: "2026-01-02T16:00:00-08:00", daily,
  }));
  const data = await loadTraffic(mac);
  assert.ok(data);
  assert.deepEqual(trafficPeriod(data, 0).options.map(option => option.name),
    ["当天", "近3天", "近7天", "近30天", "近90天"]);
  for (const [index, count] of [1, 2, 4, 5, 6].entries()) {
    assert.deepEqual(trafficPeriod(data, index).daily, daily.slice(0, count));
  }
});

test("明细独立校验日期和字节数, 区分零流量, 读取中, 读取失败和缺少旧版明细", async t => {
  const ready = { state: "ready", upload: 0, download: 0 };
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({
    ...sample,
    daily: [
      null, { ...ready, date: "2026-12-19" }, { ...ready, date: "2026-12-18" },
      { ...ready, date: "2026-12-17" }, { ...ready, date: "2026-12-17", upload: 200 },
      { ...ready, date: "2026-12-16", state: "loading" }, { date: "2026-12-15", state: "incomplete" },
      { ...ready, date: "2026-12-14", download: -1 }, { ...ready, date: "2026-12-13", upload: 2 ** 53 },
      { date: "2026-12-12", state: "unknown" }, { ...ready, date: "2026-11-31" },
      { date: "2026-09-20", state: "unavailable" }, { ...ready, date: "2026-09-19" },
    ],
  }));
  const today = { date: "2026-12-18", state: "ready", ...sample.totals[0] };
  assert.deepEqual((await loadTraffic(mac))?.daily, [
    today, { date: "2026-12-17", ...ready }, { date: "2026-12-16", state: "loading" },
    ...[15, 14, 13, 12].map(day => ({ date: "2026-12-" + day, state: "incomplete" })),
    { date: "2026-09-20", state: "unavailable" },
  ]);
  api.mock.mockImplementation(() => Response.json({ ...sample, daily: [], states: ["ready", ...Array(4).fill("loading")] }));
  const loading = await loadTraffic(mac);
  assert.deepEqual(loading?.daily, [today]);
  assert.equal(loading?.totals[4], null);
});

test("兼容旧版流量响应时只提供前四档, 从近90天切回当天", async t => {
  const api = t.mock.method(globalThis, "fetch");
  for (const daily of [undefined, null, "invalid"]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, daily }));
    const legacy = await loadTraffic(mac);
    assert.ok(legacy);
    assert.equal(trafficPeriod(legacy, 3).index, 3);
    const { options, index } = trafficPeriod(legacy, 4);
    assert.equal(options.length, 4);
    assert.equal(index, 0);
  }
});

test("流量存储告警独立校验, 零可用空间也提示, 保留统计和速率", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  const limit = 4 * 1024 ** 2;
  for (const storage of [{ overdueDays: 1 }, { lowSpaceBytes: limit - 1 }, { overdueDays: 4, lowSpaceBytes: 0 }]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, storage }));
    const data = await loadTraffic(mac);
    assert.deepEqual(data, { ...sample, storage });
    assert.deepEqual(transferRate(sample, data, 2000), { upload: 0, download: 0 });
  }
  for (const storage of [null, [], "low", {}, { overdueDays: 0, lowSpaceBytes: limit },
    { overdueDays: -1, lowSpaceBytes: -1 }, { overdueDays: 1.2, lowSpaceBytes: 1.1 },
    { overdueDays: 2 ** 53, lowSpaceBytes: limit + 1 }]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, storage }));
    assert.deepEqual(await loadTraffic(mac), sample);
  }
  for (const storage of [{ overdueDays: 2, lowSpaceBytes: "0" }, { overdueDays: "2", lowSpaceBytes: 0 }]) {
    api.mock.mockImplementation(() => Response.json({ ...sample, storage }));
    assert.deepEqual((await loadTraffic(mac))?.storage, typeof storage.overdueDays === "number"
      ? { overdueDays: 2 } : { lowSpaceBytes: 0 });
  }
});

test("历史项缺失时保留当天速率和有效周期, 缺失的尾部标为数据不完整", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  for (const length of [4, 3, 1]) {
    const totals = sample.totals.slice(0, length);
    const states = sample.states.slice(0, length);
    for (const patch of [
      { totals }, { states }, { totals, states }, { totals, states: undefined },
      { totals, states: states.concat(Array(5 - length).fill("loading")) },
    ]) {
      api.mock.mockImplementation(() => Response.json({ ...sample, ...patch }));
      const data = await loadTraffic(mac);
      assert.ok(data);
      assert.deepEqual(data.states, [...states, ...Array(5 - length).fill("incomplete")]);
      assert.deepEqual(data.totals, [...totals, ...Array(5 - length).fill(null)]);
      assert.deepEqual(transferRate(sample, data, 2000), { upload: 0, download: 0 });
    }
  }
});

test("历史无效值、溢出和未知状态只影响对应周期", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  for (const index of [1, 2, 3, 4]) {
    for (const patch of [
      { states: sample.states.map((state, i) => i === index ? "unsupported" : state) },
      ...[null, {}, { upload: -1, download: 1 }, { upload: 1, download: 2 ** 53 }]
        .map(value => ({ totals: sample.totals.map((row, i) => i === index ? value : row) })),
    ]) {
      api.mock.mockImplementation(() => Response.json({ ...sample, ...patch }));
      const data = await loadTraffic(mac);
      assert.deepEqual(data?.states, sample.states.map((state, i) => i === index ? "incomplete" : state));
      assert.deepEqual(data?.totals, sample.totals.map((row, i) => i === index ? null : row));
    }
  }
});

test("实时查询临时失败按退避间隔自动重试, 服务修复交给用户确认", () => {
  for (const status of [0, 408, 429, 500, 503, 504]) {
    assert.deepEqual([0, 1, 2, 3, 4, 9].map(i => trafficRetryDelay(status, i)), [2000, 4000, 8000, 16000, 30000, 30000]);
  }
  for (const status of [400, 401, 403, 409, 412, 424, 502, 507]) assert.equal(trafficRetryDelay(status, 0), null);
});

test("过期会话返回空值, 统计周期和服务错误使用本地提示", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadTraffic(mac), null);
  for (const [status, expected] of [
    [409, "请将 nlbwmon 设置为按天统计"],
    [412, "nlbwmon 实际使用的统计周期或存储目录与已保存的配置不一致. 修复时将保存当前统计并重启 nlbwmon"],
    [424, "路由器尚未安装 nlbwmon"],
    [502, "nlbwmon 服务未运行"],
    [503, "设备流量加载失败, 请稍后重试"],
    [507, "流量重置待确认, 请稍后重试"],
  ] as const) {
    api.mock.mockImplementation(() => new Response("internal", { status }));
    await assert.rejects(loadTraffic(mac), err => err instanceof SessionError
      && err.status === status && message(err) === expected);
  }
});

test("按本期差值和实际采样间隔计算双向字节每秒", () => {
  const next: DeviceTraffic = { ...sample, totals: [{ upload: 11, download: 30 }, ...sample.totals.slice(1)] };
  assert.deepEqual(transferRate(sample, next, 2500), { upload: 0.4, download: 4 });
  assert.deepEqual(transferRate(sample, sample, 30_000), { upload: 0, download: 0 });
  assert.deepEqual(transferRate(sample, { ...next, start: "2026-12-18T00:00:00Z" }, 500), { upload: 2, download: 20 });
});

test("跨设备, 跨周期, 计数回退和异常采样间隔都重新建立速率基线", () => {
  assert.equal(transferRate(sample, { ...sample, mac: other }, 1000), null);
  assert.equal(transferRate(sample, { ...sample, start: "2026-12-19T08:00:00+08:00" }, 1000), null);
  for (const row of [{ upload: 9, download: 21 }, { upload: 11, download: 19 }]) {
    assert.equal(transferRate(sample, { ...sample, totals: [row, ...sample.totals.slice(1)] }, 1000), null);
  }
  for (const ms of [-1, 0, NaN, Infinity, 120_001]) assert.equal(transferRate(sample, sample, ms), null);
});

test("按 1024 换算流量, 保留至多两位小数", () => {
  assert.equal(formatBytes(0), "0 B");
  assert.equal(formatBytes(1023), "1023 B");
  assert.equal(formatBytes(1024), "1 KB");
  assert.equal(formatBytes(1536), "1.5 KB");
  assert.equal(formatBytes(1024 ** 2 * 1.239), "1.24 MB");
  assert.equal(formatBytes(1024 ** 3), "1 GB");
  assert.equal(formatBytes(1024 ** 4), "1 TB");
  for (const invalid of [-1, NaN, Infinity]) assert.equal(formatBytes(invalid), "-");
});
