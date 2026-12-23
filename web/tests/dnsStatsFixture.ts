import { periods, type DnsStats, type Period } from "../src/api/dnsStats.ts";
import { presets as providers } from "../src/api/dohProviders.ts";
import { dnsState, feed, mapped, preset } from "./dnsFixture.ts";

export const now = Date.parse("2026-12-23T18:45:00+08:00") / 1000;

// 整个页面共用同一份确定性样本, 便于核对时段合计, 来源排序和手工规则命中数.
export function dnsReport(period: Period = "24h", enhanced = false): DnsStats {
  const { size, step } = periods[period];
  const end = Math.floor(now / step) * step;
  const points = Array.from({ length: size }, (_, i) => {
    const x = i / size, at = end - (size - i - 1) * step;
    const peak = (hour: number, span: number) => Math.exp(-(((x - hour) / span) ** 2));
    const cycle = .18 + .58 * peak(.08, .11) + .7 * peak(.59, .08) + .48 * peak(.73, .045) + .66 * peak(.92, .1);
    const noise = .09 * Math.sin(51 * x) + .05 * Math.sin(7 * i) + .04 * Math.sin(111 * x);
    const queries = Math.max(1, Math.round(400 * (cycle + noise) * step / 300));
    const blocked = Math.round(queries * (.18 + .1 * Math.sin(16 * x) + .045 * Math.cos(i * 3)));
    const checks = Math.max(1, Math.round(step / 30)), failed = i === Math.floor(size * .52) || i === Math.floor(size * .81);
    const healthy = checks - (failed ? Math.min(4, checks) : 0);
    const latencyCount = healthy * 2, latencyMs = latencyCount * Math.round(25 + 14 * Math.sin(17 * x) + 8 * Math.cos(43 * x) + 25 * peak(.57, .025));
    const requests = Math.round((queries - blocked) * (.7 + .1 * Math.sin(28 * x)));
    const failures = Math.min(requests, failed ? 12 : i % 7 === 0 ? 2 : 0);
    return { at, rules: true, doh: true, upstream: true, queries, blocked, mapped: Math.floor(queries / 34), allowed: 1, requests,
      failures, checks, healthy, latencyMs, latencyCount, fallbacks: +failed, fallbackSeconds: failed ? Math.min(step, 90) : 0 };
  });
  const blocked = points.reduce((sum, p) => sum + p.blocked, 0);
  const amounts = [.47, .26, .15, .08].map(f => Math.floor(f * blocked));
  const manual = blocked - amounts.reduce((sum, n) => sum + n, 0);
  const sources = { "anti-ad": amounts[0], adrules: amounts[1], [feed.id]: amounts[2], "hagezi-light": amounts[3] };
  const domains = ["ads.example.org", "pixel.example.net", "track.example.com", "banners.example.net", "metrics.example.org"];
  const rank = (domain: boolean) => !enhanced ? [] : Array.from({ length: 20 }, (_, i) => ({
    name: domain ? domains[i] ?? "ads" + i + ".example.net" : "192.168.1." + (100 + i),
    count: Math.ceil((domain ? 1274 : 2694) * (.74 ** i)),
  }));
  return {
    revision: "5".repeat(32), enhanced, since: enhanced ? now - 86400 : 0, live: true, sampledAt: now, step, points,
    sources: { ...sources, manual }, subscriptionHits: sources, hits: { "suffix:sponsor.example.org": manual },
    domains: rank(true), devices: rank(false),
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
