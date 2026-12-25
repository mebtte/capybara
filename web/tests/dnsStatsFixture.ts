import type { DnsStats, Period } from "../src/api/dnsStats.ts";
import { presets as providers } from "../src/api/dohProviders.ts";
import { dnsState, feed, mapped, preset } from "./dnsFixture.ts";

export const now = Date.parse("2026-12-23T18:45:00+08:00") / 1000;

// 整个页面共用同一份确定性样本, 便于核对时段合计, 来源排序和手工规则命中数.
export function dnsReport(period: Period = "7d"): DnsStats {
  const start = "2026-12-23T00:00:00+08:00";
  const size = Number.parseInt(period, 10), step = 86400;
  const end = Date.parse(start) / 1000;
  const points = Array.from({ length: size }, (_, i) => {
    const age = size - i - 1, at = end - age * step;
    const queries = Math.round((52_000 + 9000 * Math.sin(age * 1.4) + 3000 * Math.cos(age * 2)) * (age ? 1 : 0.78));
    const blocked = Math.round(queries * (.18 + .045 * Math.cos(4 * age)));
    const checks = age ? 2880 : 2250, failed = age % 6 === 2 ? 24 : 4;
    const healthy = checks - failed;
    const latencyCount = healthy * 2, latencyMs = latencyCount * Math.round(25 + 14 * Math.sin(1.7 * age) + 8 * Math.cos(.43 * age));
    const requests = Math.round((queries - blocked) * (.7 + .1 * Math.sin(2.8 * age)));
    const failures = Math.min(requests, failed * 3);
    return { at, rules: true, doh: true, upstream: true, queries, blocked, mapped: Math.floor(queries / 34), allowed: 1, requests,
      failures, checks, healthy, latencyMs, latencyCount, fallbacks: age % 6 === 2 ? 1 : 0, fallbackSeconds: age % 6 === 2 ? 90 : 0 };
  });
  const blocked = points.reduce((sum, p) => sum + p.blocked, 0);
  const amounts = [.47, .26, .15, .08].map(f => Math.floor(f * blocked));
  const manual = blocked - amounts.reduce((sum, n) => sum + n, 0);
  const sources = { "anti-ad": amounts[0], adrules: amounts[1], [feed.id]: amounts[2], "hagezi-light": amounts[3] };
  const domains = ["ads.example.org", "pixel.example.net", "track.example.com", "banners.example.net", "metrics.example.org"];
  const rank = (domain: boolean) => Array.from({ length: 20 }, (_, i) => ({
    name: domain ? domains[i] ?? "ads" + i + ".example.net" : "192.168.1." + (100 + i),
    count: Math.ceil((domain ? 180 : 380) * size * (.74 ** i)),
  }));
  const deviceNames = ["客厅平板", "office-gateway-" + "a".repeat(48)];
  return {
    start, live: true, sampledAt: now, step, points,
    sources: { ...sources, manual }, subscriptionHits: sources, hits: { "suffix:sponsor.example.org": manual },
    domains: rank(true), devices: rank(false).map((row, i) => i < deviceNames.length ? { ...row, deviceName: deviceNames[i] } : row),
  };
}

export function dnsDashboard() {
  const state = dnsState([mapped("nas.lan", "192.168.1.8"),
    { ...mapped("sponsor.example.org", ""), match: "suffix", action: "block" }]);
  state.subscriptions = [feed, { ...preset, enabled: true }, { ...preset, enabled: true, id: "adrules", name: "AdRules" },
    { ...preset, enabled: true, id: "hagezi-light", name: "HaGeZi Light" }];
  return state;
}

export const dohState = {
  revision: "9".repeat(32), state: "running", config: { enabled: true, fallback: true, strategy: "auto", providers: providers.slice(0, 2) },
  health: { checkedAt: now, changedAt: now - 34560, results: [
    { latencyMs: 21, reason: "", queries: 16022, errors: 17 },
    { latencyMs: 31, reason: "", queries: 7488, errors: 28 },
  ] },
};
