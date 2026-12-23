import { after, before, test } from "node:test";
import { chromium, type Browser } from "playwright";
import { openRouter } from "./router.ts";
import { checkSearchField } from "./searchField.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

for (const width of [320, 390, 1280]) {
  for (const [view, name] of [
    ["hosts", "搜索域名或备注"], ["proxy-rules", "筛选规则"], ["devices", "搜索设备"], ["logs", "搜索日志"],
  ]) {
    test(width + "px " + name + "的放大镜居中, 文字与分隔线留有间距", async t => {
      const page = await browser.newPage({
        viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: width < 980, locale: "zh-CN", reducedMotion: "reduce",
      });
      t.after(() => page.close());
      page.setDefaultTimeout(5000);
      await openRouter(page);
      await page.evaluate(key => { location.hash = key; }, view);
      await checkSearchField(page.getByRole("searchbox", { name, exact: true }));
    });
  }
}
