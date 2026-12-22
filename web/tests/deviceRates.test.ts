import { strict as assert } from "node:assert";
import { test } from "node:test";
import { loadDeviceRates } from "../src/api/deviceRates.ts";
import { loadDevices } from "../src/api/devices.ts";

const mac = "02:00:00:00:00:ab";

test("按 MAC 读取上下行速率, 保留小数和零, 跳过不完整的设备读数", async t => {
  const signal = new AbortController().signal;
  const value = { download: 2.5, upload: 0 };
  let result = Response.json({
    [mac.toUpperCase()]: value, broken: value, "02:00:00:00:00:bb": { download: -1, upload: 0 },
    "02:00:00:00:00:cc": { download: 1 }, "02:00:00:00:00:dd": null,
  });
  t.mock.method(globalThis, "fetch", async (url: string, init: RequestInit) => {
    assert.equal(url, "/api/session/device-rates");
    assert.equal(init.method, "GET");
    assert.equal(init.mode, "same-origin");
    assert.equal(init.signal, signal);
    return result;
  });
  assert.deepEqual(await loadDeviceRates(signal), new Map([[mac, value]]));
  result = new Response(null, { status: 401 });
  assert.equal(await loadDeviceRates(signal), null);
  result = new Response(null, { status: 424 });
  await assert.rejects(loadDeviceRates(signal));
  result = Response.json([]);
  await assert.rejects(loadDeviceRates(signal));
});

test("实际连接时长优先, 离线时保留策略并清除在线时长", async t => {
  const base = {
    mac, hostname: "NAS", addresses: [], connection: "wired", interface: "lan1", ssid: "",
    signal: null, connectedSeconds: null, observedSeconds: 90, proxyConfigured: true, proxyMode: "global",
    limitConfigured: true,
  };
  t.mock.method(globalThis, "fetch", async () => Response.json({ devices: [
    base, { ...base, mac: "02:00:00:00:00:bc", connectedSeconds: 0 },
    { ...base, mac: "02:00:00:00:00:cd", online: false },
    { ...base, mac: "02:00:00:00:00:de", observedSeconds: -10, proxyMode: "invalid", limitConfigured: "yes" },
  ] }));
  const snapshot = await loadDevices();
  assert.ok(snapshot);
  const [observed, exact, offline, invalid] = snapshot.devices;
  assert.equal(observed.observedSeconds, 90);
  assert.equal(exact.connectedSeconds, 0);
  assert.equal(exact.observedSeconds, undefined);
  assert.equal(offline.observedSeconds, undefined);
  assert.equal(offline.limitConfigured, true);
  assert.equal(offline.proxyMode, "global");
  assert.equal(invalid.observedSeconds ?? invalid.proxyMode ?? invalid.limitConfigured, undefined);
});
