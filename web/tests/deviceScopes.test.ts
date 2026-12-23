import { strict as assert } from "node:assert";
import { test } from "node:test";
import { deviceHistory, loadTraffic, transferRate, type DeviceTraffic } from "../src/api/traffic.ts";
import { loadDeviceRates } from "../src/api/deviceRates.ts";

const mac = "02:ab:cd:ef:00:01";
const data: DeviceTraffic = {
  mac, start: "2026-12-20T00:00:00+08:00", classified: true,
  states: Array(5).fill("ready"), totals: [{ upload: 10, download: 12 }],
};

test("设备分类独立校验并按同一分类计算速率, 计数中断期间暂停差分", async t => {
  const sample = { ...data, trafficLAN: { ...data, totals: [{ upload: 10, download: 0 }] },
    trafficInternet: { ...data, totals: [{ upload: 0, download: 12 }] } };
  t.mock.method(globalThis, "fetch", async () => Response.json(sample));
  const first = await loadTraffic(mac);
  assert.ok(first);
  sample.trafficInternet.totals[0].download += 8;
  sample.trafficLAN.totals[0].upload += 12;
  sample.totals[0].download += 8;
  sample.totals[0].upload += 12;
  const next = await loadTraffic(mac);
  assert.ok(next);
  assert.deepEqual(transferRate(first, next, 2000), { upload: 6, download: 4 });
  assert.deepEqual(transferRate(first, next, 2000, "trafficInternet"), { upload: 0, download: 4 });
  assert.deepEqual(transferRate(first, next, 2000, "trafficLAN"), { upload: 6, download: 0 });
  assert.equal(transferRate(first, { ...next, meterUnavailable: true }, 2000), null);
  sample.trafficLAN.start = "2026-12-19T00:00:00+08:00";
  const invalid = await loadTraffic(mac);
  assert.ok(invalid);
  assert.equal(deviceHistory(invalid, "trafficLAN"), undefined);
  assert.equal(deviceHistory(invalid, "trafficInternet")?.totals[0].download, 20);
  assert.equal(transferRate(next, invalid, 2000, "trafficLAN"), null);
});

test("设备列表按选择的流量类型读取实时速率", async t => {
  t.mock.method(globalThis, "fetch", async (url: string) => {
    assert.equal(url, "/api/session/device-rates?scope=trafficLAN");
    return Response.json({ [mac]: { upload: 123, download: 0 } });
  });
  assert.equal((await loadDeviceRates(new AbortController().signal, "trafficLAN"))?.get(mac)?.upload, 123);
});
