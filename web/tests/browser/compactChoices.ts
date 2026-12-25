import { strict as assert } from "node:assert";
import type { Locator, Page } from "playwright";

export function compactChoices(page: Page, scope: Locator | Page = page, label = "统计范围") {
  const trigger = scope.getByRole("button", { name: new RegExp("^" + label + ": ") });
  const menu = page.getByRole("menu", { name: new RegExp("^" + label + "(?::|$)") });
  const button = (name: string) => scope.getByRole("button", { name, exact: true });
  const mobile = () => page.evaluate(() => matchMedia("(max-width: 740px)").matches);

  async function choose(name: string) {
    if (!await mobile()) {
      await button(name).tap();
      return;
    }
    await trigger.tap();
    await menu.getByRole("menuitemradio", { name, exact: true }).tap();
    await menu.waitFor({ state: "hidden" });
  }
  async function selected(name: string) {
    if (await mobile()) {
      await scope.getByRole("button", { name: label + ": " + name, exact: true }).waitFor();
    } else {
      assert.equal(await button(name).getAttribute("aria-pressed"), "true");
    }
  }
  async function names() {
    if (!await mobile()) return scope.getByRole("group", { name: label, exact: true }).getByRole("button").allTextContents();
    await trigger.tap();
    await menu.waitFor();
    const labels = await menu.getByRole("menuitemradio").allTextContents();
    await page.keyboard.press("Escape");
    await menu.waitFor({ state: "hidden" });
    return labels;
  }

  return { choose, selected, names, trigger, menu };
}
