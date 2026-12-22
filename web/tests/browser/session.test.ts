import { strict as assert } from "node:assert";
import { readdirSync } from "node:fs";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser, type Page } from "playwright";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

const endpoint = "**/api/session";
// UTM 开发部署合并脚本, 手机刷新只需等待会话. 标准构建还会独立加载管理页面.
const singleScript = readdirSync("dist/assets").filter(name => name.endsWith(".js")).length === 1;

async function openWiFi(t: TestContext, width = 1280) {
  const page = await browser.newPage({
    viewport: { width, height: 740 }, hasTouch: true, isMobile: width < 980, reducedMotion: "reduce", locale: "zh-CN",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  await page.evaluate(() => { location.hash = "wifi"; });
  const network = page.locator(".wifi-network").first();
  await network.waitFor();
  return { page, network };
}

async function checkPendingPage(page: Page) {
  assert.equal(new URL(page.url()).hash, "#wifi");
  assert.equal(await page.locator(".login-page, .router-card, input[type=password]").count(), 0);
  assert.deepEqual(await page.getByRole("main").boundingBox(), { x: 0, y: 0, ...page.viewportSize() });
}

for (const [step, path, width] of [
  ["恢复会话", endpoint, 1280],
  singleScript ? ["手机恢复会话", endpoint, 320] as const : ["加载管理页面", "**/assets/Overview-*.js", 320] as const,
] as const) {
  test(`刷新时${step}期间显示独立加载提示, 完成后回到 WiFi`, async t => {
    const { page, network } = await openWiFi(t, width);
    // 暂停实际请求, 分别检查会话查询与页面懒加载两个阶段.
    const gate = Promise.withResolvers<void>();
    await page.route(path, async route => {
      await gate.promise;
      return route.fallback();
    }, { times: 1 });
    try {
      const [request] = await Promise.all([page.waitForRequest(path), page.reload({ waitUntil: "domcontentloaded" })]);
      assert.equal(request.method(), "GET");
      const status = page.getByRole("status").filter({ hasText: "正在连接路由器..." });
      await status.waitFor();
      await checkPendingPage(page);
      const box = await status.boundingBox();
      assert.ok(box && Math.abs(box.x + box.width / 2 - width / 2) < 1);
      assert.ok(Math.abs(box.y + box.height / 2 - page.viewportSize()!.height / 2) < 1);
      const spinner = status.locator('[data-slot="spinner"]');
      await spinner.waitFor();
      assert.equal(await spinner.evaluate(el => getComputedStyle(el).animationName), "none");
      await page.emulateMedia({ reducedMotion: "no-preference" });
      assert.notEqual(await spinner.evaluate(el => getComputedStyle(el).animationName), "none");
    } finally {
      gate.resolve();
    }
    await network.waitFor();
    assert.equal(new URL(page.url()).hash, "#wifi");
  });
}

test("刷新时会话过期显示登录表单并清除原页面地址", async t => {
  const { page } = await openWiFi(t);
  await page.route(endpoint, route => route.fulfill({ status: 401 }), { times: 1 });
  await page.reload();
  await page.getByRole("form", { name: "登录" }).getByLabel("root 密码").waitFor();
  await page.waitForURL(url => url.hash === "");
});

test("折叠侧边栏退出登录时, Esc 保留当前页面, 确认后只发送一次退出请求", async t => {
  const { page, network } = await openWiFi(t);
  const logout = page.getByRole("button", { name: "退出登录" });
  const dialog = page.getByRole("dialog", { name: "退出登录" });
  const gate = Promise.withResolvers<void>();
  let requests = 0;
  await page.route(endpoint, async route => {
    if (route.request().method() === "DELETE") {
      requests++;
      await gate.promise;
    }
    return route.fallback();
  });

  try {
    await page.getByRole("button", { name: "收起侧边栏" }).click();
    await logout.press("Enter");
    await dialog.waitFor();
    await page.keyboard.press("Escape");
    await dialog.waitFor({ state: "hidden" });
    assert.equal(requests, 0);
    assert.equal(new URL(page.url()).hash, "#wifi");
    assert.ok(await network.isVisible());

    await logout.click();
    await dialog.getByRole("button", { name: "确认退出" }).click();
    await dialog.getByText("正在退出").waitFor();
    assert.ok(await dialog.getByRole("button", { name: "取消" }).isDisabled());
    await page.keyboard.press("Escape");
    assert.ok(await dialog.isVisible());
  } finally {
    gate.resolve();
  }
  await page.getByRole("form", { name: "登录" }).waitFor();
  await page.waitForURL(url => url.hash === "");
  assert.equal(requests, 1);
});

for (const failure of ["服务繁忙", "连接中断"]) {
  test(`手机刷新时${failure}保留页面地址, 重试成功后回到 WiFi`, async t => {
    const { page, network } = await openWiFi(t, 320);
    await page.route(endpoint, route => failure === "服务繁忙"
      ? route.fulfill({ status: 503 }) : route.abort("connectionreset"), { times: 1 });
    await page.reload();
    await page.getByRole("alert").filter({ hasText: /暂时无法连接 OpenWrt|连接失败/ }).waitFor();
    await checkPendingPage(page);
    const retry = page.getByRole("button", { name: "重试", exact: true });
    const [request] = await Promise.all([page.waitForRequest(endpoint), retry.tap()]);
    assert.equal(request.method(), "GET");
    await network.waitFor();
    assert.equal(new URL(page.url()).hash, "#wifi");
  });
}
