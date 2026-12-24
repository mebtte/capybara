import type { Page } from "playwright";
import { simulateWiFi } from "../../dev/wifiSimulation.ts";
import { dnsState, mapped } from "../dnsFixture.ts";
import { proxyState } from "../proxyFixture.ts";
import { proxyReport } from "../proxyTrafficFixture.ts";
import { presets } from "../../src/api/dohProviders.ts";
import type { SyncStatus } from "../../src/api/webdav.ts";

const routerTime = "2026-12-20T09:10:11+08:00";
const mac = "02:12:34:56:78:9a";
const ipv6 = "2001:db8:1234:5678:abcd:abcd:abcd:abcd";
const link = { up: true, device: "br-lan", address: "192.168.1.1", protocol: "static", uptime: 12345 };
export const session = {
  user: "root",
  runtimeUser: { uid: 0, name: "root" },
  system: {
    hostname: "OpenWrt", model: "GL.iNet GL-MT6000", version: "24.10.2", kernel: "6.6.93",
    target: "mediatek/filogic", uptime: 1234567, cpuUsage: 12.5, cpuCores: 2,
    memoryTotal: 1073741824, memoryAvailable: 768606208, memoryFree: 536870912,
    disk: { total: 901256 * 1024, used: 44084 * 1024 },
    wifiCount: 2, deviceCount: 2,
    lan: link, wan: { ...link, device: "eth1", protocol: "dhcp", address: "10.1.2.3",
      rate: { download: 13107200, upload: 655360 } },
  },
};

export function syncStatus(time: string, configured = false): SyncStatus {
  return {
    revision: "a".repeat(32), configured, enabled: false, running: false, lastAt: 0, nextAt: 0,
    plan: { kind: "daily", time, day: 0 }, timezone: "Asia/Shanghai",
  };
}

// 覆盖窄屏上容易撑开布局的长文本, 双频网络和多地址设备.
const responses = {
  proxy: proxyState(),
  "proxy/rules-sync": syncStatus("00:00"),
  "proxy/outlets-sync": syncStatus("00:09"),
  "dns-rules": dnsState([mapped("home.lan", "192.168.1.1"), mapped("a".repeat(63) + ".lan", "", ipv6)]),
  "dns-subscriptions/sync": syncStatus("00:05"),
  "hosts/sync": syncStatus("00:03"),
  hostname: { hostname: session.system.hostname, configured: session.system.hostname },
  tasks: { time: Date.parse(routerTime) / 1000, timezone: "Asia/Shanghai", interpreters: ["sh"], tasks: [] },
  "tasks/backup": syncStatus("00:07"),
  "power-history": { history: [{ started: routerTime, stopped: null, current: true }] },
  doh: { revision: "c".repeat(32), state: "missing",
    config: { enabled: false, fallback: true, strategy: "auto", providers: presets } },
  "doh/setup": { state: "idle", reason: "" },
  hosts: { revision: "a".repeat(32), hosts: [
    { name: "home.lan", ip: "192.168.1.1" }, { name: "a".repeat(63) + ".lan", ip: ipv6 },
  ] },
  devices: { devices: [{
    mac, connection: "wifi", ssid: "客厅", band: "5g", interface: "phy1-ap0", signal: -54,
    connectedSeconds: 7560, addresses: ["192.168.1.104", ipv6], hostname: "Living-Room",
  }, {
    mac: "02:12:34:56:78:9b", connection: "wired", ssid: "", interface: "lan1", signal: null,
    connectedSeconds: null, addresses: [ipv6], hostname: "a".repeat(63),
  }] },
  "device-blocks": { devices: [] },
  "device-rates": { [mac]: { download: 1048576, upload: 1024 } },
  "device-limits": { limits: [{ mac, download: 102400, upload: 20480 }], offloading: false, active: true },
  "traffic-reset": { revision: "b".repeat(32) },
  "device-traffic": { mac, start: routerTime, daily: [], totals: Array(5).fill({ download: 8765432109, upload: 123456789 }) },
  logs: { serverTime: routerTime, debugUntil: null, entries: [{
    time: routerTime, level: "INFO", module: "devices", action: "devices.list", message: "已加载连接设备",
    result: "ok", requestId: "0123456789abcdef", status: 200,
  }] },
  timezone: { routerTime, current: "Asia/Shanghai", zones: ["Asia/Shanghai", "Asia/Tokyo"], revision: "a".repeat(32) },
  settings: { port: 8080, fixed: false },
  webdav: { revision: "a".repeat(32), address: "", username: "", hasPassword: false },
  recovery: { revision: "a".repeat(32), tasks: [] },
  update: { state: "ready", current: "1.0.0", latest: "1.0.1", supported: true },
  firmware: { state: "idle", current: session.system.version, revision: "a".repeat(32), needsSetup: false },
};

export async function openRouter(page: Page, signedIn = true) {
  const wifi = await simulateWiFi().loadWiFi();
  if (wifi) wifi.networks[1].ssid = "w".repeat(32);
  const data = new Map(Object.entries({ ...responses, wifi }));
  // 直接在浏览器中提供构建产物和同源接口, 所有请求都由本地测试处理.
  await page.route("**/*", async route => {
    const req = route.request();
    const { pathname } = new URL(req.url());
    if (pathname === "/api/session") {
      if (req.method() === "POST") signedIn = true;
      if (req.method() === "DELETE") {
        signedIn = false;
        return route.fulfill({ status: 204 });
      }
      return signedIn ? route.fulfill({ json: session }) : route.fulfill({ status: 401 });
    }
    if (pathname === "/api/session/tasks/history") return route.fulfill({ json: [] });
    if (pathname === "/api/session/proxy-traffic" && req.method() === "GET") {
      return route.fulfill({ json: proxyReport(new URL(req.url()).searchParams) });
    }
    if (pathname.startsWith("/api/")) {
      const json = data.get(pathname.slice("/api/session/".length));
      return json && req.method() === "GET" ? route.fulfill({ json }) : route.fulfill({ status: 404 });
    }
    return route.fulfill({ path: "dist" + (pathname === "/" ? "/index.html" : pathname) });
  });
  await page.goto("http://capybara.test/");
}
