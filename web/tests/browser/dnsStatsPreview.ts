// 在 web 目录执行 node tests/browser/dnsStatsPreview.ts, 使用本地构建产物和模拟数据生成桌面与手机预览.
import { mkdir } from "node:fs/promises";
import { chromium } from "playwright";
import type { Period } from "../../src/api/dnsStats.ts";
import { dnsDashboard, dnsReport, dohState } from "../dnsStatsFixture.ts";
import { openRouter } from "./router.ts";

const destination = "../build/dns-stats";
await mkdir(destination, { recursive: true });
const browser = await chromium.launch();
try {
  for (const width of [1280, 390, 320]) {
    const page = await browser.newPage({
      viewport: { width, height: 3800 }, hasTouch: width < 980, isMobile: width < 980,
      deviceScaleFactor: width === 320 ? 1 : 2, locale: "zh-CN", timezoneId: "Asia/Shanghai", reducedMotion: "reduce",
    });
    page.setDefaultTimeout(6000);
    page.on("pageerror", error => console.error(error));
    await openRouter(page);
    await page.route("**/api/session/doh", route => route.fulfill({ json: dohState }));
    await page.route("**/api/session/dns-rules", route => route.fulfill({ json: dnsDashboard() }));
    await page.route("**/api/session/dns-stats?*", route =>
      route.fulfill({ json: dnsReport(new URL(route.request().url()).searchParams.get("range") as Period, true) }));
    await page.evaluate(() => { location.hash = "hosts"; });
    await page.getByRole("slider", { name: "查询量趋势" }).waitFor();
    await page.getByRole("slider", { name: "上游查询趋势" }).waitFor();
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(250);
    const view = width === 1280 ? "desktop" : width === 390 ? "mobile" : "narrow";
    const card = page.locator(".host-list");
    await card.screenshot({ path: destination + "/rules-" + view + ".png" });
    const box = (await page.locator(".doh-card").boundingBox())!;
    const stats = (await page.locator(".doh-card .dns-summary").boundingBox())!;
    await page.screenshot({ clip: { ...box, height: stats.y + stats.height - box.y },
      path: destination + "/doh-" + view + ".png" });
    await page.close();
  }
} finally {
  await browser.close();
}
