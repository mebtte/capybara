import { strict as assert } from "node:assert";
import { test } from "node:test";
import { deviceName, forgetDevice, loadDevices, validMAC, type Device } from "../src/api/devices.ts";
import { message, SessionError } from "../src/api/session.ts";
import { deviceBand } from "../src/devices/connection.ts";
import { lastOnline } from "../src/devices/lastSeen.ts";

const row: Device = {
  mac: "02:AB:CD:EF:00:01", hostname: "tablet", online: true, addresses: ["192.168.1.2", "fd00::2"],
  connection: "wifi", interface: "phy0-ap0", ssid: "Home", signal: -48, connectedSeconds: 0,
};
const mac = row.mac.toLowerCase();
const endpoint = "/api/session/devices";

test("同源读取支持取消, 返回小写 MAC 和缺少地址或信号的设备", async t => {
  const { signal } = new AbortController();
  const wired: Device = { ...row, mac: "00:00:00:00:00:01", connection: "wired", signal: null, ssid: "", fixedIp: "192.168.1.80" };
  const unknown: Device = {
    ...wired, mac: "fe:00:00:00:00:02", connection: "unknown", addresses: [], connectedSeconds: null,
    interface: "", hostname: "",
  };
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, endpoint);
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.redirect, "error");
    assert.equal(init.cache, "no-store");
    assert.equal(init.signal, signal);
    assert.equal(init.body, undefined);
    return Response.json({ devices: [row, wired, unknown] });
  });
  assert.deepEqual((await loadDevices(signal))?.devices, [{ ...row, mac }, wired, unknown]);
  api.mock.mockImplementation(() => Response.json({ devices: [] }));
  assert.deepEqual((await loadDevices())?.devices, []);
});

test("列表按 MAC 匹配近3天流量, 保留零字节, 忽略单项无效的统计", async t => {
  const other = "02:00:00:00:00:03";
  const devices = [row, { ...row, mac: other }];
  let value: unknown = 0;
  t.mock.method(globalThis, "fetch", async () =>
    Response.json({ devices, traffic3d: { [other]: 123456, [mac]: value } }));
  assert.deepEqual((await loadDevices())?.devices.map(d => d.traffic3d), [0, 123456]);
  for (value of [null, -1, 0.5, "123", Number.MAX_SAFE_INTEGER + 1]) {
    assert.deepEqual((await loadDevices())?.devices.map(d => d.traffic3d), [undefined, 123456]);
  }
});

test("同名 WiFi 按设备显示连接频段, 兼容缺少频段的设备", async t => {
  const devices = ["2g", "5g", "6g", "unknown", undefined].map((band, i) =>
    ({ ...row, mac: "02:ab:cd:ef:00:0" + i, band }));
  t.mock.method(globalThis, "fetch", async () => Response.json({ devices }));
  assert.deepEqual((await loadDevices())?.devices.map(deviceBand), ["2.4 GHz", "5 GHz", "6 GHz", "", ""]);
  assert.equal(deviceBand({ connection: "wired", band: "2g" }), "");
  assert.equal(deviceBand({ connection: "unknown", band: "5g" }), "");
});

test("读取旧版设备响应时只保留当前字段", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [{ ...row, online: undefined, note: "平板" }] }));
  assert.deepEqual((await loadDevices())?.devices, [{ ...row, mac }]);
  api.mock.mockImplementation(() => Response.json({ devices: [{ ...row, note: "a\nb" }] }));
  assert.deepEqual((await loadDevices())?.devices, [{ ...row, mac }]);
});

test("优先显示设备别名并保留原主机名, 清空后回到设备名或未知设备", async t => {
  const named = { ...row, alias: "客厅平板" };
  t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [named] }));
  const device = (await loadDevices())!.devices[0];
  assert.equal(deviceName(device), named.alias);
  assert.equal(device.hostname, row.hostname);
  assert.equal(deviceName({ ...device, alias: "" }), row.hostname);
  assert.equal(deviceName({ hostname: "" }), "未知设备");
});

test("设备标识只接受格式完整的非零单播 MAC", () => {
  assert.ok(validMAC(row.mac));
  for (const invalid of [
    "", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:23:45:67:89:ab", "33:33:00:00:00:01",
    "02:00:00:00:00", "02:00:00:00:00:00:01", "0:00:00:00:00:01", "02-00-00-00-00-01", mac + " ", mac + "\n",
  ]) assert.equal(validMAC(invalid), false);
});

test("校验连接设备响应结构", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => Response.json({}));
  for (const patch of [
    { mac: null }, { addresses: [1] }, { connection: "bad" }, { connectedSeconds: -1 },
    { alias: null }, { alias: "a\nb" }, { alias: " " }, { alias: "灯".repeat(65) },
    { signal: "none" }, { ssid: null }, { band: 5 }, { interface: [] }, { hostname: undefined }, { fixedIp: "fd00::1" },
    { online: "yes" }, { blocked: 1 }, { lastSeen: 0 }, { lastSeen: -1 }, { lastSeen: 1.1 }, { lastSeen: Number.MAX_SAFE_INTEGER },
    { lastAddresses: [0] }, { lastAddresses: null }, { online: false, forgetRevision: "bad" }, { forgetRevision: "a".repeat(32) },
  ]) {
    api.mock.mockImplementation(() => Response.json({ devices: [{ ...row, ...patch }] }));
    await assert.rejects(loadDevices(), SessionError);
  }
  api.mock.mockImplementation(() => Response.json({ devices: null }));
  await assert.rejects(loadDevices(), SessionError);
  api.mock.mockImplementation(() => Response.json({ devices: [], routerTime: "bad" }));
  await assert.rejects(loadDevices(), SessionError);
});

test("设备接口处理登录过期与读取错误, 使用本地文案", async t => {
  const api = t.mock.method(globalThis, "fetch", async () => new Response(null, { status: 401 }));
  assert.equal(await loadDevices(), null);
  api.mock.mockImplementation(() => new Response("internal detail", { status: 503 }));
  await assert.rejects(loadDevices(), err => message(err) === "设备列表加载失败, 请稍后重试");
});

const routerTime = "2026-12-20T00:10:11+08:00";
const now = Date.parse(routerTime) / 1000;
const revision = "c".repeat(32);

test("离线地址和实时信息隔离, 仅有配置的设备可单独清理", async t => {
  const offline = { ...row, mac, online: false, blocked: true, lastSeen: now - 120, lastAddresses: row.addresses };
  const configured = { ...row, online: false, connection: "unknown", mac: "02:00:00:00:00:ff", ssid: "",
    signal: null, connectedSeconds: null, addresses: [], interface: "", forgetRevision: revision };
  t.mock.method(globalThis, "fetch", async () => Response.json({ routerTime, devices: [offline, configured] }));
  assert.deepEqual(await loadDevices(), { routerTime, devices: [
    { ...offline, addresses: [], signal: null, connectedSeconds: null }, configured,
  ] });
});

test("按路由器时间展示最后在线, 覆盖跨日及校时回退", () => {
  for (const [seconds, label] of [[-10, "等待校时"], [59, "刚刚"], [60, "1 分钟前"], [3600, "1 小时前"],
    [86400, "1 天前"], [86400 * 100, "100 天前"]] as const) {
    assert.equal(lastOnline(now - seconds, routerTime).relative, label);
  }
  assert.equal(lastOnline(now - 3600, routerTime).absolute, "2026-12-19 23:10:11");
  assert.equal(lastOnline(now - 3600, routerTime).iso, "2026-12-19T15:10:11.000Z");
});

test("忘记设备按 MAC 和原版本同源提交, 处理冲突和清理待恢复", async t => {
  let status = 204;
  const api = t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-forget");
    assert.equal(init.method, "POST");
    assert.equal(init.mode, "same-origin");
    assert.equal(new Headers(init.headers).get("X-Capybara-Request"), "1");
    assert.deepEqual(JSON.parse(String(init.body)), { mac, revision });
    return new Response(null, { status });
  });
  await assert.rejects(forgetDevice("bad", revision), SessionError);
  await assert.rejects(forgetDevice(mac, ""), SessionError);
  assert.equal(api.mock.callCount(), 0);
  assert.equal(await forgetDevice(row.mac, revision), true);
  status = 401;
  assert.equal(await forgetDevice(row.mac, revision), null);
  for (const [code, hint] of [[412, /已变化/], [422, /OpenWrt/], [424, /设置页/], [200, /待确认/]] as const) {
    status = code;
    await assert.rejects(forgetDevice(row.mac, revision), hint);
  }
});

test("路由器时区按最后在线当天的夏令时换算, 无效或缺失时回退到当前偏移", async t => {
  const summer = Date.parse("2026-07-01T13:14:15Z") / 1000;
  const winterClock = "2026-12-19T08:00:00-05:00";
  const timeZone = "America/New_York";
  t.mock.method(globalThis, "fetch", async () => Response.json({ routerTime: winterClock, devices: [], timeZone }));
  assert.equal((await loadDevices())?.timeZone, timeZone);
  assert.equal(lastOnline(summer, winterClock, timeZone).absolute, "2026-07-01 09:14:15");
  assert.equal(lastOnline(summer, winterClock, "invalid-zone").absolute, "2026-07-01 08:14:15");
  assert.equal(lastOnline(summer, winterClock).absolute, "2026-07-01 08:14:15");
});
