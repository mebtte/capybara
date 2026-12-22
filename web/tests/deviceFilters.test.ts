import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { Device } from "../src/api/devices.ts";
import { allDevices, filterDevices, type Filters } from "../src/devices/filters.ts";

const rows: Device[] = ["Home", "home", "", "Home", "all"].map((ssid, i) => ({
  ssid, mac: "02:ab:cd:ef:00:0" + i, hostname: "Tablet-" + i, online: i < 2,
  connection: "wifi", interface: "phy0-ap0", band: i < 2 ? "2g" : "5g",
  signal: null, connectedSeconds: null, addresses: [], lastAddresses: i < 2 ? undefined : ["192.168.1." + (100 + i)],
}));
const home: Filters = { ...allDevices, connection: "wifi:Home" };

test("按别名或原设备名搜索, 保留在线和离线设备的连接筛选", () => {
  const named = rows.map(row => ({ ...row, alias: row.online ? "客厅 TV" : "卧室 TV" }));
  assert.deepEqual(filterDevices(named, { ...home, search: "客厅" }).visible, [named[0]]);
  assert.deepEqual(filterDevices(named, { ...home, search: "卧室 tv" }).visible, [named[3]]);
  assert.deepEqual(filterDevices(named, { ...home, search: "tablet-3" }).visible, [named[3]]);
});

test("WiFi 按原始 SSID 区分, 同名双频和上次接入同一热点的设备归入同一分组", () => {
  const { networks, visible } = filterDevices(rows, home);
  assert.deepEqual(visible, [rows[0], rows[3]]);
  assert.deepEqual(Object.fromEntries(networks.map(item => [item.key, item.count])), {
    all: 5, "wifi:Home": 2, "wifi:home": 1, "wifi:": 1, "wifi:all": 1,
  });
  assert.deepEqual(filterDevices(rows, { ...home, connection: "wifi:" }).visible, [rows[2]]);
  assert.deepEqual(filterDevices(rows, { ...home, connection: "wifi:all" }).visible, [rows[4]]);
});

test("离线设备可组合 WiFi 分组和历史地址搜索, 设备切换网络后仍可找到原分组", () => {
  const value = { ...home, search: " 192.168.1.103 " } as const;
  const { visible, networks } = filterDevices(rows.filter(row => !row.online), value);
  assert.deepEqual(visible, [rows[3]]);
  assert.equal(networks[0].count, 1);
  assert.equal(networks.find(item => item.key === "wifi:Home")?.count, 1);
  assert.deepEqual(filterDevices([], home).networks.map(item => item.label), ["全部", "Home"]);
});

test("有线分组按搜索前的设备列表显示, 最后一台有线设备离开后按原搜索词显示全部匹配设备", () => {
  const wired: Device = { ...rows[0], connection: "wired", ssid: "", hostname: "Desktop" };
  const filters: Filters = { ...allDevices, connection: "wired", search: "tablet-1" };
  const before = filterDevices([wired, rows[1]], filters);
  assert.deepEqual(before.networks[1], { key: "wired", label: "有线", count: 0 });
  assert.equal(before.connection, "wired");
  assert.deepEqual(before.visible, []);

  const after = filterDevices([rows[1], rows[2]], filters);
  assert.equal(after.connection, "all");
  assert.deepEqual(after.visible, [rows[1]]);
  assert.deepEqual(after.networks.map(item => item.key), ["all", "wifi:home", "wifi:"]);
});

test("近7天流量按原始字节数降序, 同值稳定, 零流量排在缺失值之前", () => {
  const bytes = [undefined, 1024 ** 3, 0, 1024 ** 3 + 1, 1024 ** 3];
  const devices = rows.map((row, i) => ({ ...row, traffic7d: bytes[i] }));
  const original = [...devices];
  const sorted = filterDevices(devices, { ...allDevices, trafficDesc: true });
  assert.deepEqual(sorted.visible, [3, 1, 4, 2, 0].map(i => original[i]));
  const filtered = filterDevices(devices, { ...home, trafficDesc: true, search: "Tablet" });
  assert.deepEqual(filtered.visible, [original[3], original[0]]);
  assert.deepEqual(filterDevices(devices, allDevices).visible, original);
});
