import type { DnsRule, DnsSubscription } from "../src/api/dnsConfig.ts";
import type { DnsState } from "../src/api/dnsRules.ts";

export function mapped(name: string, ipv4: string, ipv6 = ""): DnsRule {
  return { name, match: "exact", action: "map", ipv4, ipv6, remark: "", enabled: true };
}

export const preset: DnsSubscription = {
  id: "anti-ad", name: "anti-AD", url: "https://anti-ad.net/domains.txt", preset: true, target: "", enabled: false,
  action: "block", format: "domains", updateHours: 24,
};

export const feed: DnsSubscription = {
  id: "c".repeat(32), preset: false, target: "", name: "去广告", url: "https://example.org/rules", enabled: true,
  action: "block", format: "auto", updateHours: 24,
};

export function dnsState(rules: DnsRule[] = []): DnsState {
  return { rules, revision: "a".repeat(32), subscriptionsRevision: "b".repeat(32), running: false, subscriptions: [{ ...preset }] };
}
