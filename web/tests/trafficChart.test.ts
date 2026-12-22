import { strict as assert } from "node:assert";
import { test } from "node:test";
import { chartDays, chartScale, dateTicks, totalTrend, type ChartDay } from "../src/devices/trafficChart.ts";

function ready(date: string, download: number, upload = 0) {
  return { date, state: "ready", download, upload } as const;
}

test("图表按路由器日期正序排列, 跨年缺档保留位置, 重置后只画当日", () => {
  const today = ready("2026-01-02", 12);
  const past = ready("2025-12-31", 10);
  const rows = [today, past];
  assert.deepEqual(chartDays(rows), [past, { date: "2026-01-01", state: "missing" }, today]);
  assert.deepEqual(rows, [today, past]);
  assert.deepEqual(chartDays([today]), [today]);
});

test("折线对齐每日合计, 零流量落在基线, 各类缺档均断开", () => {
  for (const state of ["missing", "unavailable", "incomplete", "loading"] as const) {
    const days: ChartDay[] = [
      ready("2026-01-01", 6, 2), ready("2026-01-02", 0),
      { date: "2026-01-03", state }, ready("2026-01-04", 4), ready("2026-01-05", 1, 1),
    ];
    const { ceiling } = chartScale(days);
    assert.equal(ceiling, 8);
    assert.equal(totalTrend(days, ceiling), "M0.5 0L1.5 1M3.5 0.5L4.5 0.75");
  }
});

test("纵轴覆盖每日峰值, 小流量按字节显示, 全零时仍能定位选中日期", () => {
  for (const value of [0, 1, 1023, 1024, 1024 ** 2, 3.5 * 1024 ** 3, Number.MAX_SAFE_INTEGER]) {
    const day = ready("2026-01-01", value);
    const { peak, ticks, ceiling } = chartScale([day]);
    assert.equal(peak, value);
    assert.ok(ceiling >= value && ceiling > 0);
    assert.equal(ticks.at(-1), "0");
    assert.equal(new Set(ticks).size, value ? 5 : 2);
    assert.ok(!totalTrend([day], ceiling).includes("NaN"));
    if (value === 1) assert.equal(ticks[3], "1 B");
    if (value === 1024) assert.equal(ticks[0], "1 KB");
  }
});

test("日期标签均匀覆盖首尾记录, 小屏限制标签数量", () => {
  assert.deepEqual(dateTicks(1, 4), [0]);
  assert.deepEqual(dateTicks(7, 7), [0, 1, 2, 3, 4, 5, 6]);
  assert.deepEqual(dateTicks(90, 4), [0, 30, 59, 89]);
});
