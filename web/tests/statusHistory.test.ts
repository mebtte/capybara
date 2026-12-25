import { strict as assert } from "node:assert";
import { test } from "node:test";
import type { Session } from "../src/api/session.ts";
import { historySeconds, liveStatus, mergeHistory } from "../src/status/history.ts";
import { seriesLines } from "../src/status/plot.ts";

const system: Session["system"] = {
  hostname: "OpenWrt", model: "Test", version: "25.12", kernel: "6.12", target: "armsr/armv8",
  uptime: 120, cpuUsage: 12.5, memoryTotal: 1024, memoryFree: 512, memoryAvailable: 768,
  lan: { up: true, address: "192.168.1.1", protocol: "static", device: "br-lan", uptime: 115 },
  wan: { up: true, address: "10.1.2.3", protocol: "dhcp", device: "eth1", uptime: 110,
    rate: { download: 1024, upload: 32.5 } },
};

test("实时读数与历史独立, 保留有效零值并忽略异常输入", () => {
  assert.deepEqual(liveStatus(system), { cpu: 12.5, memory: 25, download: 1024, upload: 32.5 });
  assert.deepEqual(liveStatus({ ...system, cpuUsage: 0, memoryAvailable: 1024, wan: { ...system.wan, up: false } }),
    { cpu: 0, memory: 0, download: undefined, upload: undefined });
  assert.deepEqual(liveStatus({ ...system, cpuUsage: Infinity, memoryAvailable: -1,
    wan: { ...system.wan, rate: { download: -1, upload: 0 } } }),
    { cpu: undefined, memory: undefined, download: undefined, upload: 0 });
});

test("增量响应合并时间窗口, 时钟回退时以本次完整响应为准", () => {
  const time = historySeconds + 100;
  const previous = { time, points: [{ time: 50 }, { time: 101 }, { time: time - 60 }] };
  const next = { time: time + 60, points: [{ time, cpu: 0 }] };
  assert.deepEqual(mergeHistory(previous, next).points, [{ time: time - 60 }, ...next.points]);
  assert.deepEqual(mergeHistory(next, previous), previous);
});

test("缺失样本只断开对应曲线并保留有效负温和零值", () => {
  const time = historySeconds;
  const points = [
    { time: time - 600, temperatures: { soc: -5 } },
    { time: time - 300, temperatures: { soc: 0 } },
    { time, temperatures: { soc: 12 } },
  ];
  const sensor = { key: "soc", value: (point: typeof points[number]) => point.temperatures.soc };
  assert.deepEqual(seriesLines(points, sensor, time, -10, 20, 450).map(line => line.count), [3]);
  assert.deepEqual(seriesLines([points[0], points[2]], sensor, time, -10, 20, 450).map(line => line.count), [1, 1]);
  assert.deepEqual(seriesLines([{ time: time - 60, upload: 0 }, { time: time - 30 }, { time, upload: 25 }],
    { key: "up", value: point => point.upload }, time, 0, 100, 90).map(line => line.count), [1, 1]);
});
