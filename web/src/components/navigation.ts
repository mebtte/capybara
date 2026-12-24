import { useEffect, useState } from "react";

export const proxyPages = {
  proxy: { title: "代理概览", icon: "exchange" },
  "proxy-subscriptions": { title: "订阅", icon: "download" },
  "proxy-groups": { title: "分组", icon: "lan" },
  "proxy-rules": { title: "分流规则", icon: "settings" },
} as const;

export type ProxyPage = keyof typeof proxyPages;
export function isProxyPage(page: string): page is ProxyPage {
  return Object.hasOwn(proxyPages, page);
}

// 域名规则沿用原来的 hosts 地址, 保留已有书签.
export const dnsPages = {
  dns: { title: "DNS 概览", icon: "hosts" },
  "dns-doh": { title: "加密 DNS", icon: "lock" },
  hosts: { title: "域名规则", icon: "hosts" },
} as const;

export type DnsPage = keyof typeof dnsPages;
export function isDnsPage(page: string): page is DnsPage {
  return Object.hasOwn(dnsPages, page);
}

export const pages = {
  status: { title: "状态", icon: "activity" },
  devices: { title: "设备管理", icon: "devices" },
  wifi: { title: "WiFi", icon: "wifi" },
  ...proxyPages,
  ...dnsPages,
  tasks: { title: "定时任务", icon: "terminal" },
  sync: { title: "同步与备份", icon: "cloud" },
  speed: { title: "测速", icon: "speed" },
  logs: { title: "日志", icon: "logs" },
  system: { title: "系统", icon: "router" },
  settings: { title: "设置", icon: "settings" },
} as const;

export type Page = keyof typeof pages;
const narrowScreen = window.matchMedia("(max-width: 980px)");
const oldPlanHash = "#reboot-plan";
const oldTraffic = /^#proxy-traffic(?:\?|$)/;

function currentPage(): Page {
  if (location.hash === oldPlanHash) return "tasks";
  if (location.hash.startsWith("#proxy?") || oldTraffic.test(location.hash)) return "proxy";
  if (location.hash.startsWith("#sync?")) return "sync";
  const name = location.hash.slice(1);
  return Object.hasOwn(pages, name) ? name as Page : "status";
}

export function useNavigation() {
  const [page, setPage] = useState(currentPage);
  const [narrow, setNarrow] = useState(narrowScreen.matches);
  const [compact, setCompact] = useState(false);
  const [drawer, setDrawer] = useState(false);

  useEffect(() => {
    // 抽屉与桌面折叠状态独立, 跨过断点时关闭浮层并保留桌面偏好.
    function resize() {
      setNarrow(narrowScreen.matches);
      setDrawer(false);
    }
    function navigate() {
      const next = currentPage();
      // 旧书签和站内跳转共用新入口, 替换当前位置以保留返回路径.
      if (location.hash === oldPlanHash) history.replaceState(history.state, "", "#" + next);
      if (oldTraffic.test(location.hash)) {
        const query = location.hash.split("?")[1] || "days=7";
        history.replaceState(history.state, "", "#proxy?" + query);
      }
      setPage(next);
      setDrawer(false);
      // 带目标的页面在对应卡片载入后定位.
      if (!/^#(proxy|sync)\?/.test(location.hash)) window.scrollTo({ top: 0 });
    }
    if (location.hash === oldPlanHash || oldTraffic.test(location.hash)) navigate();
    narrowScreen.addEventListener("change", resize);
    window.addEventListener("hashchange", navigate);
    return () => {
      narrowScreen.removeEventListener("change", resize);
      window.removeEventListener("hashchange", navigate);
    };
  }, []);

  function select(next: Page) {
    setDrawer(false);
    if (next === page && !/^#(proxy|sync)\?/.test(location.hash)) window.scrollTo({ top: 0 });
    else location.hash = next;
  }

  return {
    page, select, narrow, drawer, setDrawer, collapsed: !narrow && compact,
    toggle: () => setCompact(value => !value),
  };
}
