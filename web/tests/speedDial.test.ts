import { strict as assert } from "node:assert";
import { test } from "node:test";
import { dialFraction, dialScale } from "../src/speed/dial.ts";

test("表盘在主刻度间按各段带宽插值, 指示点始终在表盘范围内", () => {
  const ticks = dialScale(0);
  assert.deepEqual(ticks, [0, 10, 50, 100, 250, 500, 1000]);
  ticks.forEach((tick, i) => assert.equal(dialFraction(tick, ticks), i / 6));
  assert.equal(dialFraction(30, ticks), 1.5 / 6);
  assert.equal(dialFraction(750, ticks), 5.5 / 6);
  assert.equal(dialFraction(1001, ticks), 1);
});

test("高速链路扩大量程后保留零点和六段刻度", () => {
  for (const peak of [1000, 1001, 2500, 5000, 9800, 50000, 100000]) {
    const ticks = dialScale(peak);
    assert.equal(ticks[0], 0);
    assert.equal(ticks.length, 7);
    assert.ok(ticks.at(-1)! >= peak);
    assert.ok(ticks.every((tick, i) => !i || tick > ticks[i - 1]));
  }
});
