import { strict as assert } from "node:assert";
import { test } from "node:test";
import { wifiTraffic } from "../dev/wifiTraffic.ts";
import { mt6000WithSharedWiFi } from "../dev/wifiSimulation.ts";
import { confirmedTraffic } from "../src/api/traffic.ts";
import { loadWiFi, setWiFiEnabled } from "../src/api/wifi.ts";

test("按热点 ID 读取流量, 同名热点独立, 错误读数和多余记录只影响对应项", async t => {
  const config = mt6000WithSharedWiFi();
  const { networks, traffic } = config;
  networks[1].ssid = networks[0].ssid;
  traffic!.iot.totals[0].download = -1;
  traffic!.removed = wifiTraffic(1, 1);
  config.trafficInternet!.home.totals[0].upload = -1;
  config.trafficLAN!.removed = wifiTraffic(10, 1);
  t.mock.method(globalThis, "fetch", async () => Response.json(config));
  const result = await loadWiFi();
  assert.deepEqual(result?.networks, networks);
  assert.deepEqual(Object.keys(result!.traffic!), ["home", "default_radio1"]);
  assert.deepEqual(result?.traffic?.home, traffic!.home);
  assert.deepEqual(result?.traffic?.default_radio1, traffic!.default_radio1);
  assert.deepEqual(Object.keys(result!.trafficInternet!), ["iot"]);
  assert.deepEqual(result?.trafficInternet?.iot, config.trafficInternet?.iot);
  assert.deepEqual(Object.keys(result!.trafficLAN!), ["home", "iot"]);
  assert.deepEqual(result?.trafficLAN?.home, config.trafficLAN?.home);
});

test("旧版接口只提供总流量时保留原有读数", async t => {
  const { radios, networks, traffic } = mt6000WithSharedWiFi();
  t.mock.method(globalThis, "fetch", async () => Response.json({ radios, networks, traffic }));
  const result = await loadWiFi();
  assert.deepEqual(result?.traffic?.home, traffic!.home);
  assert.equal(result?.trafficInternet, undefined);
  assert.equal(result?.trafficLAN, undefined);
});

test("编辑时仅提交原热点版本和目标状态, 保存后显示更新的流量", async t => {
  const config = mt6000WithSharedWiFi();
  const writes: unknown[] = [];
  t.mock.method(globalThis, "fetch", async (_url: string, init: RequestInit) => {
    if (init.body) writes.push(JSON.parse(String(init.body)));
    return Response.json(config);
  });
  const home = (await loadWiFi())!.networks[0];
  config.traffic!.home = wifiTraffic(15, 5);
  const updated = await setWiFiEnabled(home, false);
  assert.deepEqual(updated?.traffic?.home, config.traffic!.home);
  assert.deepEqual(writes, [{ id: home.id, radio: home.radio, ssid: home.ssid, revision: home.revision,
    expectedRadios: ["radio0", "radio1"], enabled: false }]);
});

test("热点流量区分已确认的零值, 采样中和部分用量", () => {
  const empty = { download: 0, upload: 0 };
  const partial = { download: 0, upload: 125 };
  assert.deepEqual(confirmedTraffic("ready", empty), empty);
  assert.equal(confirmedTraffic("loading", empty), null);
  assert.equal(confirmedTraffic("incomplete", empty), null);
  assert.deepEqual(confirmedTraffic("incomplete", partial), partial);
});
