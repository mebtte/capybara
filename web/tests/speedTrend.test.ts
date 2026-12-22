import { strict as assert } from "node:assert";
import { test } from "node:test";
import { speedTrend } from "../src/speed/trend.ts";

test("双向测速按各自耗时对齐, 同一时刻以最终读数为准", () => {
  const { lines, ticks, times } = speedTrend([
    { direction: "download", elapsed: 750, mbps: 100 },
    { direction: "download", elapsed: 3000, mbps: 400 },
    { direction: "download", elapsed: 3000, mbps: 200 },
    { direction: "upload", elapsed: 750, mbps: 50 },
  ]);
  assert.deepEqual(ticks, [200, 150, 100, 50, 0]);
  assert.deepEqual(times, [0, 1, 2, 3]);
  assert.deepEqual(lines, [
    { direction: "download", min: 100, max: 200, points: [{ x: 25, y: 50 }, { x: 100, y: 0 }] },
    { direction: "upload", min: 50, max: 50, points: [{ x: 25, y: 75 }] },
  ]);
});

test("单次采样保留实测点, 刻度覆盖低速和超出预计时长的传输", () => {
  for (const mbps of [0, 0.0013, 0.08, 10.98, 2999.9, 10_000]) {
    const { lines, duration, times, ticks } = speedTrend([{ direction: "download", elapsed: 3141, mbps }]);
    assert.equal(duration, 3141);
    assert.deepEqual(times, [0, 1, 2, 3]);
    assert.equal(lines.length, 1);
    assert.equal(lines[0].points[0].x, 100);
    assert.ok(ticks[0] >= mbps && ticks[0] > 0);
    assert.equal(new Set(ticks).size, 5);
  }
});
