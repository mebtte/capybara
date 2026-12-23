import type { ProxyState } from "../src/api/proxy.ts";
import { presets } from "../src/api/dohProviders.ts";

export function proxyState(): ProxyState {
  return {
    service: {
      revision: "1".repeat(32), installed: true, enabled: true, running: true, rollback: false,
      version: "v1.19.35", recommended: "v1.19.35", size: 20698645, upload: 1024, download: 2048,
      downloadUrl: "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.35/mihomo-linux-arm64-v1.19.35.gz",
    },
    task: { state: "idle" },
    subscriptionOrderRevision: "8".repeat(32),
    subscriptions: ["A", "B"].map((name, i) => ({
      id: "s" + i, name: "订阅 " + name, revision: "2".repeat(32), autoUpdate: true, updateHours: 24,
      updatedAt: 1750000000, nextAt: 1750086400, total: 536870912, used: 100000,
      nodes: [{ name: "香港 01", delay: 31 + i, alive: true }, { name: "东京", delay: 0, alive: false }],
      current: "香港 01",
    })),
    groupOrderRevision: "7".repeat(32),
    groups: [
      { id: "g0", name: "工作", revision: "3".repeat(32), strategy: "fallback",
        members: [{ subscription: "s0", node: "香港 01" }, { subscription: "s1", node: "香港 01" }],
        current: "香港 01", currentSubscription: "s1" },
      { id: "g1", name: "已失效", revision: "4".repeat(32), strategy: "url-test", members: [{ subscription: "s0", node: "旧节点" }] },
    ],
    devices: [],
    nodeDNS: { revision: "b".repeat(32), enabled: false, fallback: false, strategy: "ordered", providers: presets.slice(0, 2) },
    programUpdateRevision: "9".repeat(32),
    rules: { direct: ["example.org"], proxy: ["203.0.113.12"], revision: "5".repeat(32), updateRevision: "6".repeat(32) },
  };
}
