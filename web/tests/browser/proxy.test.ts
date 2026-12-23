import { strict as assert } from "node:assert";
import { after, before, test, type TestContext } from "node:test";
import { chromium, type Browser } from "playwright";
import { proxyState } from "../proxyFixture.ts";
import { openRouter } from "./router.ts";

let browser: Browser;
before(async () => { browser = await chromium.launch(); });
after(async () => { await browser?.close(); });

async function open(t: TestContext, width: number) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, isMobile: width < 980, hasTouch: true, locale: "zh-CN", reducedMotion: "reduce",
  });
  t.after(() => page.close());
  page.setDefaultTimeout(5000);
  await openRouter(page);
  const state = proxyState();
  const writes: unknown[] = [];
  await page.route("**/api/session/proxy", route => {
    const req = route.request();
    if (req.method() === "POST") {
      const body = req.postDataJSON();
      writes.push(body);
      if (body.action === "subscription") {
        // 订阅地址只在提交时写入, 返回列表仅含公开元数据和新的版本.
        const { name, updateHours } = body;
        const revision = writes.length.toString(16).padStart(32, "0");
        const existing = state.subscriptions.find(sub => sub.id === body.id);
        if (body.revision !== (existing?.revision ?? "")) return route.fulfill({ status: 412 });
        const updatedAt = existing?.updatedAt ?? 1750000000;
        const fields = { name, revision, updateHours, autoUpdate: updateHours > 0, updatedAt,
          nextAt: updateHours ? updatedAt + updateHours * 3600 : undefined };
        if (existing) Object.assign(existing, fields);
        else state.subscriptions.push({ id: "created", ...fields, nodes: [] });
      }
      if (body.action === "device") {
        if (body.revision !== (state.devices[0]?.revision ?? "")) return route.fulfill({ status: 412 });
        state.devices = body.mode === "direct" ? [] : [{ ...body, revision: "d".repeat(32) }];
      }
      if (body.action === "rule" || body.action === "delete-rule") {
        // 只替换或移除当前规则. 并发修改其它地址时, 保留另一端的变更.
        const { original, mode, value, remark } = body;
        const remarks: Record<string, string> = state.rules.remarks ??= {};
        const target = mode === "direct" ? state.rules.direct : state.rules.proxy;
        if (original) {
          const source = original.mode === "direct" ? state.rules.direct : state.rules.proxy;
          const index = source.indexOf(original.value);
          if (index < 0 || remarks[original.value] !== original.remark) return route.fulfill({ status: 412 });
          delete remarks[original.value];
          if (body.action === "rule" && source === target) source[index] = value;
          else source.splice(index, 1);
        }
        if (body.action === "rule") {
          if (original?.mode !== mode) target.push(value);
          const next = remark ?? original?.remark;
          if (next) remarks[value] = next;
        }
        state.rules.revision = writes.length.toString(16).padStart(32, "0");
      }
      if (body.action === "rule-update-target") {
        if (body.revision !== state.rules.updateRevision) return route.fulfill({ status: 412 });
        state.rules.updateTarget = body.target;
        state.rules.updateRevision = writes.length.toString(16).padStart(32, "0");
      }
    }
    return route.fulfill({ json: state });
  });
  const button = (name: string) => page.getByRole("button", { name, exact: true });
  const tab = (name: string) => page.getByRole("tab", { name, exact: true });
  const kernel = page.locator(".proxy-card").filter({ hasText: "Mihomo 内核" });
  const update = page.getByRole("dialog", { name: "更新 Mihomo 内核", exact: true });
  async function closeUpdate() {
    await update.getByRole("button", { name: "关闭", exact: true }).tap();
    await update.waitFor({ state: "hidden" });
  }
  async function ruleCounts(direct: number, proxy: number) {
    for (const [label, count] of Object.entries({ 全部: direct + proxy, 直连: direct, 代理: proxy })) {
      const badge = tab(label + " " + count + " 条").locator(".rule-count");
      await badge.waitFor();
      assert.equal(await badge.innerText(), String(count));
    }
  }
  // Select 浮层离场动画也会短暂保留 dialog 角色, 单独等待编辑表单关闭.
  const dialog = page.locator(".modal__dialog:not(.device-dialog)");
  async function layout() {
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1));
    assert.ok(await page.locator(".proxy-card, .modal__dialog, .modal__body").evaluateAll(
      items => items.every(el => el.scrollWidth <= el.clientWidth + 1)));
  }
  async function visit(key: string) {
    await page.evaluate(k => { location.hash = k; }, key);
  }
  return { page, button, tab, ruleCounts, dialog, state, writes, visit, layout, kernel, update, closeUpdate };
}

for (const width of [320, 1280]) {
  test(width + "px 全部规则用图标和颜色区分直连与代理, 分类后地址和备注靠左对齐", async t => {
    const { page, state, tab, visit, layout } = await open(t, width);
    const direct = state.rules.direct[0], proxy = state.rules.proxy[0];
    state.rules.remarks = { [direct]: "公司网站", [proxy]: "媒体服务" };
    const list = page.getByRole("list", { name: "自定义规则" });
    const badges = list.locator(".rule-mode.chip");
    await visit("proxy-rules");
    await list.waitFor();
    assert.deepEqual(await badges.allTextContents(), ["直连", "代理"]);
    await badges.nth(0).locator("svg.arrow").waitFor();
    await badges.nth(1).locator("svg.globe").waitFor();
    const colors = await badges.evaluateAll(items => items.map(el => getComputedStyle(el).color));
    assert.notEqual(colors[0], colors[1]);
    await layout();
    for (const [mode, value] of [["直连", direct], ["代理", proxy]]) {
      await tab(mode + " 1 条").tap();
      const row = list.getByRole("listitem");
      await row.getByText(value, { exact: true }).waitFor();
      assert.equal(await badges.count(), 0);
      assert.equal(await list.getByText(mode, { exact: true }).count(), 0);
      const note = row.getByText(state.rules.remarks[value], { exact: true });
      await note.waitFor();
      const left = await row.evaluate(el => el.getBoundingClientRect().left);
      for (const field of [row.locator("bdi"), note]) {
        assert.ok(Math.abs(await field.evaluate(el => el.getBoundingClientRect().left) - left) <= 1);
      }
      for (const action of ["编辑", "删除"]) {
        const control = row.getByRole("button", { name: action + " " + value, exact: true });
        await control.waitFor();
        assert.ok(await control.isEnabled());
      }
      await layout();
    }
  });

  test(width + "px 自定义规则按类型和关键词统计各标签数量, 在代理标签添加规则", async t => {
    const { page, state, button, tab, ruleCounts, dialog, visit, layout, writes } = await open(t, width);
    const { direct, proxy, revision } = state.rules;
    direct.push("2001:db8::1", "192.0.2.0/24");
    proxy.push("api.example.net", "2001:db8::/32");
    const search = page.getByRole("searchbox", { name: "筛选规则" });
    const type = page.getByRole("button", { name: /规则类型/ });
    const list = page.getByRole("list", { name: "自定义规则" });
    async function showType(name: string) {
      await type.tap();
      await page.getByRole("option", { name, exact: true }).tap();
    }
    async function check(...values: string[]) {
      await list.getByText(values[0], { exact: true }).waitFor();
      assert.deepEqual(await list.locator("bdi").allTextContents(), values);
    }
    await visit("proxy-rules");
    await page.locator(".proxy-line").getByText("自定义规则", { exact: true }).waitFor();
    await check(...direct, ...proxy);
    await ruleCounts(3, 3);
    assert.equal(await tab("全部 6 条").getAttribute("aria-selected"), "true");
    await showType("IP 地址");
    await check("2001:db8::1", "203.0.113.12");
    await ruleCounts(1, 1);
    await showType("CIDR 网段");
    await check("192.0.2.0/24", "2001:db8::/32");
    await tab("直连 1 条").tap();
    await check("192.0.2.0/24");
    await ruleCounts(1, 1);
    await layout();
    await tab("全部 2 条").tap();
    await showType("域名");
    await check("example.org", "api.example.net");
    await search.fill("  API.ex  ");
    await check("api.example.net");
    await ruleCounts(0, 1);
    await search.fill("  ExAMple  ");
    await tab("直连 1 条").tap();
    await check("example.org");
    await tab("代理 1 条").tap();
    await check("api.example.net");
    await ruleCounts(1, 1);
    assert.equal((await search.inputValue()).trim().toLowerCase(), "example");
    await showType("IP 地址");
    await page.getByText("没有匹配的规则").waitFor();
    await ruleCounts(0, 0);
    await layout();
    await button("清空筛选").tap();
    assert.equal(await search.inputValue(), "");
    await ruleCounts(3, 3);
    assert.equal(await tab("代理 3 条").getAttribute("aria-selected"), "true");
    await check(...proxy);
    assert.deepEqual(writes, []);

    await button("添加规则").tap();
    await dialog.getByRole("button", { name: /处理方式/ }).getByText("代理", { exact: true }).waitFor();
    await dialog.getByLabel("匹配地址").fill("new.example.net");
    await dialog.getByLabel("备注").fill("媒体服务");
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await list.getByText("媒体服务", { exact: true }).waitFor();
    await ruleCounts(3, 4);
    await search.fill("媒体");
    await check("new.example.net");
    await ruleCounts(0, 1);
    assert.deepEqual(writes, [{ action: "rule", revision, mode: "proxy", value: "new.example.net", remark: "媒体服务" }]);
  });

  test(width + "px 单独修改和清空自定义规则备注, 保存时核对原备注", async t => {
    const { page, state, button, dialog, visit, layout, writes } = await open(t, width);
    const rule = { mode: "direct", value: "example.org" };
    const change = { action: "rule", ...rule };
    const { revision } = state.rules;
    state.rules.remarks = { [rule.value]: "旧备注" };
    const list = page.getByRole("list", { name: "自定义规则" });
    await visit("proxy-rules");
    for (const [previous, next] of [["旧备注", "办公服务"], ["办公服务", ""]]) {
      await list.getByText(previous, { exact: true }).waitFor();
      await button("编辑 " + rule.value).tap();
      const remark = dialog.getByLabel("备注");
      assert.equal(await remark.inputValue(), previous);
      assert.ok(await button("保存").isDisabled());
      await remark.fill("字".repeat(129));
      await dialog.getByRole("alert").waitFor();
      assert.ok(await button("保存").isDisabled());
      await remark.fill(next);
      await layout();
      await button("保存").tap();
      await dialog.waitFor({ state: "hidden" });
      await list.getByText(previous, { exact: true }).waitFor({ state: "hidden" });
    }
    assert.deepEqual(await list.locator("bdi").allTextContents(), [rule.value, "203.0.113.12"]);
    assert.deepEqual(writes, [
      { ...change, revision, original: { ...rule, remark: "旧备注" }, remark: "办公服务" },
      { ...change, revision: "1".padStart(32, "0"), original: { ...rule, remark: "办公服务" }, remark: "" },
    ]);
  });

  test(width + "px 自定义规则逐条添加, 更换处理方式和确认删除, 保留其它规则", async t => {
    const { page, state, button, ruleCounts, dialog, visit, layout, writes } = await open(t, width);
    const { revision, updateRevision } = state.rules;
    const list = page.getByRole("list", { name: "自定义规则" });
    const address = dialog.getByRole("textbox", { name: /匹配地址/ });
    const mode = dialog.getByRole("button", { name: /处理方式/ });
    const domain = "a".repeat(63) + ".example.org";
    const network = "2001:db8::/32";
    await visit("proxy-rules");
    await list.getByText("example.org", { exact: true }).waitFor();
    assert.equal(await list.getByRole("listitem").count(), 2);
    await button("添加规则").tap();
    await address.waitFor();
    assert.equal(await address.count(), 1);
    assert.ok(await button("保存").isDisabled());
    // 直接模拟带换行的剪贴板, 确认浏览器将多行拼成一个域名前已阻止粘贴.
    const blocked = await address.evaluate(input => {
      const clipboardData = new DataTransfer();
      clipboardData.setData("text/plain", "a.example\nb.example");
      return !input.dispatchEvent(new ClipboardEvent("paste", { clipboardData, bubbles: true, cancelable: true }));
    });
    assert.ok(blocked);
    await dialog.getByRole("alert").waitFor();
    assert.equal(await address.inputValue(), "");
    await address.fill("203.0.113.12");
    assert.ok(await button("保存").isDisabled());
    await address.fill(domain);
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await list.getByText(domain, { exact: true }).waitFor();
    await ruleCounts(2, 1);
    await layout();
    await button("编辑 " + domain).tap();
    assert.equal(await address.inputValue(), domain);
    assert.ok(await button("保存").isDisabled());
    await address.fill(network);
    await mode.tap();
    await page.getByRole("option", { name: "代理", exact: true }).tap();
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await list.getByRole("listitem").filter({ hasText: network }).getByText("代理", { exact: true }).waitFor();
    await ruleCounts(1, 2);
    assert.equal(await list.getByText(domain, { exact: true }).count(), 0);
    await button("删除 " + network).tap();
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(writes.length, 2);
    await button("删除 " + network).tap();
    assert.ok((await dialog.innerText()).includes(network));
    await dialog.getByRole("button", { name: "删除", exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(await list.locator("bdi").allTextContents(), ["example.org", "203.0.113.12"]);
    await ruleCounts(1, 1);
    assert.equal(state.rules.updateRevision, updateRevision);
    assert.deepEqual(writes, [
      { action: "rule", revision, mode: "direct", value: domain },
      { action: "rule", revision: "1".padStart(32, "0"), mode: "proxy", value: network, original: { mode: "direct", value: domain } },
      { action: "delete-rule", revision: "2".padStart(32, "0"), original: { mode: "proxy", value: network } },
    ]);
  });

  test(width + "px 规则库选择更新出口, 提示空分组, 按新版本更新并保护引用", async t => {
    const { page, state, button, tab, dialog, visit, layout, writes } = await open(t, width);
    const revision = state.rules.updateRevision;
    await visit("proxy-rules");
    await page.locator(".proxy-line").filter({ has: button("更换出口") }).getByText("直连", { exact: true }).waitFor();
    await button("更换出口").tap();
    assert.ok(await button("保存").isDisabled());
    const select = dialog.getByRole("button", { name: /更新出口/ });
    await select.tap();
    await page.getByRole("option", { name: "分组 · 已失效" }).tap();
    await dialog.getByText(/分组为空, 规则库将沿用/).waitFor();
    await layout();
    await select.tap();
    await page.getByRole("option", { name: "分组 · 工作" }).tap();
    assert.equal(writes.length, 0);
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText("分组 · 工作", { exact: true }).waitFor();
    await layout();
    await button("更新规则库").tap();
    await visit("proxy-groups");
    await tab("工作").tap();
    await button("删除").tap();
    await dialog.getByText(/规则库正在使用此出口/).waitFor();
    assert.ok(await dialog.getByRole("button", { name: "删除", exact: true }).isDisabled());
    await layout();
    assert.deepEqual(writes, [
      { action: "rule-update-target", target: "g0", revision },
      { action: "refresh-rules", revision: "1".padStart(32, "0") },
    ]);
  });

  test(width + "px 主动检查 Mihomo 更新, 确认后下载, 失败重试并保留启停状态", async t => {
    const { page, state, button, dialog, visit, layout, writes, kernel, update, closeUpdate } = await open(t, width);
    const { service } = state;
    service.running = service.enabled = width === 1280;
    service.size = 20 * 1024 * 1024;
    const revision = service.revision;
    const packageRevision = "a".repeat(32);
    await page.route("**/api/session/proxy", route => {
      if (route.request().method() !== "POST") return route.fallback();
      const command = route.request().postDataJSON();
      writes.push(command);
      state.task = command.action === "check-update" ? { state: "running", action: command.action }
        : { state: "running", action: command.action, downloaded: service.size / 2 };
      return route.fulfill({ status: 202, json: state });
    });
    await visit("proxy");
    await kernel.getByText("当前版本 v1.19.35").waitFor();
    const actions = kernel.getByRole("group", { name: "内核操作", exact: true });
    const row = await Promise.all(["检查更新", "手动上传", "卸载内核"].map(name =>
      actions.getByRole("button", { name, exact: true }).evaluate(button => {
        const { left, right, top, height } = button.getBoundingClientRect();
        return { left, right, center: top + height / 2 };
      })));
    assert.ok(row.every((b, i) => Math.abs(b.center - row[0].center) <= 1 && (!i || row[i - 1].right <= b.left)));
    await layout();
    await button("卸载内核").tap();
    await dialog.getByRole("heading", { name: "卸载内核" }).waitFor();
    assert.equal(await update.count(), 0);
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(writes.length, 0);
    assert.equal(await button("更新内核").count(), 0);
    await button("检查更新").tap();
    await update.getByText("正在检查 Mihomo 更新").waitFor();
    await closeUpdate();
    assert.ok(await button("手动上传").isDisabled());
    await button("查看进度").tap();
    await update.getByText("正在检查 Mihomo 更新").waitFor();
    assert.deepEqual(writes, [{ action: "check-update", revision }]);
    service.packageRevision = packageRevision;
    service.latest = service.recommended = "v1.20.0";
    service.downloadUrl = service.downloadUrl.replaceAll(service.version, service.latest);
    state.task = { state: "success", action: "check-update" };
    await update.getByText("可更新至 v1.20.0 · 20 MiB").waitFor();
    await update.getByText("当前版本 v1.19.35").waitFor();
    assert.equal(await update.getByRole("link", { name: /下载 mihomo/ }).getAttribute("href"), service.downloadUrl);
    await update.getByRole("link", { name: "发布说明" }).waitFor();
    assert.equal(await update.getByRole("button", { name: "手动上传" }).count(), 0);
    await layout();
    await closeUpdate();
    // 有新版本时, 卡片上始终只有一个更新入口. 本地上传使用独立的文件确认.
    assert.equal(await button("检查更新").count(), 0);
    assert.equal(await kernel.getByText(/可更新至/).count(), 0);
    assert.equal(await kernel.getByRole("link", { name: /下载 mihomo/ }).count(), 0);
    await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
    await dialog.getByText(/从 v1.19.35 更新至 v1.20.0/).waitFor();
    assert.equal(await update.count(), 0);
    await dialog.getByText("取消", { exact: true }).tap();
    await dialog.waitFor({ state: "hidden" });
    await button("更新内核").tap();
    await update.getByText(service.enabled ? /重启代理服务/ : /代理保持停用/).waitFor();
    assert.deepEqual(writes, [{ action: "check-update", revision }]);
    await layout();
    await button("确认更新").tap();
    await update.getByText("50%", { exact: true }).waitFor();
    await layout();
    await closeUpdate();
    assert.equal(await page.getByRole("progressbar").count(), 0);
    assert.ok(await button("手动上传").isDisabled());
    await button("查看进度").tap();
    await update.getByText("50%", { exact: true }).waitFor();
    assert.deepEqual(writes.slice(1), [{ action: "update", revision: packageRevision }]);
    state.task = { state: "failed", action: "update", reason: "内核下载失败" };
    await update.getByText("内核下载失败").waitFor();
    await closeUpdate();
    assert.equal(await page.getByText("内核下载失败").count(), 0);
    await button("查看详情").tap();
    await update.getByText("内核下载失败").waitFor();
    await button("重试更新").tap();
    await update.getByText("50%", { exact: true }).waitFor();
    service.version = service.recommended;
    service.rollback = true;
    state.task = { state: "success", action: "update" };
    await update.getByText("更新成功").waitFor();
    await update.getByText("当前版本 v1.20.0").waitFor();
    await closeUpdate();
    await kernel.getByText("当前版本 v1.20.0").waitFor();
    await page.getByText(service.enabled ? "运行中" : "已停用").waitFor();
    await button("回退内核").waitFor();
    await button("检查更新").waitFor();
    assert.equal(await button("更新内核").count(), 0);
    assert.deepEqual(writes.slice(1), Array(2).fill({ action: "update", revision: packageRevision }));
    await layout();
  });

  test(width + "px 内核卡片显示下载百分比和容量, 刷新后接续进度, 安装期间显示当前步骤", async t => {
    const { page, state, button, visit, layout, kernel } = await open(t, width);
    state.service.installed = state.service.running = state.service.enabled = false;
    state.service.size = 20 * 1024 * 1024;
    const bar = kernel.getByRole("progressbar");
    await page.route("**/api/session/proxy", route => {
      if (route.request().method() !== "POST") return route.fallback();
      state.task = { state: "running", action: "install", downloaded: 0 };
      return route.fulfill({ status: 202, json: state });
    });
    await visit("proxy");
    await button("安装并启用").tap();
    await bar.getByText("0%", { exact: true }).waitFor();
    state.task.downloaded = 12 * 1024 * 1024;
    await bar.getByText("60%", { exact: true }).waitFor();
    assert.equal(await bar.getAttribute("aria-valuenow"), "60");
    await kernel.getByText("12 MiB / 20 MiB").waitFor();
    assert.ok(await button("手动上传").isDisabled());
    await layout();
    await page.reload();
    await bar.getByText("60%", { exact: true }).waitFor();
    state.task.downloaded = state.service.size;
    await bar.getByText("100%", { exact: true }).waitFor();
    await layout();

    state.task = { state: "running", action: "install", progress: "正在检查并安装代理组件" };
    await bar.getByText(state.task.progress).waitFor();
    assert.equal(await bar.getAttribute("aria-valuenow"), null);
    assert.equal(await page.getByText(/100%/).count(), 0);
    state.task = { state: "success", action: "install" };
    state.service.installed = state.service.running = state.service.enabled = true;
    await kernel.getByText("当前版本 " + state.service.version).waitFor();
    assert.equal(await bar.count(), 0);
    await page.getByText("运行中").waitFor();
    await button("检查更新").waitFor();
  });

  for (const kind of ["订阅", "分组"]) {
    test(width + "px " + kind + "标签直接切换节点列表, 同名节点按来源区分, 选中项移除后回到全部", async t => {
      const { page, button, tab, state, visit, layout, writes } = await open(t, width);
      const outlets = kind === "订阅" ? state.subscriptions : state.groups;
      const rows = page.getByRole("tabpanel").getByRole("list", { name: "节点列表" }).locator("li");
      for (let i = 2; i < 7; i++) {
        const name = kind + " " + i + "x".repeat(60);
        if (kind === "订阅") state.subscriptions.push({ ...state.subscriptions[0], id: "s" + i, name });
        else state.groups.push({ ...state.groups[0], id: "g" + i, name, members: [...state.groups[0].members].reverse() });
      }
      async function checkView(name: string) {
        await page.getByRole("tab", { name, exact: true, selected: true }).waitFor();
        await rows.first().waitFor();
        const all = name === "全部";
        const nodes = await rows.allTextContents();
        assert.equal(await button("编辑").count(), all ? 0 : 1);
        if (kind === "订阅") {
          assert.equal(nodes.length, all ? outlets.length * 2 : 2);
          const hk = nodes.filter(row => row.includes("香港 01"));
          if (all) {
            for (const sub of outlets) assert.equal(hk.filter(row => row.includes(sub.name)).length, 1);
          } else {
            assert.equal(hk.length, 1);
            assert.ok(hk[0].includes(name === "订阅 B" ? "32 ms" : "31 ms"));
            assert.ok(nodes.some(row => row.includes("东京")));
          }
        } else if (all) {
          // 多个分组复用相同成员, 两个来源的同名节点各展示一次.
          assert.equal(nodes.length, 3);
          for (const sub of state.subscriptions) {
            assert.ok(nodes.some(row => row.includes("香港 01") && row.includes(sub.name)
              && row.includes("工作") && row.includes(outlets[2].name)));
          }
        } else if (name === "已失效") {
          assert.equal(nodes.length, 1);
          assert.ok(nodes[0].includes("旧节点") && nodes[0].includes("已移除"));
          await page.getByText("分组为空, 当前使用直连.").waitFor();
        } else {
          assert.deepEqual(nodes.map(row => row.match(/订阅 [AB]/)?.[0]),
            name === "工作" ? ["订阅 A", "订阅 B"] : ["订阅 B", "订阅 A"]);
        }
        await layout();
      }
      await visit(kind === "订阅" ? "proxy-subscriptions" : "proxy-groups");
      await checkView("全部");
      const last = outlets.at(-1)!.name;
      for (const name of [outlets[0].name, outlets[1].name, "全部", last]) {
        await tab(name).tap();
        await checkView(name);
      }
      // 模拟另一端删除正在查看的出口, 页面恢复可见时读取新的列表.
      outlets.pop();
      await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
      await tab(last).waitFor({ state: "hidden" });
      await checkView("全部");
      assert.deepEqual(writes, []);
    });
  }

  test(width + "px 离线绘制节点旗帜, 未知地区显示地球, 保存成员保留原名", async t => {
    const { page, button, tab, dialog, state, visit, layout, writes } = await open(t, width);
    const [sub] = state.subscriptions;
    const name = "🇲🇴 澳门 01";
    sub.name = "日本订阅";
    sub.nodes[0].name = name;
    sub.nodes[1].name = "专线 " + "x".repeat(96);
    state.groups[0].members[0].node = name;
    await visit("proxy-subscriptions");
    const rows = page.getByRole("list", { name: "节点列表" }).locator("li");
    async function checkAlignment() {
      const offsets = await rows.evaluateAll(items => items.map(row => {
        const name = row.querySelector("bdi")!;
        // 首行中心独立于名称换行, 来源行数和右侧状态的宽度.
        const firstLine = name.getBoundingClientRect().top + parseFloat(getComputedStyle(name).lineHeight) / 2;
        const elements = row.querySelectorAll('[role="img"] svg, .chip, .tabular-nums');
        return Array.from(elements, el => {
          const { top, height } = el.getBoundingClientRect();
          return Math.abs(top + height / 2 - firstLine);
        });
      }));
      assert.ok(offsets.length && offsets.every(row => row.length >= 2 && row.every(delta => delta <= 1)), JSON.stringify(offsets));
    }
    await rows.first().locator('[data-region="MO"]').waitFor();
    await page.waitForFunction(() => {
      const flags = [...document.querySelectorAll<SVGUseElement>("[data-region] use")];
      return flags.length === 3 && flags.every(flag => flag.getBBox().width > 0);
    });
    assert.doesNotMatch(await rows.first().innerText(), /🇲🇴/);
    assert.equal(await rows.first().locator("bdi").first().innerText(), "澳门 01");
    assert.equal(await rows.first().locator("bdi").first().getAttribute("title"), name);
    await rows.nth(1).getByRole("img", { name: "地区未知" }).waitFor();
    await checkAlignment();
    await tab(sub.name).tap();
    await checkAlignment();
    await layout();
    await visit("proxy-groups");
    await tab("工作").tap();
    await rows.first().locator('[data-region="MO"]').waitFor();
    assert.ok((await rows.first().textContent())?.startsWith("澳门 01"));
    await checkAlignment();
    // 直接比较三个文本的中心, 按钮外框居中时字形仍可能因行高不同而偏移.
    const centers = await page.getByRole("tabpanel").getByText(/^\d+ 台设备$/).evaluate(count => {
      const range = document.createRange();
      return [count, ...count.parentElement!.querySelectorAll("button")].map(element => {
        range.selectNodeContents(element);
        const { top, height } = range.getBoundingClientRect();
        return top + height / 2;
      });
    });
    assert.equal(centers.length, 3);
    assert.ok(Math.max(...centers) - Math.min(...centers) < 0.1, JSON.stringify(centers));
    await button("编辑").tap();
    await dialog.getByRole("searchbox").fill("澳门");
    await dialog.locator('ol [data-region="MO"]').waitFor();
    assert.ok((await dialog.locator("ol li").first().textContent())?.startsWith("日本订阅 · 澳门 01"));
    await dialog.locator('ul [data-region="MO"]').waitFor();
    await dialog.getByLabel("分组名称").fill("办公");
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(writes, [{ action: "group", id: "g0", name: "办公", strategy: "fallback",
      revision: state.groups[0].revision, members: state.groups[0].members }]);
  });

  test(width + "px 添加和更换 Basic Auth 订阅地址时保留编码, 编辑留空沿用已保存的地址", async t => {
    const { page, button, tab, dialog, writes, visit, layout } = await open(t, width);
    await visit("proxy-subscriptions");
    await button("添加订阅").tap();
    await dialog.getByLabel("订阅地址").waitFor();
    assert.doesNotMatch(await dialog.innerText(), /Basic Auth|https:\/\/user:password@example\.com\/sub|%40/);
    const url = "https://first%40user:p%40ss%3Aword%2F%25@example.org/sub?token=ab%2Bc";
    const replacement = "https://second%2Buser:s%23cr%3Ft@example.org/list";
    const address = dialog.getByLabel("订阅地址");
    const name = "认证订阅";
    const card = page.getByRole("tabpanel");
    async function save() {
      await layout();
      await button("保存").tap();
      await dialog.waitFor({ state: "hidden" });
      if (writes.length === 1) await tab(name).tap();
      assert.doesNotMatch(await card.innerText(), /first|second|example\.org/);
    }
    await dialog.getByLabel("订阅名称").fill(name);
    await address.fill(url);
    await save();
    await card.getByRole("button", { name: "编辑" }).tap();
    assert.equal(await address.inputValue(), "");
    await address.fill(replacement);
    await save();
    await card.getByRole("button", { name: "编辑" }).tap();
    assert.equal(await address.inputValue(), "");
    await dialog.getByLabel("订阅名称").fill(name + " 2");
    await save();
    assert.equal(await tab(name + " 2").getAttribute("aria-selected"), "true");
    const change = { action: "subscription", name, updateHours: 24 };
    assert.deepEqual(writes, [
      { ...change, revision: "", url },
      { ...change, id: "created", revision: "1".padStart(32, "0"), url: replacement },
      { ...change, id: "created", revision: "2".padStart(32, "0"), name: name + " 2" },
    ]);
  });

  test(width + "px 新增订阅选择更新周期, 编辑时保留地址并可改为手动更新", async t => {
    const { page, button, tab, dialog, writes, visit, layout } = await open(t, width);
    const name = "测试周期";
    const url = "https://example.org/list";
    const card = page.getByRole("tabpanel");
    const period = dialog.getByRole("button", { name: /更新周期/ });
    await visit("proxy-subscriptions");
    await button("添加订阅").tap();
    await dialog.getByLabel("订阅名称").fill(name);
    await dialog.getByLabel("订阅地址").fill(url);
    let previous = "每 24 小时";
    for (const label of ["每 1 小时", "每 12 小时", "不自动更新"]) {
      if (writes.length) {
        await card.getByRole("button", { name: "编辑" }).tap();
        assert.equal(await dialog.getByLabel("订阅地址").inputValue(), "");
        assert.ok(await button("保存").isDisabled());
      }
      await period.getByText(previous, { exact: true }).waitFor();
      await period.tap();
      await page.getByRole("option", { name: label, exact: true }).tap();
      await layout();
      await button("保存").tap();
      await dialog.waitFor({ state: "hidden" });
      if (writes.length === 1) await tab(name).tap();
      await card.getByText(label, { exact: true }).waitFor();
      assert.equal(await card.getByText("下次更新").count(), label === "不自动更新" ? 0 : 1);
      await layout();
      previous = label;
    }
    const refreshed = page.waitForResponse(r => r.url().endsWith("/api/session/proxy") && r.request().method() === "POST");
    await card.getByRole("button", { name: "立即更新" }).tap();
    await refreshed;
    const change = { action: "subscription", name };
    assert.deepEqual(writes, [
      { ...change, revision: "", url, updateHours: 1 },
      { ...change, id: "created", revision: "1".padStart(32, "0"), updateHours: 12 },
      { ...change, id: "created", revision: "2".padStart(32, "0"), updateHours: 0 },
      { action: "refresh", id: "created", revision: "3".padStart(32, "0") },
    ]);
  });

  test(width + "px 代理子菜单, 订阅默认每 24 小时更新和跨订阅分组排序", async t => {
    const { button, tab, dialog, writes, layout } = await open(t, width);
    if (width === 320) await button("打开主菜单").tap();
    await button("代理").tap();
    await button("订阅").tap();
    await button("添加订阅").waitFor();
    await layout();
    await button("添加订阅").tap();
    await dialog.getByLabel("订阅名称").fill("第三个订阅");
    await dialog.getByLabel("订阅地址").fill("https://example.org/path");
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(writes[0], { action: "subscription", revision: "", name: "第三个订阅", updateHours: 24, url: "https://example.org/path" });
    if (width === 320) await button("打开主菜单").tap();
    await button("分组").tap();
    await tab("工作").tap();
    await layout();
    await button("编辑").tap();
    assert.equal(await dialog.getByLabel("分组名称").inputValue(), "工作");
    await dialog.getByRole("searchbox").fill("订阅 B 香港");
    const filtered = dialog.getByRole("checkbox");
    assert.equal(await filtered.count(), 1);
    assert.ok(await filtered.isChecked());
    await button("上移 订阅 B · 香港 01").tap();
    await layout();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    assert.deepEqual(writes[1], {
      action: "group", id: "g0", revision: "3".repeat(32), name: "工作", strategy: "fallback",
      members: [{ subscription: "s1", node: "香港 01" }, { subscription: "s0", node: "香港 01" }],
    });
  });

  test(width + "px 设备仅选择分组或订阅, 版本冲突后展示最新配置重新确认", async t => {
    const { page, button, dialog, state, writes, visit, layout } = await open(t, width);
    const mac = "02:12:34:56:78:9a";
    await visit("devices");
    await page.getByRole("button", { name: /Living-Room/ }).tap();
    await button("设置代理").tap();
    await dialog.getByRole("button", { name: /代理模式/ }).tap();
    await page.getByRole("option", { name: "智能分流" }).tap();
    await dialog.getByRole("button", { name: /代理出口/ }).tap();
    await page.getByRole("option", { name: "分组 · 工作" }).waitFor();
    assert.equal(await page.locator(".zone-popover").getByRole("option").count(), 4);
    await page.getByRole("option", { name: "分组 · 工作" }).tap();
    await layout();
    state.devices = [{ mac, mode: "global", target: "g1", revision: "a".repeat(32) }];
    await button("保存").tap();
    await page.getByText(/代理配置已变化/).waitFor();
    await page.getByText(/分组为空, 当前使用直连/).waitFor();
    await button("修改代理").tap();
    await dialog.getByRole("button", { name: /代理出口/ }).tap();
    await page.getByRole("option", { name: "订阅 · 订阅 A" }).tap();
    await button("保存").tap();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText(/当前节点 ·/).waitFor();
    assert.deepEqual(writes, [
      { action: "device", mac, revision: "", mode: "smart", target: "g0" },
      { action: "device", mac, revision: "a".repeat(32), mode: "global", target: "s0" },
    ]);
  });
}

test("320px 三个标签均为三位数时, 图标和数量完整显示在同一行", async t => {
  const { page, state, ruleCounts, visit, layout } = await open(t, 320);
  state.rules.direct = Array.from({ length: 256 }, (_, i) => "d" + i + ".example.org");
  state.rules.proxy = Array.from({ length: 256 }, (_, i) => "p" + i + ".example.org");
  await visit("proxy-rules");
  await ruleCounts(256, 256);
  const tabs = page.getByRole("tablist", { name: "规则处理方式" });
  assert.ok(await tabs.evaluate(list => list.scrollWidth <= list.parentElement!.clientWidth + 1));
  assert.ok(await tabs.getByRole("tab").evaluateAll(items =>
    items.every(el => el.scrollWidth <= el.clientWidth + 1 && el.getBoundingClientRect().top === items[0].getBoundingClientRect().top)));
  await layout();
});

test("规则库直连更新失败且暂无代理出口时, 引导添加订阅", async t => {
  const { page, state, button, visit, writes, layout } = await open(t, 390);
  state.subscriptions = [];
  state.groups = [];
  state.task = { state: "failed", action: "refresh-rules", reason: "IP 规则上次直连更新失败, 可更换出口后重试" };
  await visit("proxy-rules");
  await page.getByRole("alert").filter({ hasText: /直连更新失败/ }).waitFor();
  assert.equal(await button("更换出口").count(), 0);
  await layout();
  await page.getByRole("link", { name: "添加订阅" }).tap();
  await button("添加订阅").waitFor();
  assert.deepEqual(writes, []);
});

test("停用时可更换规则库更新出口, 冲突后核对最新订阅并改回直连", async t => {
  const { page, state, button, dialog, visit, writes } = await open(t, 320);
  const original = state.rules.updateRevision;
  state.service.running = state.service.enabled = false;
  await visit("proxy-rules");
  await button("更换出口").tap();
  const select = dialog.getByRole("button", { name: /更新出口/ });
  await select.tap();
  await page.getByRole("option", { name: "订阅 · 订阅 A" }).tap();
  state.rules.updateTarget = "s1";
  state.rules.updateRevision = "b".repeat(32);
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  await page.locator(".proxy-card").getByText("订阅 · 订阅 B", { exact: true }).waitFor();
  await button("保存").tap();
  await page.getByText(/代理配置已变化/).waitFor();
  await button("更换出口").tap();
  await select.tap();
  await page.getByRole("option", { name: "直连" }).tap();
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await page.locator(".proxy-line").filter({ has: button("更换出口") }).getByText("直连", { exact: true }).waitFor();
  assert.ok(await button("更新规则库").isDisabled());
  assert.deepEqual(writes, [
    { action: "rule-update-target", target: "s0", revision: original },
    { action: "rule-update-target", target: "", revision: "b".repeat(32) },
  ]);
});

test("检查失败重开详情时保留错误, 重新检查完成后可回到内核卡片", async t => {
  const { page, state, button, visit, update, closeUpdate, writes } = await open(t, 320);
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() !== "POST") return route.fallback();
    writes.push(route.request().postDataJSON());
    state.task = { action: "check-update", state: "failed", reason: "检查版本失败" };
    if (state.service.latest) state.task = { action: "check-update", state: "success" };
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("检查更新").tap();
  await update.getByText("检查版本失败").waitFor();
  await closeUpdate();
  assert.equal(await page.getByText("检查版本失败").count(), 0);
  await button("查看详情").tap();
  await update.getByText("检查版本失败").waitFor();
  assert.equal(writes.length, 1);
  state.service.latest = state.service.version;
  await button("重新检查").tap();
  await update.getByText("已是最新版本").waitFor();
  assert.equal(await button("确认更新").count(), 0);
  await closeUpdate();
  await button("检查更新").waitFor();
  assert.deepEqual(writes, Array(2).fill({ action: "check-update", revision: state.service.revision }));
});

test("内核确认弹窗锁定检查结果, 目标变化时重读并重新确认", async t => {
  const { page, state, button, writes, visit, update } = await open(t, 1280);
  const { service } = state;
  function release(version: string, revision: string) {
    service.downloadUrl = service.downloadUrl.replaceAll(service.recommended, version);
    service.latest = service.recommended = version;
    service.packageRevision = revision;
  }
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() !== "POST") return route.fallback();
    const command = route.request().postDataJSON();
    writes.push(command);
    if (command.revision !== service.packageRevision) return route.fulfill({ status: 412 });
    service.version = service.recommended;
    state.task = { action: "update", state: "success" };
    return route.fulfill({ status: 202, json: state });
  });
  release("v1.20.0", "b".repeat(32));
  await visit("proxy");
  await button("更新内核").tap();
  await update.getByText(/可更新至 v1.20.0/).waitFor();
  assert.equal(writes.length, 0);
  release("v1.21.0", "c".repeat(32));
  // 后台轮询读到另一端的新版本后, 确认内容与提交凭据仍绑定打开弹窗时的版本.
  const refreshed = page.waitForResponse(r => r.url().endsWith("/api/session/proxy") && r.request().method() === "GET");
  await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange")));
  const latest = await refreshed;
  assert.equal((await latest.json()).service.packageRevision, "c".repeat(32));
  await update.getByText(/可更新至 v1.20.0/).waitFor();
  await button("确认更新").tap();
  await update.getByText(/代理配置已变化/).waitFor();
  await update.getByText(/可更新至 v1.21.0/).waitFor();
  await button("确认更新").tap();
  await update.getByText("更新成功").waitFor();
  assert.deepEqual(writes, ["b", "c"].map(v => ({ action: "update", revision: v.repeat(32) })));
});

test("回退和卸载的进度与错误显示在内核卡片, 代理流量仍可查看", async t => {
  const { page, button, state, writes, visit, kernel, update } = await open(t, 390);
  state.service.rollback = true;
  await page.route("**/api/session/proxy", route => {
    if (route.request().method() !== "POST") return route.fallback();
    const command = route.request().postDataJSON();
    writes.push(command);
    state.task = { state: "running", action: command.action, progress: "正在处理内核文件" };
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  for (const [action, label] of [["rollback", "回退内核"], ["uninstall", "卸载内核"]]) {
    await button(label).tap();
    await page.getByRole("dialog", { name: label }).getByRole("button", { name: "确认" }).tap();
    await kernel.getByText("正在处理内核文件").waitFor();
    assert.equal(await update.count(), 0);
    await page.getByRole("list", { name: "设备用量" }).waitFor();
    state.task = { state: "failed", action, reason: label + "失败" };
    await kernel.getByText(label + "失败").waitFor();
  }
  assert.deepEqual(writes, ["rollback", "uninstall"].map(action => ({ action, revision: state.service.revision })));
});

test("折叠侧栏显示代理菜单, 本地上传确认, 停用时可编辑单条分流规则", async t => {
  const { page, button, dialog, visit, state, writes, layout } = await open(t, 1280);
  state.service.installed = state.service.running = state.service.enabled = false;
  await button("收起侧边栏").tap();
  await button("代理").tap();
  await page.getByRole("menuitem", { name: "概览" }).tap();
  await button("安装并启用").waitFor();
  assert.equal(await page.getByRole("link", { name: /下载 mihomo/ }).getAttribute("href"), state.service.downloadUrl);
  await layout();
  await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
  await button("确认").waitFor();
  await page.getByText("取消", { exact: true }).tap();
  await visit("proxy-rules");
  await button("编辑 203.0.113.12").tap();
  await dialog.getByLabel("匹配地址").fill("203.0.113.0/24");
  state.rules.direct.push("example.net");
  state.rules.revision = "b".repeat(32);
  await layout();
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await button("编辑 example.net").waitFor();
  await button("编辑 203.0.113.0/24").waitFor();
  assert.deepEqual(writes, [{ action: "rule", revision: "5".repeat(32), mode: "proxy", value: "203.0.113.0/24",
    original: { mode: "proxy", value: "203.0.113.12" } }]);
});

test("同一条分流规则被另一端修改时, 核对最新值再保存", async t => {
  const { page, button, dialog, visit, state, writes } = await open(t, 320);
  const address = dialog.getByLabel("匹配地址");
  const change = { action: "rule", mode: "direct", value: "example.net" };
  await visit("proxy-rules");
  await button("编辑 example.org").tap();
  await address.fill(change.value);
  state.rules.direct = ["other.org"];
  state.rules.revision = "a".repeat(32);
  await button("保存").tap();
  await page.getByText(/代理配置已变化/).waitFor();
  await dialog.waitFor({ state: "hidden" });
  await button("编辑 other.org").tap();
  assert.equal(await address.inputValue(), "other.org");
  await address.fill(change.value);
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await button("编辑 example.net").waitFor();
  assert.deepEqual(writes, [
    { ...change, revision: "5".repeat(32), original: { mode: "direct", value: "example.org" } },
    { ...change, revision: "a".repeat(32), original: { mode: "direct", value: "other.org" } },
  ]);
});

test("另一端只修改备注时, 核对最新备注后可重新确认并保留原地址", async t => {
  const { page, button, dialog, visit, state, writes, layout } = await open(t, 320);
  const value = "example.org";
  const remark = dialog.getByLabel("备注");
  const note = "a".repeat(128);
  await visit("proxy-rules");
  await button("编辑 " + value).tap();
  await remark.fill(note);
  state.rules.remarks = { [value]: "另一端的备注" };
  state.rules.revision = "a".repeat(32);
  await button("保存").tap();
  await page.getByText(/代理配置已变化/).waitFor();
  await dialog.waitFor({ state: "hidden" });
  await button("编辑 " + value).tap();
  assert.equal(await remark.inputValue(), "另一端的备注");
  await remark.fill(note);
  await button("保存").tap();
  await dialog.waitFor({ state: "hidden" });
  await page.getByRole("list", { name: "自定义规则" }).getByText(note, { exact: true }).waitFor();
  await layout();
  const change = { action: "rule", mode: "direct", value, remark: note };
  assert.deepEqual(writes, [
    { ...change, revision: "5".repeat(32), original: { mode: "direct", value } },
    { ...change, revision: "a".repeat(32), original: { mode: "direct", value, remark: "另一端的备注" } },
  ]);
});

test("服务停用时保留原有分组成员, 订阅异常时避免误清理", async t => {
  const { page, button, tab, dialog, state, visit } = await open(t, 320);
  state.service.running = state.service.enabled = false;
  state.subscriptions.forEach(sub => sub.nodes = []);
  await visit("proxy-groups");
  await tab("工作").tap();
  await page.getByText(/启动后可核对成员状态/).waitFor();
  await button("编辑").tap();
  await dialog.getByText(/订阅 A · 香港 01/).waitFor();
  assert.equal(await button("清理已移除节点").count(), 0);
  await page.getByText("取消", { exact: true }).tap();
  await visit("proxy");
  await page.getByText("已停用").waitFor();
  state.service.running = state.service.enabled = true;
  state.subscriptions.forEach(sub => sub.error = "首次更新失败");
  await visit("proxy-groups");
  await tab("工作").tap();
  await page.getByText(/2 个节点暂时无法核对/).waitFor();
  await button("编辑").tap();
  await dialog.getByText(/订阅 A · 香港 01/).waitFor();
  assert.equal(await button("清理已移除节点").count(), 0);
});

test("手动上传失败后保留入口, 重新上传并轮询任务, 自动刷新服务状态", async t => {
  const { page, button, state, visit, layout, kernel } = await open(t, 320);
  state.service.installed = state.service.running = state.service.enabled = false;
  state.service.size = 7;
  state.service.packageRevision = "b".repeat(32);
  let uploads = 0;
  await page.route("**/api/session/proxy/upload?revision=*", route => {
    uploads++;
    const req = route.request();
    assert.equal(req.method(), "POST");
    assert.equal(req.headers()["content-type"], "application/octet-stream");
    assert.equal(req.headers()["x-capybara-request"], "1");
    assert.equal(req.postDataBuffer()?.toString(), "archive");
    assert.equal(new URL(req.url()).searchParams.get("revision"), state.service.packageRevision);
    state.task = { state: "running", action: "upload", progress: "正在检查安装包" };
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("安装并启用").waitFor();
  await layout();
  async function upload() {
    await page.getByLabel("Mihomo 安装包").setInputFiles({ name: "mihomo.gz", mimeType: "application/gzip", buffer: Buffer.from("archive") });
    await button("确认").tap();
    await kernel.getByText("正在检查安装包").waitFor();
    assert.ok(await button("手动上传").isDisabled());
  }
  await upload();
  state.task = { state: "failed", action: "upload", reason: "测试安装失败" };
  await kernel.getByText("测试安装失败").waitFor();
  await upload();
  state.task = { state: "success", action: "upload" };
  state.service.installed = state.service.running = state.service.enabled = true;
  await kernel.getByText("当前版本 " + state.service.version).waitFor();
  assert.equal(await kernel.getByText("测试安装失败").count(), 0);
  await page.getByText("运行中").waitFor();
  assert.equal(uploads, 2);
});

test("安装失败可从概览重试, 服务成功后提供停用确认", async t => {
  const { page, button, state, visit, kernel } = await open(t, 1280);
  state.service.installed = state.service.running = state.service.enabled = false;
  let attempts = 0;
  await page.route("**/api/session/proxy", route => {
    const request = route.request();
    if (request.method() !== "POST") return route.fallback();
    assert.deepEqual(request.postDataJSON(), { action: "install", revision: state.service.revision });
    if (!attempts++) {
      state.task = { state: "failed", action: "install", reason: "测试下载失败" };
    } else {
      state.service.installed = state.service.running = state.service.enabled = true;
      state.task = { state: "success", action: "install" };
    }
    return route.fulfill({ status: 202, json: state });
  });
  await visit("proxy");
  await button("安装并启用").waitFor();
  assert.equal(attempts, 0);
  await button("安装并启用").tap();
  await kernel.getByText("测试下载失败").waitFor();
  await button("重试安装").tap();
  await kernel.getByText("当前版本 " + state.service.version).waitFor();
  await page.getByText("运行中").waitFor();
  await page.getByText("启用代理", { exact: true }).tap();
  await page.getByText(/停用后, 已设置代理的设备将使用直连/).waitFor();
  await page.getByText("取消", { exact: true }).tap();
  assert.equal(attempts, 2);
});
